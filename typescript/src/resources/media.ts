import { BinaryResponse } from '../binary.js';
import type { RequestOptions } from '../core/http.js';
import { appendField, isUploadable, type Uploadable } from '../core/uploads.js';
import type {
  ImageEditRequest,
  ImageGenerationRequest,
  ImagesResponse,
  Money,
  Quote,
  SpeechRequest,
  TranscriptionResponse,
  WithMeta,
  Without,
  NoDryRun,
} from '../types.js';
import { APIResource } from './core.js';

export type ImageGenerateParams = Without<ImageGenerationRequest, 'dry_run'> & NoDryRun;

/**
 * An image edit. `image` / `mask` are URLs (HTTPS, `data:` or a file URL from `files.upload`) sent
 * as JSON, or bytes (`Blob`, `Uint8Array`, `ArrayBuffer`) sent as `multipart/form-data`.
 */
export type ImageEditParams = Without<ImageEditRequest, 'image' | 'mask' | 'dry_run'> & NoDryRun & {
  image: string | string[] | Uploadable | Uploadable[];
  mask?: string | Uploadable;
};

export class Images extends APIResource {
  /** Generates images synchronously. URLs point to the platform CDN and expire with the result retention. */
  generate(params: ImageGenerateParams, opts?: RequestOptions): Promise<WithMeta<ImagesResponse>> {
    return this.http.json({ method: 'POST', path: '/v1/images/generations', body: params }, opts);
  }

  quote(params: ImageGenerateParams, opts?: RequestOptions): Promise<WithMeta<Quote>> {
    return this.http.json({ method: 'POST', path: '/v1/images/generations', body: { ...params, dry_run: true } }, opts);
  }

  edit(params: ImageEditParams, opts?: RequestOptions): Promise<WithMeta<ImagesResponse>> {
    const images = Array.isArray(params.image) ? params.image : [params.image];
    const binary = images.some(isUploadable) || isUploadable(params.mask);
    if (!binary) return this.http.json({ method: 'POST', path: '/v1/images/edits', body: params }, opts);
    const form = new FormData();
    for (const [k, v] of Object.entries(params)) {
      if (k === 'image') images.forEach((img, i) => appendField(form, 'image', img, `image-${i + 1}.png`));
      else if (k === 'mask') appendField(form, 'mask', v, 'mask.png');
      else appendField(form, k, v);
    }
    return this.http.json({ method: 'POST', path: '/v1/images/edits', form }, opts);
  }
}

export type SpeechCreateParams = Without<SpeechRequest, 'dry_run'> & NoDryRun;

export class Speech extends APIResource {
  /** Synthesises speech. The charge is `result._meta.cost` (`X-Cost`). */
  async create(params: SpeechCreateParams, opts?: RequestOptions): Promise<BinaryResponse> {
    const { response, meta, controller } = await this.http.send(
      { method: 'POST', path: '/v1/audio/speech', body: params, raw: true, headers: { accept: 'audio/*' } },
      opts,
    );
    return new BinaryResponse(response, meta, controller.signal);
  }

  quote(params: SpeechCreateParams, opts?: RequestOptions): Promise<WithMeta<Quote>> {
    return this.http.json({ method: 'POST', path: '/v1/audio/speech', body: { ...params, dry_run: true } }, opts);
  }
}

export interface TranscriptionCreateParams {
  file: Uploadable;
  /** File name sent with the part (its extension helps format detection). */
  filename?: string;
  model: string;
  language?: string;
  prompt?: string;
  response_format?: 'json' | 'verbose_json' | 'text' | 'srt' | 'vtt';
  temperature?: number;
  user?: string;
  /**
   * Limit on the cost estimate in USD (4-decimal string, e.g. `"0.5000"`). A request whose conservative
   * estimate is above it is refused with `MaxCostEstimateExceededError` before any work. It checks the
   * estimate only: the charge follows actual usage and can be above it.
   */
  max_cost_estimate?: Money;
  /** Further model parameters from the model `input_schema`. */
  [extra: string]: unknown;
}

export class Transcriptions extends APIResource {
  /** Transcribes audio. `text`, `srt` and `vtt` formats resolve to the plain text. */
  create(params: TranscriptionCreateParams & { response_format: 'text' | 'srt' | 'vtt' }, opts?: RequestOptions): Promise<string>;
  create(params: TranscriptionCreateParams, opts?: RequestOptions): Promise<WithMeta<TranscriptionResponse>>;
  async create(params: TranscriptionCreateParams, opts?: RequestOptions): Promise<WithMeta<TranscriptionResponse> | string> {
    const form = new FormData();
    const { file, filename, ...rest } = params;
    appendField(form, 'file', file, filename ?? 'audio');
    for (const [k, v] of Object.entries(rest)) appendField(form, k, v);
    if (params.response_format === 'text' || params.response_format === 'srt' || params.response_format === 'vtt') {
      const { text } = await this.http.send({ method: 'POST', path: '/v1/audio/transcriptions', form }, opts);
      return text;
    }
    return this.http.json({ method: 'POST', path: '/v1/audio/transcriptions', form }, opts);
  }
}

export class Audio extends APIResource {
  readonly speech = new Speech(this.http);
  readonly transcriptions = new Transcriptions(this.http);
}
