import type { BinaryResponse } from '../binary.js';
import { downloadURL } from '../core/download.js';
import type { RequestOptions } from '../core/http.js';
import { appendField, isUploadable, type Uploadable } from '../core/uploads.js';
import { NotFoundError, VberError } from '../errors.js';
import { Page } from '../pagination.js';
import type { NoDryRun, Quote, Video, VideoCreateRequest, VideoDeleted, VideoList, Without, WithMeta } from '../types.js';
import { APIResource, enc, preferWait } from './core.js';

/** The OpenAI Videos request. `input_reference` may also be image bytes (sent as multipart). */
export type VideoCreateParams = Without<VideoCreateRequest, 'dry_run' | 'input_reference'> & NoDryRun & {
  input_reference?: VideoCreateRequest['input_reference'] | Uploadable;
};

export interface VideoListParams {
  after?: string;
  limit?: number;
  order?: 'asc' | 'desc';
}

/** OpenAI Videos-compatible endpoints; every video is a task (`task_…`). */
export class Videos extends APIResource {
  create(params: VideoCreateParams, opts?: RequestOptions & { wait?: number }): Promise<WithMeta<Video>> {
    const pw = preferWait(opts?.wait, opts?.timeout ?? this.http.config.timeout);
    const o = pw ? { ...opts, timeout: pw.timeout } : opts;
    if (isUploadable(params.input_reference)) {
      const form = new FormData();
      for (const [k, v] of Object.entries(params)) appendField(form, k, v, k === 'input_reference' ? 'reference.png' : undefined);
      return this.http.json({ method: 'POST', path: '/v1/videos', form, headers: pw?.headers }, o);
    }
    return this.http.json({ method: 'POST', path: '/v1/videos', body: params, headers: pw?.headers }, o);
  }

  quote(params: Without<VideoCreateRequest, 'dry_run'>, opts?: RequestOptions): Promise<WithMeta<Quote>> {
    return this.http.json({ method: 'POST', path: '/v1/videos', body: { ...params, dry_run: true } }, opts);
  }

  retrieve(id: string, opts?: RequestOptions): Promise<WithMeta<Video>> {
    return this.http.json({ method: 'GET', path: `/v1/videos/${enc(id)}` }, opts);
  }

  /** Lists videos (newest first by default); iterate the page to walk all of them. */
  async list(params: VideoListParams = {}, opts?: RequestOptions): Promise<Page<Video>> {
    const res = await this.http.json<VideoList>({ method: 'GET', path: '/v1/videos', query: { ...params } }, opts);
    return new Page(res.data, res.has_more ? res.last_id : null, (after) => this.list({ ...params, after }, opts), res._meta);
  }

  /**
   * Deletes a finished video's files, or cancels one still `queued` (released in full, not charged).
   * A video that has started (`in_progress`) cannot be deleted until it completes:
   * `TaskNotCancellableError` (409 `task_not_cancellable`).
   */
  delete(id: string, opts?: RequestOptions): Promise<WithMeta<VideoDeleted>> {
    return this.http.json({ method: 'DELETE', path: `/v1/videos/${enc(id)}` }, opts);
  }

  /**
   * Downloads the MP4 (or `variant: "thumbnail"`, the still frame). The API answers with a redirect
   * to the platform CDN; the SDK follows it itself so the API key never leaves for the CDN.
   */
  async downloadContent(id: string, opts: RequestOptions & { variant?: 'video' | 'thumbnail' } = {}): Promise<BinaryResponse> {
    const { response } = await this.http.send(
      {
        method: 'GET',
        path: `/v1/videos/${enc(id)}/content`,
        query: { variant: opts.variant && opts.variant !== 'video' ? opts.variant : undefined },
        raw: true,
        manualRedirect: true,
      },
      opts,
    );
    const location = response.headers.get('location');
    await response.body?.cancel().catch(() => undefined);
    if (!location) {
      if (response.status === 404) throw new NotFoundError({ status: 404, message: 'no file for this video' });
      throw new VberError(`expected a redirect to the video file, got HTTP ${response.status}`);
    }
    return downloadURL(this.http, new URL(location, this.http.config.baseURL).toString(), opts);
  }
}
