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
      // The host that answered: fetch follows redirects, so it may not be the one asked.
      const host = res.url ? new URL(res.url).host : parsed.host;
      const fromAPI = host === apiHost(http);
      // A CDN or storage error body (XML naming the bucket and the key) is never read into the error.
      let text = '';
      if (fromAPI) text = await res.text().catch(() => '');
      else await res.body?.cancel().catch(() => undefined);
      if (res.status >= 500 && attempt < maxRetries) {
        await sleep(backoff(attempt), opts.signal);
        continue;
      }
      if (!fromAPI) throw fileError(res.status, host, res.headers);
      let body: unknown = text;
      try {
        body = JSON.parse(text);
      } catch {
        /* not an API error envelope */
      }
      throw makeAPIError(res.status, body, res.headers);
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

function apiHost(http: HttpCore): string | undefined {
  try {
    return new URL(http.config.baseURL).host;
  } catch {
    return undefined;
  }
}

/**
 * The error of a failed download from (or upload to) a CDN or storage host: the class follows the
 * status (`NotFoundError` for 404, ...), the message is fixed and names only the host.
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
