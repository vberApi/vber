import type { RequestOptions } from '../core/http.js';
import { ChatCompletionStream, Stream } from '../streaming.js';
import type {
  ChatCompletion,
  ChatCompletionRequest,
  EmbeddingsRequest,
  EmbeddingsResponse,
  Message,
  MessageCreateRequest,
  MessageStreamEvent,
  Quote,
  Response,
  ResponseCreateRequest,
  ResponseStreamEvent,
  WithMeta,
  Without,
  NoDryRun,
} from '../types.js';
import { APIResource } from './core.js';

type Base<T> = Without<T, 'stream' | 'dry_run'> & NoDryRun;

export type ChatCompletionCreateParams = Base<ChatCompletionRequest> & { stream?: false };
export type ChatCompletionStreamParams = Base<ChatCompletionRequest> & { stream: true };

export class Completions extends APIResource {
  /** Creates a chat completion. With `stream: true` resolves to a `ChatCompletionStream`. */
  create(params: ChatCompletionCreateParams, opts?: RequestOptions): Promise<WithMeta<ChatCompletion>>;
  create(params: ChatCompletionStreamParams, opts?: RequestOptions): Promise<ChatCompletionStream>;
  async create(
    params: ChatCompletionCreateParams | ChatCompletionStreamParams,
    opts?: RequestOptions,
  ): Promise<WithMeta<ChatCompletion> | ChatCompletionStream> {
    if (params.stream) {
      const { response, controller, meta } = await this.http.send(
        { method: 'POST', path: '/v1/chat/completions', body: params, raw: true, headers: { accept: 'text/event-stream' } },
        opts,
      );
      return new ChatCompletionStream(response, controller, meta);
    }
    return this.http.json({ method: 'POST', path: '/v1/chat/completions', body: params }, opts);
  }

  /** Shorthand for `create({ ...params, stream: true })`. */
  stream(params: Base<ChatCompletionRequest>, opts?: RequestOptions): Promise<ChatCompletionStream> {
    return this.create({ ...params, stream: true }, opts);
  }

  /** Prices the request (`dry_run`) without running or charging it. */
  quote(params: Base<ChatCompletionRequest>, opts?: RequestOptions): Promise<WithMeta<Quote>> {
    return this.http.json({ method: 'POST', path: '/v1/chat/completions', body: { ...params, dry_run: true } }, opts);
  }
}

export class Chat extends APIResource {
  readonly completions = new Completions(this.http);
}

export type EmbeddingCreateParams = Without<EmbeddingsRequest, 'dry_run'> & NoDryRun;

export class Embeddings extends APIResource {
  create(params: EmbeddingCreateParams, opts?: RequestOptions): Promise<WithMeta<EmbeddingsResponse>> {
    return this.http.json({ method: 'POST', path: '/v1/embeddings', body: params }, opts);
  }

  quote(params: EmbeddingCreateParams, opts?: RequestOptions): Promise<WithMeta<Quote>> {
    return this.http.json({ method: 'POST', path: '/v1/embeddings', body: { ...params, dry_run: true } }, opts);
  }
}

export type MessageCreateParams = Base<MessageCreateRequest> & { stream?: false };
export type MessageStreamParams = Base<MessageCreateRequest> & { stream: true };

/** Anthropic Messages-compatible endpoint (`/v1/messages`). */
export class Messages extends APIResource {
  create(params: MessageCreateParams, opts?: RequestOptions): Promise<WithMeta<Message>>;
  create(params: MessageStreamParams, opts?: RequestOptions): Promise<Stream<MessageStreamEvent>>;
  async create(
    params: MessageCreateParams | MessageStreamParams,
    opts?: RequestOptions,
  ): Promise<WithMeta<Message> | Stream<MessageStreamEvent>> {
    if (params.stream) {
      const { response, controller, meta } = await this.http.send(
        { method: 'POST', path: '/v1/messages', body: params, raw: true, headers: { accept: 'text/event-stream' } },
        opts,
      );
      return new Stream<MessageStreamEvent>(response, controller, meta);
    }
    return this.http.json({ method: 'POST', path: '/v1/messages', body: params }, opts);
  }

  quote(params: Base<MessageCreateRequest>, opts?: RequestOptions): Promise<WithMeta<Quote>> {
    return this.http.json({ method: 'POST', path: '/v1/messages', body: { ...params, dry_run: true } }, opts);
  }
}

export type ResponseCreateParams = Base<ResponseCreateRequest> & { stream?: false };
export type ResponseStreamParams = Base<ResponseCreateRequest> & { stream: true };

/** OpenAI Responses-compatible endpoint (`/v1/responses`, stateless). */
export class Responses extends APIResource {
  create(params: ResponseCreateParams, opts?: RequestOptions): Promise<WithMeta<Response>>;
  create(params: ResponseStreamParams, opts?: RequestOptions): Promise<Stream<ResponseStreamEvent>>;
  async create(
    params: ResponseCreateParams | ResponseStreamParams,
    opts?: RequestOptions,
  ): Promise<WithMeta<Response> | Stream<ResponseStreamEvent>> {
    if (params.stream) {
      const { response, controller, meta } = await this.http.send(
        { method: 'POST', path: '/v1/responses', body: params, raw: true, headers: { accept: 'text/event-stream' } },
        opts,
      );
      return new Stream<ResponseStreamEvent>(response, controller, meta);
    }
    return this.http.json({ method: 'POST', path: '/v1/responses', body: params }, opts);
  }

  quote(params: Base<ResponseCreateRequest>, opts?: RequestOptions): Promise<WithMeta<Quote>> {
    return this.http.json({ method: 'POST', path: '/v1/responses', body: { ...params, dry_run: true } }, opts);
  }
}
