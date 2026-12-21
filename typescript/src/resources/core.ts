import type { HttpCore } from '../core/http.js';

export abstract class APIResource {
  constructor(protected readonly http: HttpCore) {}
}

export function enc(id: string): string {
  if (!id) throw new TypeError('an id is required');
  return encodeURIComponent(id);
}

/** `Prefer: wait=N` (1 ≤ N ≤ 60) and a request timeout long enough to cover the wait. */
export function preferWait(wait: number | undefined, timeout: number): { headers: Record<string, string>; timeout: number } | undefined {
  if (wait === undefined || wait <= 0) return undefined;
  const n = Math.min(60, Math.max(1, Math.round(wait)));
  return { headers: { prefer: `wait=${n}` }, timeout: Math.max(timeout, (n + 15) * 1000) };
}
