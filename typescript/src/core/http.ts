import {
  APIConnectionError,
  APIError,
  APITimeoutError,
  VberError,
  makeAPIError,
  parseRetryAfter,
} from '../errors.js';
import type { ResponseMeta, WithMeta } from '../types.js';
import { randomUUID, sleep, userAgent } from './runtime.js';

/** Options accepted by every method, overriding the client defaults for one call. */
export interface RequestOptions {
  /** Idempotency-Key of a POST. Generated per call when omitted and reused by every retry. */
  idempotencyKey?: string;
  /** Milliseconds to wait for the response headers of one attempt. */
  timeout?: number;
  /**
   * Retries after a connection error, a timeout, 409 `request_in_progress`, 429 or 503 (never
   * after 409 `task_not_cancellable`, nor a 429 of a pool whose limit is 0).
   */
  maxRetries?: number;
  /** Extra headers for this call. */
  headers?: Record<string, string>;
  /** Cancels the call (and any retry wait). */
  signal?: AbortSignal;
}

export interface HttpConfig {
  apiKey: string | null;
  baseURL: string;
  timeout: number;
  maxRetries: number;
  maxRetryDelay: number;
  defaultHeaders: Record<string, string>;
  fetch: typeof fetch;
}

export interface CallSpec {
  method: 'GET' | 'POST' | 'PATCH' | 'DELETE';
  path: string;
  query?: Record<string, string | number | boolean | null | undefined>;
  body?: unknown;
  form?: FormData;
  headers?: Record<string, string>;
  /** Keep the body unread (streams, binary downloads). */
  raw?: boolean;
  /** Do not follow redirects (the SDK fetches redirect targets itself, without the key). */
  manualRedirect?: boolean;
  /** Send no Authorization header even when a key is configured. */
  anonymous?: boolean;
}

/** HTTP statuses retried automatically (with the same Idempotency-Key). */
const RETRY_STATUS = new Set([409, 429, 503]);

/**
 * Whether an API error is worth another attempt: its status is retried, except a 409 that is not
 * `request_in_progress` (a task that can no longer be canceled stays so) and a 429
 * `concurrency_limit_exceeded` whose limit is 0 (the model is not available to the account, or the
 * API key's own limit is 0; waiting does not change that).
 */
export function isRetryable(error: APIError): boolean {
  if (error.status === undefined || !RETRY_STATUS.has(error.status)) return false;
  if (error.status === 409) return error.code === undefined || error.code === 'request_in_progress';
  if (error.code === 'concurrency_limit_exceeded' && error.details?.limit === 0) return false;
  return true;
}

export class HttpCore {
  constructor(readonly config: HttpConfig) {}

  url(path: string, query?: CallSpec['query']): string {
    const u = new URL(this.config.baseURL + path);
    for (const [k, v] of Object.entries(query ?? {})) {
      if (v !== undefined && v !== null) u.searchParams.set(k, String(v));
    }
    return u.toString();
  }

