/**
 * Public types of the vber.ai API, named after the OpenAPI schemas. They are aliases of the
 * generated `components["schemas"]` (src/generated/openapi.ts, built from api/openapi.yaml), so
 * the SDK can never drift from the contract.
 */
import type { components } from './generated/openapi.js';

type S = components['schemas'];

/** A USD amount as a decimal string with exactly 4 places, e.g. `"0.2351"`. Never a float. */
export type Money = S['Money'];
export type Currency = S['Currency'];
export type ErrorType = S['ErrorType'];
export type ErrorCode = S['ErrorCode'];
export type ErrorObject = S['Error'];
export type ErrorResponse = S['ErrorResponse'];
export type TaskError = S['TaskError'];
export type Quote = S['Quote'];
export type Metadata = S['Metadata'];

export type ChatMessage = S['ChatMessage'];
export type ChatContentPart = S['ChatContentPart'];
export type ChatTool = S['ChatTool'];
export type ChatToolCall = S['ChatToolCall'];
export type ChatCompletionRequest = S['ChatCompletionRequest'];
export type ChatCompletion = S['ChatCompletion'];
export type ChatCompletionChunk = S['ChatCompletionChunk'];
export type ChatUsage = S['ChatUsage'];
export type FinishReason = S['FinishReason'];

export type EmbeddingsRequest = S['EmbeddingsRequest'];
export type EmbeddingsResponse = S['EmbeddingsResponse'];

export type ImageGenerationRequest = S['ImageGenerationRequest'];
export type ImageEditRequest = S['ImageEditRequest'];
export type ImagesResponse = S['ImagesResponse'];

export type SpeechRequest = S['SpeechRequest'];
export type TranscriptionResponse = S['TranscriptionResponse'];
export type Usage = S['Usage'];

export type TaskStatus = S['TaskStatus'];
export type TaskCreateRequest = S['TaskCreateRequest'];
export type Task = S['Task'];
export type TaskList = S['TaskList'];

export type FileCreateRequest = S['FileCreateRequest'];
export type FileObject = S['File'];
export type FileMedia = S['FileMedia'];
export type FileUpdateRequest = S['FileUpdateRequest'];
export type FileList = S['FileList'];
export type FileDeleted = S['FileDeleted'];
export type FileUsage = S['FileUsage'];

export type Modality = S['Modality'];
export type Meter = S['Meter'];
export type PriceItem = S['PriceItem'];
export type ModelPricing = S['ModelPricing'];
export type Model = S['Model'];
export type ModelDetail = S['ModelDetail'];
export type ModelList = S['ModelList'];

export type Account = S['Account'];
/** `account.concurrency`: the spend window and every concurrency pool of the account. */
export type AccountConcurrency = S['Account']['concurrency'];
/** The pool shared by a category's models that have no pool of their own. */
export type ConcurrencyCategoryPool = S['ConcurrencyCategoryPool'];
/** A model with a concurrency pool of its own. */
export type ConcurrencyModelPool = S['ConcurrencyModelPool'];
export type ConcurrencyNextTier = S['ConcurrencyNextTier'];

export type TaskEvent = S['TaskEvent'];
export type BalanceLowEvent = S['BalanceLowEvent'];
export type WebhookTestEvent = S['WebhookTestEvent'];
/** Every event a webhook endpoint can receive. Narrow on `type`. */
export type WebhookEvent = TaskEvent | BalanceLowEvent | WebhookTestEvent;

export type MessageCreateRequest = S['MessageCreateRequest'];
export type Message = S['Message'];
export type MessageStreamEvent = S['MessageStreamEvent'];

export type ResponseCreateRequest = S['ResponseCreateRequest'];
export type Response = S['Response'];
export type ResponseStreamEvent = S['ResponseStreamEvent'];

export type VideoCreateRequest = S['VideoCreateRequest'];
export type Video = S['Video'];
export type VideoList = S['VideoList'];
export type VideoDeleted = S['VideoDeleted'];
export type VideoStatus = S['VideoStatus'];

/** Transport facts of a response, read from the platform headers. */
export interface ResponseMeta {
  /** HTTP status of the final attempt. */
  status: number;
  /** `X-Request-Id`: quote it in support requests. */
  requestId: string | undefined;
  /** `X-Cost`: the final charge of a billable call (4 decimals), when sent. */
  cost: Money | undefined;
  /** Abuse-protection budget of the current window (`X-RateLimit-*`), when sent. */
  rateLimit: { limit: number; remaining: number; reset: number } | undefined;
  /**
   * `X-Concurrency-*` of a synchronous generation response: `limit` of the concurrency pool this
   * request counted in, and `remaining`, how many more requests you can start now (the pool's free
   * slots once it was admitted, or fewer when the API key's own concurrency limit leaves fewer).
   * `undefined` when the pool is unlimited or the call is not one.
   */
  concurrency: { limit: number; remaining: number } | undefined;
  /** The `Idempotency-Key` the SDK sent (POST only); reuse it to replay the call safely. */
  idempotencyKey: string | undefined;
  headers: Headers;
}

/** A response object with its transport facts under the non-enumerable `_meta` property. */
export type WithMeta<T> = T & { readonly _meta: ResponseMeta };

/**
 * `Omit` that keeps the named properties of a type with an index signature (the request types
 * accept extra model parameters; the built-in `Omit` would collapse them into the signature).
 */
export type Without<T, K extends PropertyKey> = { [P in keyof T as P extends K ? never : P]: T[P] };

/** Request params of a method that is not a quote: `dry_run` belongs to `quote()`. */
export type NoDryRun = { dry_run?: never };
