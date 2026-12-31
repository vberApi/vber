import type { OutputFile, SavedFile } from './outputs.js';
import type { ErrorCode, ErrorType, Modality, Money, Task, TaskError } from './types.js';

/** Base class of every error this SDK throws. */
export class VberError extends Error {
  /**
   * The task `tasks.run()` / `tasks.wait()` was waiting for, on every error they throw once its ID
   * is known (also in `message`). The task may still be running: retrieve it or wait for it again
   * instead of creating a new one.
   */
  declare readonly taskId?: string;
  /**
   * The Idempotency-Key the failed request was sent under, on every error of a POST (also in
   * `message` when its result is not known: no answer, one that cannot be read, or still running).
   * Repeat the same call with this `idempotencyKey` and nothing runs or is charged twice.
   */
  declare readonly idempotencyKey?: string;

  constructor(message: string, options?: { cause?: unknown }) {
    super(message, options);
    this.name = new.target.name;
  }
}

/**
 * Details the platform attaches to `concurrency_limit_exceeded`, `queue_full`,
 * `spend_limit_exceeded` and `model_retired`.
 */
export interface ErrorDetails {
  /** Concurrency limit of the pool that refused (the API key's own limit when that refused). */
  limit?: number;
  /** Slots of that pool (or key) in use. */
  in_use?: number;
  /** Category of the pool that refused; absent when the API key's own limit refused. */
  category?: Modality;
  /** The model whose own pool refused, `null` when the category's pool did. */
  model?: string | null;
  /** `queue_full`: tasks waiting in that pool. */
  queued?: number;
  /** `queue_full`: most tasks a pool may hold in its queue. */
  queue_limit?: number;
  /** `spend_limit_exceeded`: the limit that refused. */
  scope?: 'account_monthly' | 'new_account_daily' | 'key_daily' | 'key_monthly';
  /** `spend_limit_exceeded`: amount of that limit. */
  spend_limit?: Money;
  /** `spend_limit_exceeded`: what is left of it in the current period. */
  remaining?: Money;
  /** `spend_limit_exceeded`: when its period starts again (Unix seconds). */
  resets_at?: number;
  /** `model_retired`: when the model was retired (Unix seconds). */
  retired_at?: number;
  /** `model_retired`: the model to use instead; `null` when none is named or it is no longer on sale. */
  replacement?: string | null;
}

/**
 * An error answered by the API: the fixed `type` / `code` vocabulary of the platform error table,
 * an English (or sanitised) `message`, and the `requestId` to quote to support.
 */
export class APIError extends VberError {
  /** HTTP status; `undefined` for an error event inside a stream. */
  readonly status: number | undefined;
  readonly type: ErrorType | string | undefined;
  readonly code: ErrorCode | string | undefined;
  readonly param: string | undefined;
  readonly requestId: string | undefined;
  /** Seconds from `Retry-After` (429, 503). */
  readonly retryAfter: number | undefined;
  readonly details: ErrorDetails | undefined;
  readonly headers: Headers | undefined;
  readonly body: unknown;

  constructor(init: {
    status?: number;
    type?: string;
    code?: string;
    message: string;
    param?: string;
    requestId?: string;
    retryAfter?: number;
    details?: ErrorDetails;
    headers?: Headers;
    body?: unknown;
  }) {
    const where = [init.status, init.code].filter((v) => v !== undefined).join(' ');
    super(where ? `${where}: ${init.message}` : init.message);
    this.status = init.status;
    this.type = init.type;
    this.code = init.code;
    this.param = init.param;
    this.requestId = init.requestId;
    this.retryAfter = init.retryAfter;
    this.details = init.details;
    this.headers = init.headers;
    this.body = init.body;
  }
}

/** 400 `invalid_request_error`: invalid, missing or unsupported parameter, invalid JSON. */
export class BadRequestError extends APIError {}
/** 401 `authentication_error`: the key is invalid or revoked. */
export class AuthenticationError extends APIError {}
/** 402 `billing_error`: insufficient balance, spend limit reached, estimate above max_cost_estimate, account restricted. */
export class BillingError extends APIError {}
/**
 * 402 `max_cost_estimate_exceeded`: the request's conservative estimate is above its `max_cost_estimate`. Nothing ran
 * and nothing was charged; raise `max_cost_estimate` or make the request smaller (fewer tokens, a shorter video).
 */
export class MaxCostEstimateExceededError extends BillingError {}
/** 403 `permission_error`: account suspended, IP not allowed, key scope insufficient. */
export class PermissionDeniedError extends APIError {}
/** 404 `not_found_error`: unknown model or resource (other accounts' resources look missing too). */
export class NotFoundError extends APIError {}
/**
 * 404 `model_retired`: the model was on sale under this ID and was retired within the last 90 days
 * (after that the ID answers `model_not_found`). Nothing ran and nothing was charged. `retiredAt`
 * is when it was retired and `replacement` the model to use instead. Never retried.
 */
