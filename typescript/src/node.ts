// Node.js / Bun / Deno file-system helpers: `import { saveTo, readUpload } from '@vber.ai/sdk/node'`.
// Kept out of the main entry point so edge bundles never see a Node built-in.
import { randomBytes } from 'node:crypto';
import { chmod, open, readFile, realpath, rename, rm, stat, type FileHandle } from 'node:fs/promises';
import { basename, dirname, extname, join } from 'node:path';
import type { BinaryResponse } from './binary.js';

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

const TYPES: Record<string, string> = {
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.gif': 'image/gif',
  '.mp4': 'video/mp4',
  '.mov': 'video/quicktime',
  '.webm': 'video/webm',
  '.mp3': 'audio/mpeg',
  '.wav': 'audio/wav',
  '.m4a': 'audio/mp4',
  '.ogg': 'audio/ogg',
  '.flac': 'audio/flac',
};

/** Reads a local file for `files.upload` / multipart inputs, with its name and a guessed MIME type. */
export async function readUpload(path: string): Promise<{ data: Uint8Array; filename: string; contentType: string }> {
  const data = new Uint8Array(await readFile(path));
  return {
    data,
    filename: basename(path),
    contentType: TYPES[extname(path).toLowerCase()] ?? 'application/octet-stream',
  };
}
