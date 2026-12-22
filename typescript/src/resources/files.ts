import type { RequestOptions } from '../core/http.js';
import { getCrypto, sleep, toHex, userAgent } from '../core/runtime.js';
import { toBlob, type Uploadable } from '../core/uploads.js';
import type { BinaryResponse } from '../binary.js';
import { APIConnectionError, FileRejectedError, NotFoundError, VberError } from '../errors.js';
import { answeredURL, apiErrorOf, downloadURL, fileError, isAPIOrigin } from '../core/download.js';
import { Page } from '../pagination.js';
import type {
  Account,
  FileCreateRequest,
  FileDeleted,
  FileList,
  FileObject,
  FileUpdateRequest,
  FileUsage,
  WithMeta,
} from '../types.js';
import { APIResource, enc } from './core.js';

export interface FileUploadOptions extends RequestOptions {
  filename: string;
  /** MIME type, e.g. `image/png`. Taken from a `Blob`'s type when omitted. */
  contentType?: string;
  /** Wait until the file is `ready` (default true); give up after `readyTimeout` ms (default 60 s). */
  waitReady?: boolean;
  readyTimeout?: number;
  /** `"library"` keeps the file in the asset library until it is deleted; omitted, it is a one-off input that expires. */
  purpose?: FileCreateRequest['purpose'];
  /** Library only: folder path, segments separated by `/`. */
  folder?: string;
  /** Library only. */
  tags?: string[];
}

export interface FileListParams {
  cursor?: string;
  limit?: number;
  /** Only the files in this folder (`""` is the top level). */
  folder?: string;
  /** With `folder`, include the folders below it. */
  recursive?: boolean;
  type?: 'image' | 'video' | 'audio';
  tag?: string;
  /** Only files whose name contains this text. */
  q?: string;
}

// The HTTP stack sets these itself; a pre-signed upload must not override them.
const TRANSPORT_HEADERS = new Set(['host', 'content-length', 'connection', 'expect', 'upgrade', 'transfer-encoding']);

function transportSafe(h: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(h).filter(([k]) => !TRANSPORT_HEADERS.has(k.toLowerCase())));
}

/** Input files for URL parameters (reference images, audio, video), and the account's asset library. */
export class Files extends APIResource {
  /**
   * Registers a file and returns its pre-signed upload instructions (`upload`). With
   * `purpose: "library"` (which needs `sha256`) a file the library already holds comes back as it
   * is, without `upload`: there is nothing to send.
   */
  create(params: FileCreateRequest, opts?: RequestOptions): Promise<WithMeta<FileObject>> {
    return this.http.json({ method: 'POST', path: '/v1/files', body: params }, opts);
  }

  retrieve(id: string, opts?: RequestOptions): Promise<WithMeta<FileObject>> {
    return this.http.json({ method: 'GET', path: `/v1/files/${enc(id)}` }, opts);
  }

  /** Lists the asset library, newest first. `for await (const f of await client.files.list())` walks every page. */
  async list(params: FileListParams = {}, opts?: RequestOptions): Promise<Page<FileObject>> {
    const res = await this.http.json<FileList>({ method: 'GET', path: '/v1/files', query: { ...params } }, opts);
    return new Page(res.data, res.next_cursor, (cursor) => this.list({ ...params, cursor }, opts), res._meta);
  }

  /** Renames, moves (`folder`; `""` is the top level) or re-tags a library file. */
  update(id: string, params: FileUpdateRequest, opts?: RequestOptions): Promise<WithMeta<FileObject>> {
    return this.http.json({ method: 'PATCH', path: `/v1/files/${enc(id)}`, body: params }, opts);
  }

  /** Deletes a file and its content at once. */
  delete(id: string, opts?: RequestOptions): Promise<WithMeta<FileDeleted>> {
    return this.http.json({ method: 'DELETE', path: `/v1/files/${enc(id)}` }, opts);
  }

  /**
   * What the asset library holds against what it may hold, with its folders, and whether the
   * account has opened it (`enabled`). While it is not open, `min_paid` is the total the account
   * must have paid before it can open it (`"0.0000"`: no condition), `paid` what it has paid so
   * far and `eligible` whether `enable()` would succeed now.
   */
  usage(opts?: RequestOptions): Promise<WithMeta<FileUsage>> {
    return this.http.json({ method: 'GET', path: '/v1/files/usage' }, opts);
  }

