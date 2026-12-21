// Runtime-neutral helpers: only Web APIs (fetch, Web Crypto, TextDecoder, AbortController) so the
// SDK runs unchanged on Node 18+, Deno, Bun and edge runtimes.

import { VERSION } from '../version.js';

declare const Deno: { env: { get(name: string): string | undefined }; version?: { deno: string } } | undefined;
declare const Bun: { version: string } | undefined;
declare const process: { env?: Record<string, string | undefined>; version?: string } | undefined;

/** Reads an environment variable where the runtime has one (never throws). */
export function readEnv(name: string): string | undefined {
  try {
    if (typeof process !== 'undefined' && process?.env) {
      const v = process.env[name];
      if (v !== undefined && v !== '') return v.trim();
    }
  } catch {
    /* no process object */
  }
  try {
    if (typeof Deno !== 'undefined') {
      const v = Deno.env.get(name);
      if (v) return v.trim();
    }
  } catch {
    /* Deno without --allow-env */
  }
  return undefined;
}

/** True in a web page, where shipping an API key exposes it to every visitor. */
export function isBrowser(): boolean {
  const g = globalThis as { window?: unknown; document?: unknown };
  return typeof g.window !== 'undefined' && typeof g.document !== 'undefined' && typeof Deno === 'undefined';
}

export function userAgent(): string {
  let rt = 'unknown';
  try {
    if (typeof Bun !== 'undefined') rt = `bun/${Bun.version}`;
    else if (typeof Deno !== 'undefined') rt = `deno/${Deno.version?.deno ?? '?'}`;
    else if (typeof process !== 'undefined' && process?.version) rt = `node/${process.version.replace(/^v/, '')}`;
    else if (typeof (globalThis as { EdgeRuntime?: unknown }).EdgeRuntime !== 'undefined') rt = 'edge';
  } catch {
    /* keep unknown */
  }
  return `vber-sdk-js/${VERSION} (${rt})`;
}

let cryptoPromise: Promise<Crypto> | undefined;

/** Web Crypto: the global one, or node:crypto's on Node 18 (where the global is behind a flag). */
export function getCrypto(): Promise<Crypto> {
  const g = (globalThis as { crypto?: Crypto }).crypto;
  if (g?.subtle) return Promise.resolve(g);
  cryptoPromise ??= (async () => {
    // A variable specifier keeps bundlers for edge targets from resolving a Node built-in.
    const spec = 'node:crypto';
    const mod = (await import(/* webpackIgnore: true */ /* @vite-ignore */ spec)) as { webcrypto: Crypto };
    return mod.webcrypto;
  })();
  return cryptoPromise;
}

export async function randomUUID(): Promise<string> {
  const c = await getCrypto();
  if (typeof c.randomUUID === 'function') return c.randomUUID();
  const b = c.getRandomValues(new Uint8Array(16));
  b[6] = (b[6]! & 0x0f) | 0x40;
  b[8] = (b[8]! & 0x3f) | 0x80;
  const h = Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('');
  return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
}

/** Resolves after `ms`, or rejects with the signal's reason when it aborts first. */
export function sleep(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(signal.reason);
    const t = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, ms);
    const onAbort = () => {
      clearTimeout(t);
      reject(signal!.reason);
    };
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

export function toHex(buf: ArrayBuffer): string {
  return Array.from(new Uint8Array(buf), (x) => x.toString(16).padStart(2, '0')).join('');
}
