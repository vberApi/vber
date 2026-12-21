// Test helpers: the shared recorded fixtures (sdks/fixtures) served through a fake fetch.
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
export const FIXTURES = resolve(here, '../../fixtures');
export const SPEC = resolve(here, '../../spec/openapi.json');

export function fixture(name) {
  return JSON.parse(readFileSync(resolve(FIXTURES, `${name}.json`), 'utf8'));
}

/** A Response built from a fixture's recorded `response` (or an inline one). */
export function respond(fx, overrides = {}) {
  const r = { ...(fx.response ?? fx), ...overrides };
  let body = null;
  if (r.body !== undefined) body = JSON.stringify(r.body);
  else if (r.body_text !== undefined) body = r.body_text;
  else if (r.body_base64 !== undefined) body = Buffer.from(r.body_base64, 'base64');
  const res = new Response(r.status === 302 || r.status === 204 ? null : body, { status: r.status, headers: r.headers ?? {} });
  if (r.url) Object.defineProperty(res, 'url', { value: r.url });
  return res;
}

/**
 * A fake fetch: `handler(req)` returns a Response (or throws). Every request is recorded with its
 * URL, method, lower-cased headers and decoded body.
 */
export function mockFetch(handler) {
  const calls = [];
  const fn = async (url, init = {}) => {
    const headers = {};
    for (const [k, v] of Object.entries(init.headers ?? {})) headers[k.toLowerCase()] = v;
    let body = init.body;
    let json;
    if (typeof body === 'string') {
      try {
        json = JSON.parse(body);
      } catch {
        /* not JSON */
      }
    }
    const req = { url: new URL(url), method: init.method ?? 'GET', headers, body, json, form: body instanceof FormData ? body : undefined, init };
    calls.push(req);
    if (init.signal?.aborted) throw init.signal.reason;
    return handler(req, calls.length - 1);
  };
  fn.calls = calls;
  return fn;
}

export const KEY = 'sk-vb-UnitTestKey000000000000000000000000000000';

/** Runs fn with the given environment variables (undefined deletes), restoring them afterwards. */
export async function withEnv(vars, fn) {
  const saved = {};
  for (const [k, v] of Object.entries(vars)) {
    saved[k] = process.env[k];
    if (v === undefined) delete process.env[k];
    else process.env[k] = v;
  }
  try {
    return await fn();
  } finally {
    for (const [k, v] of Object.entries(saved)) {
      if (v === undefined) delete process.env[k];
      else process.env[k] = v;
    }
  }
}
