import { getCrypto, readEnv, toHex } from './core/runtime.js';
import { WebhookVerificationError } from './errors.js';
import type { WebhookEvent } from './types.js';

/** Name of the signature header (case-insensitive on the wire). */
export const SIGNATURE_HEADER = 'X-Vber-Signature';

export type HeaderSource = string | Headers | Record<string, string | string[] | undefined> | null | undefined;

export interface VerifyOptions {
  /** Signing secret(s). Several are accepted for a rotation. Default: `VBER_WEBHOOK_SECRET`. */
  secret?: string | string[];
  /** Maximum age of the signature timestamp in seconds (default 300; 0 disables the check). */
  tolerance?: number;
  /** Current Unix time in seconds (tests). */
  now?: number;
}

const encoder = new TextEncoder();

function headerValue(src: HeaderSource): string | undefined {
  if (src == null) return undefined;
  if (typeof src === 'string') return src;
  if (typeof (src as Headers).get === 'function') return (src as Headers).get(SIGNATURE_HEADER) ?? undefined;
  for (const [k, v] of Object.entries(src as Record<string, string | string[] | undefined>)) {
    if (k.toLowerCase() === SIGNATURE_HEADER.toLowerCase()) return Array.isArray(v) ? v.join(',') : v;
  }
  return undefined;
}

async function hmacHex(secret: string, message: Uint8Array): Promise<string> {
  const subtle = (await getCrypto()).subtle;
  const key = await subtle.importKey('raw', encoder.encode(secret), { name: 'HMAC', hash: 'SHA-256' }, false, ['sign']);
  return toHex(await subtle.sign('HMAC', key, message as BufferSource));
}

function timingSafeEqual(a: string, b: string): boolean {
  if (a.length !== b.length) return false;
  let diff = 0;
  for (let i = 0; i < a.length; i++) diff |= a.charCodeAt(i) ^ b.charCodeAt(i);
  return diff === 0;
}

function concat(a: Uint8Array, b: Uint8Array): Uint8Array {
  const out = new Uint8Array(a.length + b.length);
  out.set(a);
  out.set(b, a.length);
  return out;
}

/**
 * Verifies an `X-Vber-Signature` (`t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`, one
 * `v1` per active secret during a rotation) over the RAW request body, then parses the event.
 *
 * Pass the body exactly as received (string or bytes) — never a re-serialised object.
 * Deliveries are at-least-once: de-duplicate on `X-Event-Id` (equal to `event.id`).
 */
export async function verifyWebhook(
  payload: string | Uint8Array,
  signature: HeaderSource,
  opts: VerifyOptions = {},
): Promise<WebhookEvent> {
  const secrets = [opts.secret ?? readEnv('VBER_WEBHOOK_SECRET') ?? []].flat().filter(Boolean);
  if (secrets.length === 0) throw new WebhookVerificationError('no webhook secret: pass `secret` or set VBER_WEBHOOK_SECRET');
  const header = headerValue(signature);
  if (!header) throw new WebhookVerificationError(`missing ${SIGNATURE_HEADER} header`);
  let ts: string | undefined;
  const candidates: string[] = [];
  for (const part of header.split(',')) {
    const [k, v] = part.trim().split('=', 2) as [string, string | undefined];
    if (k === 't') ts = v;
    else if (k === 'v1' && v) candidates.push(v.toLowerCase());
  }
  if (!ts || !/^\d+$/.test(ts) || candidates.length === 0) throw new WebhookVerificationError('malformed signature header');
  const tolerance = opts.tolerance ?? 300;
  const now = opts.now ?? Math.floor(Date.now() / 1000);
  if (tolerance > 0 && Math.abs(now - Number(ts)) > tolerance) {
    throw new WebhookVerificationError('signature timestamp is outside the tolerance (replayed or clock skew)');
  }
  const body = typeof payload === 'string' ? encoder.encode(payload) : payload;
  const message = concat(encoder.encode(`${ts}.`), body);
  let ok = false;
  for (const secret of secrets) {
    const expected = await hmacHex(secret, message);
    for (const c of candidates) ok = timingSafeEqual(c, expected) || ok;
  }
  if (!ok) throw new WebhookVerificationError('signature does not match');
  try {
    return JSON.parse(typeof payload === 'string' ? payload : new TextDecoder().decode(payload)) as WebhookEvent;
  } catch {
    throw new WebhookVerificationError('the signed body is not JSON');
  }
}

/** Builds a signature header for `payload` — for tests of your own webhook handler. */
export async function signWebhook(payload: string | Uint8Array, secret: string, timestamp = Math.floor(Date.now() / 1000)): Promise<string> {
  const body = typeof payload === 'string' ? encoder.encode(payload) : payload;
  return `t=${timestamp},v1=${await hmacHex(secret, concat(encoder.encode(`${timestamp}.`), body))}`;
}

/** `client.webhooks`: the verifier bound to the client's `webhookSecret`. */
export class Webhooks {
  constructor(private readonly secret: string | string[] | undefined) {}

  verify(payload: string | Uint8Array, signature: HeaderSource, opts: VerifyOptions = {}): Promise<WebhookEvent> {
    return verifyWebhook(payload, signature, { secret: this.secret, ...opts });
  }

  sign(payload: string | Uint8Array, secret: string, timestamp?: number): Promise<string> {
    return signWebhook(payload, secret, timestamp);
  }
}