export class ModelRetiredError extends NotFoundError {
  /** When the model was retired (Unix seconds). */
  get retiredAt(): number | undefined {
    return typeof this.details?.retired_at === 'number' ? this.details.retired_at : undefined;
  }
  /** The model to use instead; `null` when none is named or it is no longer on sale. */
  get replacement(): string | null {
    return typeof this.details?.replacement === 'string' ? this.details.replacement : null;
  }
}
/**
 * 409 `conflict_error`: the first request with this Idempotency-Key is still running
 * (`request_in_progress`, retried automatically), or the task can no longer be canceled.
 */
export class ConflictError extends APIError {}
/**
 * 409 `task_not_cancellable`: the task has started (`processing`) or finished, so it can no longer
 * be canceled; it is not affected. Only a `queued` task can be canceled. Never retried.
 */
export class TaskNotCancellableError extends ConflictError {}
/** 422: the request is well-formed but cannot be processed. */
export class UnprocessableEntityError extends APIError {}
/** 422 `idempotency_key_reused`: the key was used with a different body. */
export class IdempotencyKeyReusedError extends UnprocessableEntityError {}
/** 422 `content_error` / `content_rejected`: refused by content rules or the model safety policy. */
export class ContentRejectedError extends UnprocessableEntityError {}
/** 422 `input_unprocessable`: an input file could not be used. */
export class InputUnprocessableError extends UnprocessableEntityError {}
/**
 * 429 `rate_limit_error`: the concurrency pool of a synchronous request is full (or its limit is 0:
 * the model is not available to this account), or the API key's own concurrency limit is reached
 * (`details` then names no pool); abuse-protection rate, too many rejections.
 */
export class RateLimitError extends APIError {}
/**
 * 429 `queue_full`: the task queue of the concurrency pool is full; nothing was created or charged.
 * `details` names the pool (`category`, `model`) with `queued` and `queue_limit`. Retry after
 * `retryAfter` seconds, or cancel queued tasks of that pool.
 */
export class QueueFullError extends RateLimitError {}
/** 5xx `api_error`. */
export class ServerError extends APIError {}
/** 500 `internal_error`. */
export class InternalServerError extends ServerError {}
/** 502 `generation_failed`: the model failed to generate; nothing was charged. */
export class GenerationFailedError extends ServerError {}
/** 503 `service_unavailable`: no capacity right now; retry after `retryAfter` seconds. */
export class ServiceUnavailableError extends ServerError {}
/** 504 `timeout`: the synchronous request timed out and was refunded. */
export class GatewayTimeoutError extends ServerError {}

/** The connection failed (DNS, TLS, reset ...), or was lost before the whole response was read. */
export class APIConnectionError extends VberError {}
/** No complete response within the configured `timeout`. */
export class APITimeoutError extends APIConnectionError {}

/**
 * `tasks.wait()` / `tasks.run()` gave up before the task reached a terminal status. The task keeps
 * running (or waiting in its queue); `task` is the last state seen. A `queued` task can still be
 * canceled free of charge. When no poll of a wait by ID was answered, `task` has only its `id` and
 * `cause` is the last poll's error.
 */
export class WaitTimeoutError extends VberError {
  constructor(readonly task: Task, options?: { cause?: unknown }) {
    const where =
      task.status === 'queued' && task.queue_position != null ? `queued (position ${task.queue_position})` : task.status;
    super(
      where
        ? `task ${task.id} is still ${where} after the wait timeout`
        : `no state of task ${task.id} was received within the wait timeout`,
      options,
    );
    Object.assign(this, { taskId: task.id });
  }
}

/**
 * `tasks.run()` finished with `failed` or `canceled`. The charge (if any) is on `task.cost`;
 * `code` is the task's error code, e.g. `queue_timeout` for a task that never started (not charged).
 */
export class TaskFailedError extends VberError {
  readonly code: ErrorCode | undefined;
  readonly type: ErrorType | undefined;
  readonly param: string | undefined;
  constructor(readonly task: Task) {
    const err: TaskError | null = task.error;
    super(
      err
        ? `task ${task.id} ${task.status}: ${err.code}: ${err.message}`
        : `task ${task.id} ${task.status}`,
    );
    Object.assign(this, { taskId: task.id });
    this.code = err?.code;
    this.type = err?.type;
    this.param = err?.param;
  }
}

/**
 * `saveAll()` could not save every file of a task. The others are complete on disk (`saved`);
 * `failed` holds each missing file with its error. Call it again to fetch only those.
 */
