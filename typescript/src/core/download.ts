import { BinaryResponse } from '../binary.js';
import { APIConnectionError, APITimeoutError, VberError, makeAPIError } from '../errors.js';
import type { APIError } from '../errors.js';
import { setMessage } from './annotate.js';
import type { HttpCore, RequestOptions } from './http.js';
import { backoff, readMeta } from './http.js';
import { sleep, userAgent } from './runtime.js';

/** The most redirects a result download follows. */
export const MAX_REDIRECTS = 5;

/**
 * Fetches a result file from the platform CDN. The API key and the client's default headers are
 * never sent: result URLs are capability links and must not receive credentials. Redirects are
 * followed here, at most {@link MAX_REDIRECTS} and never from https to http.
 */
export async function downloadURL(http: HttpCore, url: string, opts: RequestOptions = {}): Promise<BinaryResponse> {
  let target: URL;
  try {
    target = new URL(url);
  } catch {
    throw new VberError(`not a URL: ${url}`);
  }
  // A web page (dangerouslyAllowBrowser) hides a redirect's Location: there the browser follows
  // redirects itself, and refuses https to http as mixed content.
  let follow = false;
  for (let hop = 0; ; ) {
    if (target.protocol !== 'https:' && target.protocol !== 'http:') {
      throw new VberError(`refusing to download a ${target.protocol} URL`);
    }
    const got = await fetchFile(http, target, opts, follow);
    if (got instanceof BinaryResponse) return got;
    if (got.type === 'opaqueredirect') {
      follow = true;
      continue;
    }
    const location = got.headers.get('location');
    await got.body?.cancel().catch(() => undefined);
    if (!location) throw fileError(got.status, target.host, got.headers);
    if (hop >= MAX_REDIRECTS) throw new VberError(`too many redirects downloading the file from ${target.host}`);
    let next: URL;
    try {
      next = new URL(location, target);
    } catch {
      throw new VberError(`bad redirect downloading the file from ${target.host}`);
    }
    if (target.protocol === 'https:' && next.protocol === 'http:') {
      throw new VberError(`refusing a redirect from https to http downloading the file from ${target.host}`);
    }
    target = next;
    hop++;
  }
}

/** One GET of a result file, with retries: the file, or the redirect it answered with. */
async function fetchFile(http: HttpCore, target: URL, opts: RequestOptions, follow: boolean): Promise<BinaryResponse | Response> {
  const maxRetries = opts.maxRetries ?? http.config.maxRetries;
  const timeout = opts.timeout ?? http.config.timeout;
  for (let attempt = 0; ; attempt++) {
    const controller = new AbortController();
    const onAbort = () => controller.abort(opts.signal!.reason);
    opts.signal?.addEventListener('abort', onAbort, { once: true });
    let reading = false;
    const timer = setTimeout(() => controller.abort(new APITimeoutError(`no response within ${timeout} ms`)), timeout);
    try {
      const res = await http.config.fetch(target.toString(), {
        method: 'GET',
        headers: { 'user-agent': userAgent() },
        signal: controller.signal,
        redirect: follow ? 'follow' : 'manual',
      });
      if (res.ok) {
        reading = true;
        return new BinaryResponse(res, readMeta(res), controller.signal);
      }
      if (res.type === 'opaqueredirect' || (res.status >= 300 && res.status < 400)) return res;
      // The URL that answered: a custom fetch may follow redirects, so it may not be the one asked.
      const answered = answeredURL(res, target);
      const fromAPI = isAPIOrigin(http, answered);
      // A CDN or storage error body (XML naming the bucket and the key) is never read into the error.
      let text = '';
      if (fromAPI) text = await res.text().catch(() => '');
      else await res.body?.cancel().catch(() => undefined);
      if (res.status >= 500 && attempt < maxRetries) {
        await sleep(backoff(attempt), opts.signal);
        continue;
      }
      if (!fromAPI) throw fileError(res.status, answered.host, res.headers);
      throw apiErrorOf(res.status, text, res.headers);
    } catch (err) {
      if (opts.signal?.aborted) throw opts.signal.reason;
      if (err instanceof VberError && !(err instanceof APIConnectionError)) throw err;
      const reason = controller.signal.reason;
      const failure =
        reason instanceof APITimeoutError ? reason : new APIConnectionError(`download from ${target.host} failed`, { cause: err });
      if (attempt < maxRetries) {
        await sleep(backoff(attempt), opts.signal);
        continue;
      }
      throw failure;
    } finally {
      clearTimeout(timer);
      // The caller's signal keeps aborting a file it is reading.
      if (!reading) opts.signal?.removeEventListener('abort', onAbort);
    }
  }
}

/** The URL that answered a fetch (`res.url`, after redirects), else the one requested. */
export function answeredURL(res: Response, requested: URL): URL {
  try {
    return res.url ? new URL(res.url) : requested;
  } catch {
    return requested;
  }
}

/**
 * Whether a URL is on the API's own origin (the configured base URL): scheme, host
 * (case-insensitive) and effective port. `URL.origin` normalises all three.
 */
export function isAPIOrigin(http: HttpCore, url: URL): boolean {
  try {
    return url.origin === new URL(http.config.baseURL).origin;
  } catch {
    return false;
  }
}

/** The API error of an error body read as text (the platform envelope, or the raw text). */
export function apiErrorOf(status: number, text: string, headers: Headers): APIError {
  let body: unknown = text;
  try {
    body = JSON.parse(text);
  } catch {
    /* not an API error envelope */
  }
  return makeAPIError(status, body, headers);
}

/**
 * The error of a failed download from (or upload to) a CDN or storage host: the class follows the
 * status (`NotFoundError` for 404, ...), the message is fixed and names only the host (`URL.host`:
 * the lowercased host name, plus `:port` only when it is not the scheme's default).
 */
export function fileError(
  status: number,
  host: string,
  headers: Headers,
  direction: 'download' | 'upload' = 'download',
): APIError {
  const err = makeAPIError(status, undefined, headers);
  setMessage(
    err,
    direction === 'upload'
      ? `could not upload the file: HTTP ${status} to ${host}`
      : `could not download the file: HTTP ${status} from ${host}`,
  );
  return err;
}
