import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  APIConnectionError,
  APITimeoutError,
  BadRequestError,
  ConflictError,
  QueueFullError,
  RateLimitError,
  ServiceUnavailableError,
  TaskNotCancellableError,
  Vber,
  VberError,
} from '../../dist/esm/index.js';
import { KEY, fixture, mockFetch, respond, withEnv } from '../helpers.mjs';

const client = (fetch, opts = {}) => new Vber({ apiKey: KEY, baseURL: 'http://api.test', fetch, ...opts });

test('reads the key and base URL from the environment and normalises /v1', () =>
  withEnv({ VBER_API_KEY: 'sk-vb-from-env', VBER_BASE_URL: 'https://gw.example/v1/' }, () => {
    const c = new Vber({ fetch: mockFetch(() => respond(fixture('account'))) });
    assert.equal(c.baseURL, 'https://gw.example');
  }));

test('a missing key is a configuration error; null means anonymous', async () => {
  await withEnv({ VBER_API_KEY: undefined }, () => assert.throws(() => new Vber({ fetch: () => {} }), VberError));
  const f = mockFetch(() => respond(fixture('models_list')));
  const anon = new Vber({ apiKey: null, baseURL: 'http://api.test', fetch: f });
  const list = await anon.models.list({ modality: 'video', locale: 'zh-TW' });
  assert.ok(list.data.length > 0);
  assert.equal(f.calls[0].headers.authorization, undefined);
  assert.equal(f.calls[0].url.searchParams.get('modality'), 'video');
  assert.equal(f.calls[0].url.searchParams.get('locale'), 'zh-TW');
});

test('refuses to run in a browser unless explicitly allowed', () => {
  globalThis.window = {};
  globalThis.document = {};
  try {
    assert.throws(() => client(() => {}), /browser/);
    assert.ok(client(() => {}, { dangerouslyAllowBrowser: true }));
  } finally {
    delete globalThis.window;
    delete globalThis.document;
  }
});

test('rejects a non-HTTP base URL', () => {
  assert.throws(() => client(() => {}, { baseURL: 'ftp://x' }), /invalid baseURL/);
});