export class DownloadError extends VberError {
  constructor(
    taskId: string,
    readonly saved: SavedFile[],
    readonly failed: { file: OutputFile; error: unknown }[],
  ) {
    const shown = failed.slice(0, 3).map(({ file, error }) => `${file.filename}: ${error instanceof Error ? error.message : String(error)}`);
    if (failed.length > 3) shown.push(`and ${failed.length - 3} more`);
    super(
      `${failed.length} of ${saved.length + failed.length} files of task ${taskId} were not saved (${shown.join('; ')}); ` +
        'call again to fetch only what is missing',
    );
    Object.assign(this, { taskId });
  }
}

/** An uploaded file was rejected by validation (`status: "rejected"`). */
export class FileRejectedError extends VberError {}

/** A webhook signature is missing, malformed, stale or does not match. */
export class WebhookVerificationError extends VberError {}

type APIErrorClass = new (init: ConstructorParameters<typeof APIError>[0]) => APIError;

const BY_CODE: Record<string, APIErrorClass> = {
  invalid_parameter: BadRequestError,
  missing_parameter: BadRequestError,
  unsupported_parameter: BadRequestError,
  invalid_json: BadRequestError,
  invalid_api_key: AuthenticationError,
  revoked_api_key: AuthenticationError,
  insufficient_balance: BillingError,
  spend_limit_exceeded: BillingError,
  max_cost_estimate_exceeded: MaxCostEstimateExceededError,
  account_restricted: BillingError,
  account_suspended: PermissionDeniedError,
  ip_not_allowed: PermissionDeniedError,
  scope_not_allowed: PermissionDeniedError,
  model_not_found: NotFoundError,
  model_retired: ModelRetiredError,
  resource_not_found: NotFoundError,
  request_in_progress: ConflictError,
  task_not_cancellable: TaskNotCancellableError,
  idempotency_key_reused: IdempotencyKeyReusedError,
  content_rejected: ContentRejectedError,
  input_unprocessable: InputUnprocessableError,
  concurrency_limit_exceeded: RateLimitError,
  rate_limit_exceeded: RateLimitError,
  rejection_rate_exceeded: RateLimitError,
  queue_full: QueueFullError,
  // Only ever the `error.code` of a task that waited too long in the queue, never an HTTP error.
  queue_timeout: RateLimitError,
  internal_error: InternalServerError,
  generation_failed: GenerationFailedError,
  service_unavailable: ServiceUnavailableError,
  timeout: GatewayTimeoutError,
};

const BY_STATUS: Record<number, APIErrorClass> = {
  400: BadRequestError,
  401: AuthenticationError,
  402: BillingError,
  403: PermissionDeniedError,
  404: NotFoundError,
  409: ConflictError,
  422: UnprocessableEntityError,
  429: RateLimitError,
  500: InternalServerError,
  502: GenerationFailedError,
  503: ServiceUnavailableError,
  504: GatewayTimeoutError,
};

function str(v: unknown): string | undefined {
  return typeof v === 'string' ? v : undefined;
}

/** Seconds of a `Retry-After` header (delta-seconds or HTTP date). */
export function parseRetryAfter(value: string | null | undefined): number | undefined {
  if (!value) return undefined;
  const n = Number(value);
  if (Number.isFinite(n)) return Math.max(0, n);
  const at = Date.parse(value);
  return Number.isNaN(at) ? undefined : Math.max(0, (at - Date.now()) / 1000);
}

/**
 * Builds the typed error for an error body. Reads both the platform envelope
 * (`{"error": {type, code, message, param, request_id}}`) and the Anthropic one of `/v1/messages`
 * (`{"type": "error", "error": {...}, "request_id"}`). The class follows the platform `code`, then
 * the HTTP status, so stream error events (no status) map exactly like HTTP errors.
 */
export function makeAPIError(status: number | undefined, body: unknown, headers?: Headers): APIError {
  const root = (body && typeof body === 'object' ? body : {}) as Record<string, unknown>;
  const err = (root.error && typeof root.error === 'object' ? root.error : {}) as Record<string, unknown>;
  const code = str(err.code);
  const Cls = (code && BY_CODE[code]) || (status !== undefined && BY_STATUS[status]) || APIError;
  const fallback =
    status !== undefined ? `HTTP ${status}` : 'The stream ended with an error event.';
  return new Cls({
    status,
    type: str(err.type),
    code,
    message: str(err.message) ?? (typeof body === 'string' && body ? body.slice(0, 500) : fallback),
    param: str(err.param),
    requestId: str(err.request_id) ?? str(root.request_id) ?? headers?.get('x-request-id') ?? undefined,
    retryAfter: parseRetryAfter(headers?.get('retry-after')),
    details: (err.details && typeof err.details === 'object' ? err.details : undefined) as
      | ErrorDetails
      | undefined,
    headers,
    body,
  });
}
