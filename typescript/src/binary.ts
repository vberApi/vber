import { bodyError, guardBody } from './core/body.js';
import type { ResponseMeta } from './types.js';

/**
 * A binary response (speech audio, a downloaded result file). Read its body once. A connection lost
 * while it is being read throws `APIConnectionError`; it is not retried.
 */
export class BinaryResponse {
  private guarded: ReadableStream<Uint8Array> | undefined;

  constructor(
    private readonly response: Response,
    readonly _meta: ResponseMeta,
    private readonly signal?: AbortSignal,
  ) {}

  /** `Content-Type` of the body, e.g. `audio/mpeg` or `video/mp4`. */
  get contentType(): string | undefined {
    return this.response.headers.get('content-type') ?? undefined;
  }

  /** The final URL the bytes came from (a result file on the platform CDN). */
  get url(): string {
    return this.response.url;
  }

  /** The body as a web stream, for piping large files without buffering them. */
  get body(): ReadableStream<Uint8Array> | null {
    if (!this.response.body) return null;
    return (this.guarded ??= guardBody(this.response.body, this.signal, this._meta.idempotencyKey));
  }

  arrayBuffer(): Promise<ArrayBuffer> {
    return this.read(() => this.response.arrayBuffer());
  }

  async bytes(): Promise<Uint8Array> {
    return new Uint8Array(await this.arrayBuffer());
  }

  blob(): Promise<Blob> {
    return this.read(() => this.response.blob());
  }

  text(): Promise<string> {
    return this.read(() => this.response.text());
  }

  private async read<T>(body: () => Promise<T>): Promise<T> {
    // Reading twice is the caller's mistake, not a lost connection.
    if (this.response.bodyUsed) return body();
    try {
      return await body();
    } catch (err) {
      throw bodyError(err, this.signal, this._meta.idempotencyKey);
    }
  }
}
