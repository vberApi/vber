// Node.js / Bun / Deno file-system helpers: `import { saveTo, saveAll, readUpload } from '@vber.ai/sdk/node'`.
// Kept out of the main entry point so edge bundles never see a Node built-in.
import { randomBytes } from 'node:crypto';
import { chmod, mkdir, open, readFile, realpath, rename, rm, stat, type FileHandle } from 'node:fs/promises';
import { basename, dirname, extname, join } from 'node:path';
import type { BinaryResponse } from './binary.js';
import type { Vber } from './client.js';
import type { RequestOptions } from './core/http.js';
import { APIError, DownloadError, VberError } from './errors.js';
import { MEDIA_TYPES, extensionOfType, outputFiles, type OutputFile, type SavedFile } from './outputs.js';
import type { Task } from './types.js';

/**
 * Streams a binary response (a downloaded result, synthesised speech) to a file; returns bytes
 * written. The bytes go to a temporary file beside `path` that takes its place when they are all
 * there: a download that is cut leaves no partial file and an existing one as it was. A writable
 * file in a directory where no file can be created is written in place instead.
 */
export async function saveTo(result: BinaryResponse, path: string): Promise<number> {
  const existing = await stat(path).catch(() => undefined);
  if (existing && !existing.isFile()) {
    // A device or pipe (/dev/stdout): there is nothing to replace.
    const fh = await open(path, 'w');
    try {
      return await write(result, fh);
    } finally {
      await fh.close();
    }
  }
  const target = await realpath(path).catch(() => path); // write through a link
  const part = join(dirname(target), `.vber-${randomBytes(8).toString('hex')}.part`);
  let fh: FileHandle;
  try {
    fh = await open(part, 'wx');
  } catch (err) {
    const code = (err as NodeJS.ErrnoException).code;
    if (!existing || (code !== 'EACCES' && code !== 'EPERM')) throw err;
    // A directory that lets nobody create a file in it, holding a file that can be written: write
    // that file in place (a transfer cut off then leaves it partial).
    const direct = await open(target, 'w').catch(() => {
      throw err;
    });
    try {
      return await write(result, direct);
    } finally {
      await direct.close();
    }
  }
  try {
    let written: number;
    try {
      written = await write(result, fh);
    } finally {
      await fh.close();
    }
    if (existing) await chmod(part, existing.mode & 0o777);
    await rename(part, target);
    return written;
  } catch (err) {
    await rm(part, { force: true });
    throw err;
  }
}

async function write(result: BinaryResponse, fh: FileHandle): Promise<number> {
  const reader = result.body?.getReader();
  let written = 0;
  try {
    for (;;) {
      const chunk = await reader?.read();
      if (!chunk || chunk.done) return written;
      for (let at = 0; at < chunk.value.byteLength; ) at += (await fh.write(chunk.value, at)).bytesWritten;
      written += chunk.value.byteLength;
    }
  } catch (err) {
    await reader?.cancel().catch(() => undefined);
    throw err;
  }
}

/**
 * Streams every result file of a succeeded task into `directory/<task id>/`, under the names of
 * `outputFiles(task)`. A file already there is kept, so a second call fetches only what is missing; a
 * link that has expired is renewed. Throws `DownloadError` when a file could not be saved: the
 * others are kept.
 */
export async function saveAll(client: Vber, task: Task | string, directory: string, opts: RequestOptions = {}): Promise<SavedFile[]> {
  const t = typeof task === 'string' ? await client.tasks.retrieve(task, opts) : task;
  if (t.status !== 'succeeded') throw new VberError(`task ${t.id} is ${t.status}; only succeeded tasks have results`);
  let files = outputFiles(t);
  if (!files.length) throw new VberError(`task ${t.id} has no result files${t.output_expired ? ': they have expired' : ''}`);
  if (!/^[A-Za-z0-9_-]+$/.test(t.id)) throw new VberError(`not a task id: ${t.id}`);
  const folder = join(directory, t.id);
  await mkdir(folder, { recursive: true });

  const existing = async (file: OutputFile, path: string): Promise<SavedFile | undefined> => {
    const st = await stat(path).catch(() => undefined);
    return st?.isFile() ? { file, path, bytes: st.size, skipped: true } : undefined;
  };
  const save = async (file: OutputFile): Promise<SavedFile> => {
    let path = join(folder, file.filename);
    const there = await existing(file, path);
    if (there) return there;
    const result = await client.tasks.download({ ...t, output: { url: file.url } }, opts);
    if (!file.format) {
      path += extensionOfType(result.contentType);
      const typed = await existing(file, path);
      if (typed) {
        await result.body?.cancel();
        return typed;
      }
    }
    return { file, path, bytes: await saveTo(result, path), skipped: false };
  };

  const saved: SavedFile[] = [];
  const failed: DownloadError['failed'] = [];
  let renewable = true;
  for (let i = 0; i < files.length; i++) {
    try {
      saved.push(
        await save(files[i]!).catch(async (err: unknown) => {
          // A signed link lives shorter than its file: reading the task again gives a new one.
          if (!renewable || !(err instanceof APIError) || ![403, 404, 410].includes(err.status ?? 0)) throw err;
          const current = await client.tasks.retrieve(t.id, opts).catch(() => undefined);
          const fresh = new Map(outputFiles(current ?? {}).map((f) => [f.filename, f]));
          const old = files[i]!.url;
          files = files.map((f) => fresh.get(f.filename) ?? f);
          renewable = files[i]!.url !== old;
          if (!renewable) throw err;
          return save(files[i]!);
        }),
      );
    } catch (error) {
      if (opts.signal?.aborted) throw error;
      failed.push({ file: files[i]!, error });
    }
  }
  if (failed.length) throw new DownloadError(t.id, saved, failed);
  return saved;
}

/** Reads a local file for `files.upload` / multipart inputs, with its name and a guessed MIME type. */
export async function readUpload(path: string): Promise<{ data: Uint8Array; filename: string; contentType: string }> {
  const data = new Uint8Array(await readFile(path));
  return {
    data,
    filename: basename(path),
    contentType: MEDIA_TYPES[extname(path).slice(1).toLowerCase()] ?? 'application/octet-stream',
  };
}
