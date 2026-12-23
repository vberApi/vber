import {
  APIConnectionError,
  APIError,
  APITimeoutError,
  VberError,
  makeAPIError,
  parseRetryAfter,
} from '../errors.js';
import type { ResponseMeta, WithMeta } from '../types.js';
import { withIdempotencyKey } from './annotate.js';
import { reasonOf } from './body.js';
import { randomUUID, sleep, userAgent } from './runtime.js';

/** Options accepted by every method, overriding the client defaults for one call. */
export interface RequestOptions {
  /** Idempotency-Key of a POST. Generated per call when omitted and reused by every retry. */
  idempotencyKey?: string;
  /** Milliseconds one attempt may take, body included; a stream or download is bounded until its headers arrive. */
  timeout?: number;
  /**
   * Retries after a connection error, a timeout, 429 or 503 (never after 409
   * `task_not_cancellable`, nor a 429 of a pool whose limit is 0). A 409 `request_in_progress` is
   * repeated for up to 10 minutes without counting; 0 turns that off too.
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
  /** Poll of a wait: no attempt starts or runs (beyond {@link MIN_ATTEMPT}) past this time (ms since the epoch). */
  deadline?: number;
}

/** What an attempt gets even when the deadline is nearer, in ms. */
const MIN_ATTEMPT = 10_000;

/**
 * How long, in ms, one call goes on repeating a request answered `request_in_progress`: the API's own
 * limit on a synchronous call, after which the first attempt has ended either way.
 */
const IN_PROGRESS_WAIT = 600_000;

/** HTTP statuses retried automatically (with the same Idempotency-Key). */
const RETRY_STATUS = new Set([409, 429, 503]);

/**
 * Whether polling a task goes on after this error: a lost connection, a timeout, 408, 429 (unless
 * its limit is 0) or any 5xx says nothing about the task.
 */
export function isTransient(error: VberError): boolean {
  if (error instanceof APIConnectionError) return true;
  if (!(error instanceof APIError) || error.status === undefined) return false;
  return error.status === 408 || error.status >= 500 || (error.status === 429 && isRetryable(error));
}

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
    const callTimeout = opts.timeout ?? this.config.timeout;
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

    // Waits before another attempt; false when none is left, or none would start before the deadline.
    const again = async (attempt: number, delay: number): Promise<boolean> => {
      if (attempt >= maxRetries || (spec.deadline !== undefined && Date.now() + delay >= spec.deadline)) return false;
      await sleep(delay, opts.signal);
      return true;
    };

    // How often, and for how long in all, the call has waited for its first attempt to finish.
    let busy = 0;
    let waited = 0;
    for (let attempt = 0; ; attempt++) {
      const timeout =
        spec.deadline === undefined ? callTimeout : Math.min(callTimeout, Math.max(MIN_ATTEMPT, spec.deadline - Date.now()));
      const controller = new AbortController();
      const onAbort = () => controller.abort(opts.signal!.reason);
      if (opts.signal?.aborted) throw opts.signal.reason;
      opts.signal?.addEventListener('abort', onAbort, { once: true });
      const timer = setTimeout(() => controller.abort(new APITimeoutError(`no response within ${timeout} ms`)), timeout);
      let response: Response;
      let ok = false;
      let text = '';
      let failure: APIConnectionError | undefined;
      try {
        response = await this.config.fetch(url, {
          method: spec.method,
          headers,
          body,
          signal: controller.signal,
          redirect: spec.manualRedirect ? 'manual' : 'follow',
        });
        ok = response.ok || (spec.manualRedirect === true && response.status >= 300 && response.status < 400);
        // The timeout covers the whole body of a buffered call; a stream or download is the caller's.
        if (!ok || !spec.raw) text = await response.text();
      } catch (err) {
        ok = false;
        if (opts.signal?.aborted) throw opts.signal.reason;
        const reason = controller.signal.reason;
        failure =
          reason instanceof APITimeoutError
            ? reason
            : new APIConnectionError(`connection to ${new URL(url).host} failed: ${reasonOf(err)}`, { cause: err });
      } finally {
        clearTimeout(timer);
        // A caller's signal keeps aborting a stream or download it is reading.
        if (!(ok && spec.raw)) opts.signal?.removeEventListener('abort', onAbort);
      }
      if (failure) {
        if (await again(attempt, backoff(attempt))) continue;
        throw withIdempotencyKey(failure, idempotencyKey);
      }
      const meta = readMeta(response!, idempotencyKey);
      if (ok) return { response: response!, meta, controller, text };
      const error = withIdempotencyKey(toError(response!, text), idempotencyKey);
      if (idempotencyKey !== undefined && maxRetries > 0 && error.status === 409 && error.code === 'request_in_progress') {
        // An earlier attempt is still running. Giving up here loses its result, and running the call
        // again under a new key pays for it twice: wait for it, outside the retry count.
        const delay = retryDelay(busy, error.retryAfter || undefined, this.config.maxRetryDelay);
        if (delay === undefined || waited + delay > IN_PROGRESS_WAIT) throw error;
        await sleep(delay, opts.signal);
        waited += delay;
        busy++;
        attempt--;
        continue;
      }
      if (isRetryable(error)) {
        const delay = retryDelay(attempt, error.retryAfter, this.config.maxRetryDelay);
        if (delay !== undefined && (await again(attempt, delay))) continue;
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
      const error = new APIError({ status: response.status, message: `invalid JSON in the response: ${text.slice(0, 200)}`, requestId: meta.requestId });
      throw withIdempotencyKey(error, meta.idempotencyKey, true);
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
