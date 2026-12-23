import { withIdempotencyKey } from './core/annotate.js';
import { guardBody } from './core/body.js';
import { APIError, makeAPIError } from './errors.js';
import type { ChatCompletion, ChatCompletionChunk, ChatToolCall, ChatUsage, ResponseMeta } from './types.js';

/** One server-sent event. */
export interface ServerSentEvent {
  event: string | undefined;
  data: string;
  id: string | undefined;
}

/** Parses a byte stream as server-sent events (WHATWG rules: CRLF/LF/CR, multi-line data, comments). */
export async function* parseSSE(body: ReadableStream<Uint8Array>): AsyncGenerator<ServerSentEvent> {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let buf = '';
  let event: string | undefined;
  let id: string | undefined;
  let data: string[] = [];
  const flush = (): ServerSentEvent | undefined => {
    if (data.length === 0 && event === undefined) return undefined;
    const out = { event, data: data.join('\n'), id };
    event = undefined;
    data = [];
    return out;
  };
  try {
    for (;;) {
      const { done, value } = await reader.read();
      buf += done ? decoder.decode() : decoder.decode(value, { stream: true });
      let nl: number;
      while ((nl = buf.search(/\r\n|\r|\n/)) >= 0) {
        // A lone trailing CR may be the first half of CRLF: wait for the next chunk.
        if (buf[nl] === '\r' && nl === buf.length - 1 && !done) break;
        const line = buf.slice(0, nl);
        buf = buf.slice(nl + (buf.startsWith('\r\n', nl) ? 2 : 1));
        if (line === '') {
          const ev = flush();
          if (ev) yield ev;
          continue;
        }
        if (line.startsWith(':')) continue;
        const colon = line.indexOf(':');
        const field = colon < 0 ? line : line.slice(0, colon);
        let value = colon < 0 ? '' : line.slice(colon + 1);
        if (value.startsWith(' ')) value = value.slice(1);
        if (field === 'data') data.push(value);
        else if (field === 'event') event = value;
        else if (field === 'id') id = value;
      }
      if (done) {
        if (buf) {
          if (buf.startsWith('data:')) data.push(buf.slice(5).replace(/^ /, ''));
          buf = '';
        }
        const ev = flush();
        if (ev) yield ev;
        return;
      }
    }
  } finally {
    reader.releaseLock();
  }
}

/**
 * A streamed response: iterate it with `for await`. Each item is one parsed JSON event. An error
 * event (`{"error": {...}}` or an Anthropic `event: error`) is thrown as the matching typed
 * `APIError`; the tokens produced until then are still charged, as the platform documents. A
 * connection lost mid-way is thrown as `APIConnectionError` and is not retried.
 */
export class Stream<T> implements AsyncIterable<T> {
  private consumed = false;

  constructor(
    private readonly response: globalThis.Response,
    /** Abort to stop reading and close the connection (the request is canceled server-side). */
    readonly controller: AbortController,
    readonly _meta: ResponseMeta,
  ) {}

  async *[Symbol.asyncIterator](): AsyncIterator<T> {
    if (this.consumed) throw new Error('a Stream can be iterated only once');
    this.consumed = true;
    const body = this.response.body;
    if (!body) return;
    const key = this._meta.idempotencyKey;
    let finished = false;
    try {
      for await (const sse of parseSSE(guardBody(body, this.controller.signal, key))) {
        if (sse.data === '[DONE]') {
          finished = true;
          return;
        }
        if (!sse.data) continue;
        let payload: unknown;
        try {
          payload = JSON.parse(sse.data);
        } catch {
          throw withIdempotencyKey(new APIError({ message: `malformed stream event: ${sse.data.slice(0, 200)}` }), key, true);
        }
        if (isErrorEvent(sse.event, payload)) throw withIdempotencyKey(makeAPIError(undefined, payload, this._meta.headers), key);
        yield payload as T;
      }
      finished = true;
    } finally {
      if (!finished) this.controller.abort();
    }
  }
}

function isErrorEvent(event: string | undefined, payload: unknown): boolean {
  if (event === 'error') return true;
  if (!payload || typeof payload !== 'object') return false;
  const p = payload as Record<string, unknown>;
  return 'error' in p && p.error !== null && (p.type === undefined || p.type === 'error') && p.object === undefined;
}

/** A chat completion stream with an accumulator for the whole answer. */
export class ChatCompletionStream extends Stream<ChatCompletionChunk> {
  /** The final `usage` (tokens and `cost`), once the stream has ended. */
  usage: ChatUsage | undefined;

  override async *[Symbol.asyncIterator](): AsyncIterator<ChatCompletionChunk> {
    const it = super[Symbol.asyncIterator]();
    for (;;) {
      const { done, value } = await it.next();
      if (done) return;
      if (value.usage) this.usage = value.usage;
      yield value;
    }
  }

  /** Reads the rest of the stream and joins it into one `ChatCompletion` (content, tool calls, usage). */
  async finalCompletion(): Promise<ChatCompletion> {
    let head: ChatCompletionChunk | undefined;
    const choices = new Map<
      number,
      { content: string; reasoning: string; refusal: string; finish: ChatCompletion['choices'][number]['finish_reason'] | null; tools: Map<number, ChatToolCall> }
    >();
    for await (const chunk of this) {
      head ??= chunk;
      for (const c of chunk.choices) {
        let acc = choices.get(c.index);
        if (!acc) {
          acc = { content: '', reasoning: '', refusal: '', finish: null, tools: new Map() };
          choices.set(c.index, acc);
        }
        if (c.delta.content) acc.content += c.delta.content;
        if (c.delta.reasoning_content) acc.reasoning += c.delta.reasoning_content;
        if (c.delta.refusal) acc.refusal += c.delta.refusal;
        if (c.finish_reason) acc.finish = c.finish_reason;
        for (const t of c.delta.tool_calls ?? []) {
          const prev = acc.tools.get(t.index) ?? { id: '', type: 'function' as const, function: { name: '', arguments: '' } };
          acc.tools.set(t.index, {
            id: t.id ?? prev.id,
            type: 'function',
            function: {
              name: prev.function.name + (t.function?.name ?? ''),
              arguments: prev.function.arguments + (t.function?.arguments ?? ''),
            },
          });
        }
      }
    }
    if (!head || !this.usage) {
      throw withIdempotencyKey(new APIError({ message: 'the stream ended before its final usage chunk' }), this._meta.idempotencyKey, true);
    }
    return {
      id: head.id,
      object: 'chat.completion',
      created: head.created,
      model: head.model,
      choices: [...choices.entries()]
        .sort(([a], [b]) => a - b)
        .map(([index, a]) => ({
          index,
          message: {
            role: 'assistant' as const,
            content: a.content || (a.tools.size ? null : ''),
            ...(a.reasoning ? { reasoning_content: a.reasoning } : {}),
            ...(a.refusal ? { refusal: a.refusal } : {}),
            ...(a.tools.size ? { tool_calls: [...a.tools.entries()].sort(([x], [y]) => x - y).map(([, t]) => t) } : {}),
          },
          finish_reason: a.finish ?? 'stop',
        })),
      usage: this.usage,
    };
  }
}