test('sends the key, a user agent and default headers; exposes response meta', async () => {
  const f = mockFetch(() => respond(fixture('account')));
  const acct = await client(f, { defaultHeaders: { 'X-Trace': 'abc' } }).account.retrieve();
  const h = f.calls[0].headers;
  assert.equal(h.authorization, `Bearer ${KEY}`);
  assert.match(h['user-agent'], /^vber-sdk-js\/0\.2\.4 \(node\//);
  assert.equal(h['x-trace'], 'abc');
  assert.equal(h['idempotency-key'], undefined, 'GET carries no Idempotency-Key');
  assert.equal(acct.object, 'account');
  assert.equal(acct._meta.requestId, fixture('account').response.headers['X-Request-Id']);
  assert.equal(acct._meta.rateLimit.limit, 3000);
  assert.ok(!Object.keys(acct).includes('_meta'), '_meta is not enumerable');
  assert.ok(!JSON.stringify(acct).includes('_meta'));
});

test('POSTs carry an auto-generated Idempotency-Key, or the caller’s', async () => {
  const f = mockFetch(() => respond(fixture('chat_completion')));
  const c = client(f);
  const body = { model: 'dev-chat', messages: [{ role: 'user', content: 'hi' }] };
  const r = await c.chat.completions.create(body);
  assert.match(f.calls[0].headers['idempotency-key'], /^sdk-[0-9a-f-]{36}$/);
  assert.equal(r._meta.idempotencyKey, f.calls[0].headers['idempotency-key']);
  assert.equal(r._meta.cost, '0.0001');
  await c.chat.completions.create(body, { idempotencyKey: 'order-42' });
  assert.equal(f.calls[1].headers['idempotency-key'], 'order-42');
  assert.notEqual(f.calls[0].headers['idempotency-key'], (await c.chat.completions.create(body), f.calls[2].headers['idempotency-key']));
});

test('503 with Retry-After is retried with the same Idempotency-Key', async () => {
  const f = mockFetch((_req, i) => (i === 0 ? respond(fixture('error_503')) : respond(fixture('chat_completion'))));
  const started = Date.now();
  const r = await client(f).chat.completions.create({ model: 'dev-chat', messages: [] });
  assert.equal(f.calls.length, 2);
  assert.ok(Date.now() - started >= 900, 'waited Retry-After (1 s)');
  assert.equal(f.calls[0].headers['idempotency-key'], f.calls[1].headers['idempotency-key']);
  assert.equal(r.object, 'chat.completion');
});

test('a Retry-After longer than maxRetryDelay is thrown at once', async () => {
  const fx = fixture('error_429');
  const f = mockFetch(() => respond(fx, { headers: { ...fx.response.headers, 'Retry-After': '120' } }));
  await assert.rejects(client(f).tasks.create({ model: 'm', input: {} }), (e) => {
    assert.ok(e instanceof RateLimitError);
    assert.equal(e.retryAfter, 120);
    assert.equal(e.code, 'concurrency_limit_exceeded');
    assert.deepEqual(e.details, { limit: 5, in_use: 5, category: 'text', model: null });
    return true;
  });
  assert.equal(f.calls.length, 1);
});

test('retries stop after maxRetries and surface the last error', async () => {
  const f = mockFetch(() => respond(fixture('error_503'), { headers: { 'Retry-After': '0' } }));
  await assert.rejects(client(f, { maxRetries: 2 }).account.retrieve(), ServiceUnavailableError);
  assert.equal(f.calls.length, 3);
});

test('409 task_not_cancellable is never retried; 409 request_in_progress is', async () => {
  const f = mockFetch(() => respond(fixture('error_409_not_cancellable')));
  await assert.rejects(client(f, { maxRetries: 2 }).tasks.cancel('task_1'), (e) => e instanceof TaskNotCancellableError && e instanceof ConflictError);
  assert.equal(f.calls.length, 1);

  const busy = { status: 409, headers: { 'Retry-After': '0' }, body: { error: { type: 'conflict_error', code: 'request_in_progress', message: 'm', request_id: 'req_x' } } };
  const g = mockFetch((_req, i) => respond(i === 0 ? busy : fixture('task_create')));
  const t = await client(g, { maxRetries: 2 }).tasks.create({ model: 'm', input: {} });
  assert.equal(g.calls.length, 2);
  assert.equal(g.calls[0].headers['idempotency-key'], g.calls[1].headers['idempotency-key']);
  assert.equal(t.object, 'task');
});

test('a pool whose limit is 0 is not retried; a full pool is, with Retry-After', async () => {
  const fx = fixture('error_429');
  const zero = { ...fx.response.body, error: { ...fx.response.body.error, details: { limit: 0, in_use: 0, category: 'video', model: 'm' } } };
  const f = mockFetch(() => respond(fx, { headers: { ...fx.response.headers, 'Retry-After': '0' }, body: zero }));
  await assert.rejects(client(f, { maxRetries: 2 }).tasks.create({ model: 'm', input: {} }), (e) => e instanceof RateLimitError && e.details.limit === 0);
  assert.equal(f.calls.length, 1);

  const g = mockFetch((_req, i) => (i === 0 ? respond(fx, { headers: { ...fx.response.headers, 'Retry-After': '0' } }) : respond(fixture('chat_completion'))));
  await client(g, { maxRetries: 2 }).chat.completions.create({ model: 'dev-chat', messages: [] });
  assert.equal(g.calls.length, 2);
});

test('queue_full is a QueueFullError naming the pool; a long Retry-After surfaces at once', async () => {
  const f = mockFetch(() => respond(fixture('error_429_queue_full')));
  await assert.rejects(client(f, { maxRetries: 2 }).tasks.create({ model: 'seedance-1-0-pro-fast', input: {} }), (e) => {
    assert.ok(e instanceof QueueFullError && e instanceof RateLimitError);
    assert.equal(e.code, 'queue_full');
    assert.equal(e.retryAfter, 90);
    assert.deepEqual(e.details, { limit: 2, in_use: 2, category: 'video', model: 'seedance-1-0-pro-fast', queued: 100, queue_limit: 100 });
    return true;
  });
  assert.equal(f.calls.length, 1, '90 s is above maxRetryDelay');
});

test('X-Concurrency-* headers are on the response meta', async () => {
  const r = await client(mockFetch(() => respond(fixture('chat_completion')))).chat.completions.create({ model: 'dev-chat', messages: [] });
  assert.deepEqual(r._meta.concurrency, { limit: 50, remaining: 49 });
  const a = await client(mockFetch(() => respond(fixture('account')))).account.retrieve();
  assert.equal(a._meta.concurrency, undefined, 'absent when not sent');
});

test('400 is never retried', async () => {
  const f = mockFetch(() => respond(fixture('error_400')));
  await assert.rejects(client(f).tasks.create({ model: 'm', input: {} }), BadRequestError);
  assert.equal(f.calls.length, 1);
});

test('connection errors are retried, then thrown as APIConnectionError', async () => {
  const f = mockFetch(() => {
    throw new TypeError('fetch failed');
  });
  await assert.rejects(client(f, { maxRetries: 1 }).account.retrieve(), APIConnectionError);
  assert.equal(f.calls.length, 2);
});

test('a slow response becomes APITimeoutError', async () => {
  const f = mockFetch(
    (req) =>
      new Promise((_res, rej) => {
        req.init.signal.addEventListener('abort', () => rej(req.init.signal.reason));
      }),
  );
  await assert.rejects(client(f, { timeout: 50, maxRetries: 0 }).account.retrieve(), APITimeoutError);
});

test('an AbortSignal cancels the call', async () => {
  const ac = new AbortController();
  const f = mockFetch(
    (req) =>
      new Promise((_res, rej) => {
        req.init.signal.addEventListener('abort', () => rej(req.init.signal.reason));
      }),
  );
  const p = client(f).account.retrieve({ signal: ac.signal });
  ac.abort(new Error('stop'));
  await assert.rejects(p, /stop/);
});

/** Runs fn with retry waits (at most 60 s) that pass at once; returns the waits. */
async function withoutWaiting(fn) {
  const real = globalThis.setTimeout;
  const waits = [];
  globalThis.setTimeout = (f, ms, ...rest) => {
    if (ms > 60_000) return real(f, ms, ...rest);
    waits.push(ms);
    return real(f, 0, ...rest);
  };
  try {
    await fn();
  } finally {
    globalThis.setTimeout = real;
  }
  return waits;
}

const BUSY = { status: 409, headers: {}, body: { error: { type: 'conflict_error', code: 'request_in_progress', message: 'm', request_id: 'req_x' } } };

test('a request still running is waited for under its key, outside the retry count', async () => {
  await withoutWaiting(async () => {
    // One retry, spent on the lost connection; the conflicts do not count.
    const f = mockFetch((_req, i) => {
      if (i === 0) throw new TypeError('fetch failed');
      return respond(i < 20 ? BUSY : fixture('task_create'));
    });
    assert.equal((await client(f, { maxRetries: 1 }).tasks.create({ model: 'm', input: {} })).object, 'task');
    assert.equal(f.calls.length, 21);
    assert.equal(new Set(f.calls.map((c) => c.headers['idempotency-key'])).size, 1);
  });
});

test('the wait for a running request ends after 10 minutes with the key in the error', async () => {
  const f = mockFetch(() => respond(BUSY));
  const named = (e) => {
    const key = f.calls[0].headers['idempotency-key'];
    return e instanceof ConflictError && e.idempotencyKey === key && e.message.includes(key);
  };
  const waits = await withoutWaiting(() => assert.rejects(client(f, { maxRetries: 1 }).tasks.create({ model: 'm', input: {} }), named));
  const total = waits.reduce((a, b) => a + b, 0);
  assert.ok(total > 590_000 && total <= 600_000, `waited ${total} ms`);

  f.calls.length = 0;
  await assert.rejects(client(f, { maxRetries: 0 }).tasks.create({ model: 'm', input: {} }), named);
  assert.equal(f.calls.length, 1, 'no retries: thrown at once');
});

test('a POST that got no answer names its key; a GET has none', async () => {
  const f = mockFetch(() => {
    throw new TypeError('fetch failed');
  });
  const c = client(f, { maxRetries: 0 });
  await assert.rejects(c.tasks.create({ model: 'm', input: {} }), (e) => {
    const key = f.calls[0].headers['idempotency-key'];
    return e instanceof APIConnectionError && e.idempotencyKey === key && e.message.includes(key);
  });
  await assert.rejects(c.account.retrieve(), (e) => e instanceof APIConnectionError && e.idempotencyKey === undefined);
});

test('a stream that fails, and an answer that cannot be read, carry their key', async () => {
  const chunk = 'data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"}}]}\n\n';
  const failed = 'data: {"error":{"type":"api_error","code":"generation_failed","message":"m"}}\n\n';
  const cut = () => {
    let sent = false;
    return new ReadableStream({
      pull(c) {
        if (sent) return c.error(new TypeError('terminated'));
        sent = true;
        c.enqueue(new TextEncoder().encode(chunk));
      },
    });
  };
  const chat = async (c) => (await c.chat.completions.stream({ model: 'm', messages: [] })).finalCompletion();
  const speech = async (c) => (await c.audio.speech.create({ model: 'm', input: 'x', voice: 'v' })).bytes();
  // Named in the message where the result is not known; an error event says how the request ended.
  for (const [body, call, named] of [
    [() => chunk + failed, chat, false],
    [() => chunk + 'data: oops\n\n', chat, true],
    [() => chunk, chat, true],
    [cut, chat, true],
    [cut, speech, true],
    [() => '<html>', (c) => c.tasks.create({ model: 'm', input: {} }), true],
  ]) {
    const f = mockFetch(() => new Response(body(), { status: 200 }));
    await assert.rejects(call(client(f)), (e) => {
      const key = f.calls[0].headers['idempotency-key'];
      return key !== undefined && e.idempotencyKey === key && e.message.includes(key) === named;
    });
  }
});
