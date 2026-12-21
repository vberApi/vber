// Node.js / Bun / Deno file-system helpers: `import { saveTo, readUpload } from '@vber.ai/sdk/node'`.
// Kept out of the main entry point so edge bundles never see a Node built-in.
import { open, readFile } from 'node:fs/promises';
import { basename, extname } from 'node:path';
import type { BinaryResponse } from './binary.js';

/** Streams a binary response (a downloaded result, synthesised speech) to a file; returns bytes written. */
export async function saveTo(result: BinaryResponse, path: string): Promise<number> {
  const body = result.body;
  const fh = await open(path, 'w');
  let written = 0;
  try {
    if (!body) return 0;
    const reader = body.getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      await fh.write(value);
      written += value.byteLength;
    }
  } finally {
    await fh.close();
  }
  return written;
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