  /**
   * Opens the account's asset library; nothing can be added to it before. Done once per account
   * and free; opening an open library changes nothing. An account that has not paid `min_paid` in
   * total yet is refused with a `BadRequestError` (`invalid_parameter`) whose message names both
   * amounts. `upload` never opens the library for you.
   */
  enable(opts?: RequestOptions): Promise<WithMeta<FileUsage>> {
    return this.http.json({ method: 'POST', path: '/v1/files/enable' }, opts);
  }

  /**
   * Downloads the content of a library file. The API answers with a redirect to a short-lived
   * storage link; the SDK follows it itself so the API key never leaves for the storage.
   */
  async downloadContent(id: string, opts: RequestOptions = {}): Promise<BinaryResponse> {
    const { response } = await this.http.send(
      { method: 'GET', path: `/v1/files/${enc(id)}/content`, raw: true, manualRedirect: true },
      opts,
    );
    const location = response.headers.get('location');
    await response.body?.cancel().catch(() => undefined);
    if (!location) {
      if (response.status === 404) throw new NotFoundError({ status: 404, message: 'no content for this file' });
      throw new VberError(`expected a redirect to the file, got HTTP ${response.status}`);
    }
    return downloadURL(this.http, new URL(location, this.http.config.baseURL).toString(), opts);
  }

  /**
   * Uploads bytes in one call: registers the file (with its SHA-256), PUTs the bytes to the
   * pre-signed URL (without the API key) and waits until it is `ready`. Pass `file.url` (or
   * `file.id`) to any URL input parameter. With `purpose: "library"` the file is kept until it is
   * deleted, and bytes the library already holds are not sent again: that file is returned.
   */
  async upload(data: Uploadable, opts: FileUploadOptions): Promise<WithMeta<FileObject>> {
    const blob = toBlob(data, opts.contentType);
    const contentType = opts.contentType || blob.type;
    if (!contentType) throw new VberError('files.upload needs a contentType (e.g. "image/png")');
    const bytes = await blob.arrayBuffer();
    const sha256 = toHex(await (await getCrypto()).subtle.digest('SHA-256', bytes));
    const params: FileCreateRequest = { filename: opts.filename, content_type: contentType, size: bytes.byteLength, sha256 };
    if (opts.purpose !== undefined) params.purpose = opts.purpose;
    if (opts.folder !== undefined) params.folder = opts.folder;
    if (opts.tags !== undefined) params.tags = opts.tags;
    const file = await this.create(params, opts);
    const upload = file.upload;
    if (upload) await this.put(upload, bytes, opts);
    // No upload instructions: the library already holds these bytes, there is nothing to send.
    else if (opts.purpose !== 'library') throw new VberError('the file has no upload instructions');
    else if (file.status === 'ready') return file;
    if (opts.waitReady === false) return file;
    const deadline = Date.now() + (opts.readyTimeout ?? 60_000);
    let interval = 250;
    for (;;) {
      const current = await this.retrieve(file.id, opts);
      if (current.status === 'ready') return current;
      if (current.status === 'rejected') throw new FileRejectedError(`file ${current.id} was rejected by validation`);
      if (Date.now() > deadline) throw new VberError(`file ${current.id} is still ${current.status} after the wait`);
      await sleep(interval, opts.signal);
      interval = Math.min(2000, interval * 2);
    }
  }

  private async put(upload: NonNullable<FileObject['upload']>, bytes: ArrayBuffer, opts: RequestOptions): Promise<void> {
    let res: Response;
    try {
      res = await this.http.config.fetch(upload.url, {
        method: upload.method,
        headers: { ...transportSafe(upload.headers), 'user-agent': userAgent() },
        body: bytes,
        signal: opts.signal,
      });
    } catch (err) {
      if (opts.signal?.aborted) throw opts.signal.reason;
      throw new APIConnectionError('uploading the file failed', { cause: err });
    }
    if (!res.ok) {
      const answered = answeredURL(res, new URL(upload.url));
      // An upload URL on the API's own origin answers with the API's error envelope.
      if (isAPIOrigin(this.http, answered)) throw apiErrorOf(res.status, await res.text().catch(() => ''), res.headers);
      // The storage's own error body names the bucket and key: keep only the status and host.
      await res.body?.cancel().catch(() => undefined);
      throw fileError(res.status, answered.host, res.headers, 'upload');
    }
  }
}

export class AccountResource extends APIResource {
  /**
   * Balance, available amount, the concurrency limit of every pool with what is in use and queued,
   * and the limits of the calling key.
   */
  retrieve(opts?: RequestOptions): Promise<WithMeta<Account>> {
    return this.http.json({ method: 'GET', path: '/v1/account' }, opts);
  }
}
