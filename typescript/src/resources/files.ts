import type { RequestOptions } from '../core/http.js';
import { getCrypto, sleep, toHex, userAgent } from '../core/runtime.js';
import { toBlob, type Uploadable } from '../core/uploads.js';
import { APIConnectionError, FileRejectedError, VberError } from '../errors.js';
import { answeredURL, apiErrorOf, fileError, isAPIOrigin } from '../core/download.js';
import type { Account, FileCreateRequest, FileObject, WithMeta } from '../types.js';
import { APIResource, enc } from './core.js';

export interface FileUploadOptions extends RequestOptions {
  filename: string;
  /** MIME type, e.g. `image/png`. Taken from a `Blob`'s type when omitted. */
  contentType?: string;
  /** Wait until the file is `ready` (default true); give up after `readyTimeout` ms (default 60 s). */
  waitReady?: boolean;
  readyTimeout?: number;
}

// The HTTP stack sets these itself; a pre-signed upload must not override them.
const TRANSPORT_HEADERS = new Set(['host', 'content-length', 'connection', 'expect', 'upgrade', 'transfer-encoding']);

function transportSafe(h: Record<string, string>): Record<string, string> {
  return Object.fromEntries(Object.entries(h).filter(([k]) => !TRANSPORT_HEADERS.has(k.toLowerCase())));
}

/** Input files for URL parameters (reference images, audio, video). */
export class Files extends APIResource {
  /** Registers a file and returns its pre-signed upload instructions (`upload`). */
  create(params: FileCreateRequest, opts?: RequestOptions): Promise<WithMeta<FileObject>> {
    return this.http.json({ method: 'POST', path: '/v1/files', body: params }, opts);
  }

  retrieve(id: string, opts?: RequestOptions): Promise<WithMeta<FileObject>> {
    return this.http.json({ method: 'GET', path: `/v1/files/${enc(id)}` }, opts);
  }

  /**
   * Uploads bytes in one call: registers the file (with its SHA-256), PUTs the bytes to the
   * pre-signed URL (without the API key) and waits until it is `ready`. Pass `file.url` to any URL
   * input parameter.
   */
  async upload(data: Uploadable, opts: FileUploadOptions): Promise<WithMeta<FileObject>> {
    const blob = toBlob(data, opts.contentType);
    const contentType = opts.contentType || blob.type;
    if (!contentType) throw new VberError('files.upload needs a contentType (e.g. "image/png")');
    const bytes = await blob.arrayBuffer();
    const sha256 = toHex(await (await getCrypto()).subtle.digest('SHA-256', bytes));
    const file = await this.create({ filename: opts.filename, content_type: contentType, size: bytes.byteLength, sha256 }, opts);
    if (!file.upload) throw new VberError('the file has no upload instructions');
    let res: Response;
    try {
      res = await this.http.config.fetch(file.upload.url, {
        method: file.upload.method,
        headers: { ...transportSafe(file.upload.headers), 'user-agent': userAgent() },
        body: bytes,
        signal: opts.signal,
      });
    } catch (err) {
      throw new APIConnectionError('uploading the file failed', { cause: err });
    }
    if (!res.ok) {
      const answered = answeredURL(res, new URL(file.upload.url));
      // An upload URL on the API's own origin answers with the API's error envelope.
      if (isAPIOrigin(this.http, answered)) throw apiErrorOf(res.status, await res.text().catch(() => ''), res.headers);
      // The storage's own error body names the bucket and key: keep only the status and host.
      await res.body?.cancel().catch(() => undefined);
      throw fileError(res.status, answered.host, res.headers, 'upload');
    }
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