  /** Sends the call with retries; returns the successful response (body unread) and its meta. */
  async send(
    spec: CallSpec,
    opts: RequestOptions = {},
  ): Promise<{ response: Response; meta: ResponseMeta; controller: AbortController; text: string }> {
    const maxRetries = opts.maxRetries ?? this.config.maxRetries;
    const timeout = opts.timeout ?? this.config.timeout;
    const idempotencyKey = spec.method === 'POST' ? (opts.idempotencyKey ?? `sdk-${await randomUUID()}`) : undefined;
    const headers: Record<string, string> = {
      accept: 'application/json',
      'user-agent': userAgent(),
      ...lower(this.config.defaultHeaders),
    };
    if (this.config.apiKey && !spec.anonymous) headers.authorization = `Bearer ${this.config.apiKey}`;
    if (idempotencyKey) headers['idempotency-key'] = idempotencyKey;
    let body: BodyInit | undefined;
    if (spec.form) body = spec.form;
    else if (spec.body !== undefined) {
      body = JSON.stringify(spec.body);
      headers['content-type'] = 'application/json';
    }
    Object.assign(headers, lower(spec.headers ?? {}), lower(opts.headers ?? {}));
    const url = this.url(spec.path, spec.query);

    for (let attempt = 0; ; attempt++) {
      const controller = new AbortController();
      const onAbort = () => controller.abort(opts.signal!.reason);
      if (opts.signal?.aborted) throw opts.signal.reason;
      opts.signal?.addEventListener('abort', onAbort, { once: true });
      const timer = setTimeout(() => controller.abort(new APITimeoutError(`no response within ${timeout} ms`)), timeout);
      let response: Response;
      try {
        response = await this.config.fetch(url, {
          method: spec.method,
          headers,
          body,
          signal: controller.signal,
          redirect: spec.manualRedirect ? 'manual' : 'follow',
        });
      } catch (err) {
        clearTimeout(timer);
        opts.signal?.removeEventListener('abort', onAbort);
        if (opts.signal?.aborted) throw opts.signal.reason;
        const reason = controller.signal.reason;
        const failure =
          reason instanceof APITimeoutError
            ? reason
            : new APIConnectionError(`connection to ${new URL(url).host} failed: ${(err as Error)?.message ?? err}`, { cause: err });
        if (attempt < maxRetries) {
          await sleep(backoff(attempt), opts.signal);
          continue;
        }
        throw failure;
      }
      const meta = readMeta(response, idempotencyKey);
      const ok = response.ok || (spec.manualRedirect && response.status >= 300 && response.status < 400);
      // The timeout covers the whole body of a buffered call; a stream or download is the caller's.
      let text = '';
      try {
        if (!ok || !spec.raw) text = await response.text();
      } catch (err) {
        if (opts.signal?.aborted) throw opts.signal.reason;
        const reason = controller.signal.reason;
        if (attempt < maxRetries && !ok) {
          await sleep(backoff(attempt), opts.signal);
          continue;
        }
        throw reason instanceof APITimeoutError ? reason : new APIConnectionError(`reading the response failed: ${(err as Error)?.message ?? err}`, { cause: err });
      } finally {
        clearTimeout(timer);
        // A caller's signal keeps aborting a stream or download it is reading.
        if (!(ok && spec.raw)) opts.signal?.removeEventListener('abort', onAbort);
      }
      if (ok) return { response, meta, controller, text };
      const error = toError(response, text);
      if (attempt < maxRetries && isRetryable(error)) {
        const delay = retryDelay(attempt, error.retryAfter, this.config.maxRetryDelay);
        if (delay !== undefined) {
          await sleep(delay, opts.signal);
          continue;
        }
      }
      throw error;
    }
  }

  async json<T>(spec: CallSpec, opts?: RequestOptions): Promise<WithMeta<T>> {
    const { response, meta, text } = await this.send(spec, opts);
    let data: unknown;
    try {
      data = text ? JSON.parse(text) : {};
    } catch {
      throw new APIError({ status: response.status, message: `invalid JSON in the response: ${text.slice(0, 200)}`, requestId: meta.requestId });
    }
    return attachMeta(data as T, meta);
  }
}

export function attachMeta<T>(data: T, meta: ResponseMeta): WithMeta<T> {
  if (data && typeof data === 'object') {
    Object.defineProperty(data, '_meta', { value: meta, enumerable: false, configurable: true });
  }
  return data as WithMeta<T>;
}

function lower(h: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(h)) out[k.toLowerCase()] = v;
  return out;
}

export function readMeta(response: Response, idempotencyKey?: string): ResponseMeta {
  const h = response.headers;
  const num = (name: string) => {
    const v = h.get(name);
    return v === null ? undefined : Number(v);
  };
  const limit = num('x-ratelimit-limit');
  const concurrency = num('x-concurrency-limit');
  return {
    status: response.status,
    requestId: h.get('x-request-id') ?? undefined,
    cost: h.get('x-cost') ?? undefined,
    rateLimit:
      limit === undefined ? undefined : { limit, remaining: num('x-ratelimit-remaining') ?? 0, reset: num('x-ratelimit-reset') ?? 0 },
    concurrency:
      concurrency === undefined ? undefined : { limit: concurrency, remaining: num('x-concurrency-remaining') ?? 0 },
    idempotencyKey,
    headers: h,
  };
}

function toError(response: Response, text: string): APIError {
  let body: unknown = text;
  try {
    body = text ? JSON.parse(text) : undefined;
  } catch {
    /* keep the text */
  }
  return makeAPIError(response.status, body, response.headers);
}

/** Exponential backoff with jitter: ~0.5 s, 1 s, 2 s … capped at 8 s. */
export function backoff(attempt: number): number {
  const base = Math.min(500 * 2 ** attempt, 8000);
  return base * (1 - Math.random() * 0.25);
}

/** Delay before the next attempt: `Retry-After` when sent (unless it exceeds the cap), else backoff. */
export function retryDelay(attempt: number, retryAfter: number | undefined, cap: number): number | undefined {
  if (retryAfter !== undefined) {
    const ms = retryAfter * 1000;
    return ms > cap ? undefined : ms;
  }
  return backoff(attempt);
}

export { VberError };
