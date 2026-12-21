import { BinaryResponse } from '../binary.js';
import { APIConnectionError, APITimeoutError, VberError, makeAPIError } from '../errors.js';
import type { APIError } from '../errors.js';
import type { HttpCore, RequestOptions } from './http.js';
import { backoff, readMeta } from './http.js';
import { sleep, userAgent } from './runtime.js';

/**
 * Fetches a result file from the platform CDN. The API key and the client's default headers are
 * never sent: result URLs are capability links and must not receive credentials.
 */
export async function downloadURL(http: HttpCore, url: string, opts: RequestOptions = {}): Promise<BinaryResponse> {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    throw new VberError(`not a URL: ${url}`);
  }
  if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') {
    throw new VberError(`refusing to download a ${parsed.protocol} URL`);
  }
  const maxRetries = opts.maxRetries ?? http.config.maxRetries;
  const timeout = opts.timeout ?? http.config.timeout;
  for (let attempt = 0; ; attempt++) {
    const controller = new AbortController();
    const onAbort = () => controller.abort(opts.signal!.reason);
    opts.signal?.addEventListener('abort', onAbort, { once: true });
    const timer = setTimeout(() => controller.abort(new APITimeoutError(`no response within ${timeout} ms`)), timeout);
    try {
      const res = await http.config.fetch(parsed.toString(), {
        method: 'GET',
        headers: { 'user-agent': userAgent() },
        signal: controller.signal,
      });
      if (res.ok) return new BinaryResponse(res, readMeta(res));
      // The URL that answered: fetch follows redirects, so it may not be the one asked.
      const answered = answeredURL(res, parsed);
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
        reason instanceof APITimeoutError ? reason : new APIConnectionError(`download from ${parsed.host} failed`, { cause: err });
      if (attempt < maxRetries) {
        await sleep(backoff(attempt), opts.signal);
        continue;
      }
      throw failure;
    } finally {
      clearTimeout(timer);
      opts.signal?.removeEventListener('abort', onAbort);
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
  const first = `${err.name}: ${err.message}`;
  err.message =
    direction === 'upload'
      ? `could not upload the file: HTTP ${status} to ${host}`
      : `could not download the file: HTTP ${status} from ${host}`;
  if (typeof err.stack === 'string' && err.stack.startsWith(first)) {
    err.stack = `${err.name}: ${err.message}${err.stack.slice(first.length)}`;
  }
  return err;
}
