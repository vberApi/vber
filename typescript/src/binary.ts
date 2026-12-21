import type { ResponseMeta } from './types.js';

/** A binary response (speech audio, a downloaded result file). Read its body once. */
export class BinaryResponse {
  constructor(
    private readonly response: Response,
    readonly _meta: ResponseMeta,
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
    return this.response.body;
  }

  arrayBuffer(): Promise<ArrayBuffer> {
    return this.response.arrayBuffer();
  }

  async bytes(): Promise<Uint8Array> {
    return new Uint8Array(await this.response.arrayBuffer());
  }

  blob(): Promise<Blob> {
    return this.response.blob();
  }

  text(): Promise<string> {
    return this.response.text();
  }
}
