// Lost connections, failed polls and cut downloads (sdks/README.md, "One behaviour in every language").
import assert from 'node:assert/strict';
import { chmod, mkdir, mkdtemp, readFile, readdir, stat, symlink, writeFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { after, test } from 'node:test';
import {
  APIConnectionError,
  APITimeoutError,
  AuthenticationError,
  InternalServerError,
  NotFoundError,
  RateLimitError,
  TaskFailedError,
  Vber,
  WaitTimeoutError,
} from '../../dist/esm/index.js';
import { saveTo } from '../../dist/esm/node.js';
import { polling } from '../../dist/esm/resources/tasks.js';
import { KEY, fixture, mockFetch, respond } from '../helpers.mjs';

const running = fixture('task_queued').response.body;
const done = fixture('task_succeeded').response.body;
const ID = running.id;
const ok = (body) => respond({ status: 200, headers: {}, body });
const fail = (status, code = 'internal_error', headers = {}, details) =>
  respond({ status, headers, body: { error: { type: 'api_error', code, message: 'Nope.', request_id: 'req_x', details } } });
const client = (fetch, opts = {}) => new Vber({ apiKey: KEY, baseURL: 'http://api.test', fetch, maxRetries: 0, ...opts });
const fast = { pollInterval: 100, maxPollInterval: 100 };

const servers = [];
after(() => servers.forEach((s) => (s.closeAllConnections?.(), s.close())));

/** A local server; `cut` promises more bytes than it sends, then drops (or, with `stall`, holds) the connection. */
async function serve(handler) {
  const calls = [];
  const server = createServer((req, res) => {
    req.resume();
    calls.push(req);
    const cut = (status, type, bytes, stall) => {
      res.writeHead(status, { 'content-type': type, 'content-length': '5000' });
      res.write(bytes);
      if (!stall) setTimeout(() => res.destroy(), 30);
    };
    handler({ req, res, cut, n: calls.length });
  });
  servers.push(server);
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const url = `http://127.0.0.1:${server.address().port}`;
  return { url, calls, client: (opts = {}) => new Vber({ apiKey: KEY, baseURL: url, ...opts }) };
}
const json = (res, body, status = 200) => res.writeHead(status, { 'content-type': 'application/json' }).end(JSON.stringify(body));

test('run(): polls that fail for a passing reason do not end the wait', async () => {
  const bad = [
    () => fail(500),
    () => fail(408),
    () => fail(429, 'rate_limit_exceeded'),
    () => {
      throw new TypeError('fetch failed');
    },
    () => fail(502, 'generation_failed'),
  ];
  const f = mockFetch((req, i) => (req.method === 'POST' ? ok(running) : i <= bad.length ? bad[i - 1]() : ok(done)));
  const seen = [];
  const t = await client(f).tasks.run({ model: 'v', input: {} }, { ...fast, onUpdate: (u) => seen.push(u.status) });
  assert.equal(t.status, 'succeeded');
  assert.equal(f.calls.filter((c) => c.method === 'POST').length, 1);
  assert.deepEqual(seen, ['queued', 'succeeded']);
});

test('wait() by ID survives a failed first poll', async () => {
  const f = mockFetch((_req, i) => (i === 0 ? fail(500) : ok(done)));
  assert.equal((await client(f).tasks.wait(ID, fast)).status, 'succeeded');
});

test('a failed poll waits at least Retry-After, at most the cap', async () => {
  const f = mockFetch((_req, i) => (i === 0 ? fail(503, 'service_unavailable', { 'Retry-After': '1' }) : ok(done)));
  let started = Date.now();
  await client(f, { maxRetryDelay: 0 }).tasks.wait(ID, fast);
  assert.ok(Date.now() - started >= 950);
  const saved = polling.maxDelay;
  polling.maxDelay = 50;
  try {
    const g = mockFetch((_req, i) => (i === 0 ? fail(503, 'service_unavailable', { 'Retry-After': '900' }) : ok(done)));
    started = Date.now();
    await client(g).tasks.wait(ID, fast);
    assert.ok(Date.now() - started < 900);
  } finally {
    polling.maxDelay = saved;
  }
});

test('a wait ends with the last poll error when nothing was answered for too long', async () => {
  const saved = polling.giveUpAfter;
  polling.giveUpAfter = 250;
  try {
    const f = mockFetch((req) => (req.method === 'POST' ? ok(running) : fail(500)));
    await assert.rejects(client(f).tasks.run({ model: 'v', input: {} }, fast), (e) => {
      assert.ok(e instanceof InternalServerError);
      assert.equal(e.taskId, ID);
      assert.equal(e.requestId, 'req_x');
      assert.ok(e.message.includes(ID) && String(e.stack).includes(ID));
      return true;
    });
    // An answer starts the count again.
    const g = mockFetch((_req, i) => (i === 8 ? ok(done) : i % 2 ? ok(running) : fail(500)));
    assert.equal((await client(g).tasks.wait(ID, fast)).status, 'succeeded');
  } finally {
    polling.giveUpAfter = saved;
  }
});

test('maxWait still ends a wait whose polls fail, with WaitTimeoutError and the last state', async () => {
  const f = mockFetch((req) => (req.method === 'POST' ? ok(running) : fail(500)));
  await assert.rejects(client(f).tasks.run({ model: 'v', input: {} }, { ...fast, maxWait: 250 }), (e) => {
    assert.ok(e instanceof WaitTimeoutError);
    assert.equal(e.taskId, ID);
    assert.equal(e.task.id, ID);
    return true;
  });
  // Without any state seen the task has only its ID, and the cause says why.
  const g = mockFetch(() => fail(500));
  await assert.rejects(client(g).tasks.wait(ID, { ...fast, maxWait: 150 }), (e) => e instanceof WaitTimeoutError && e.taskId === ID && e.task.id === ID && /no state/.test(e.message) && e.cause instanceof InternalServerError);
});

test('a final answer to a poll ends the wait at once, with the task ID', async () => {
  for (const [res, cls] of [
    [() => fail(401, 'invalid_api_key'), AuthenticationError],
    [() => fail(404, 'resource_not_found'), NotFoundError],
    [() => fail(429, 'concurrency_limit_exceeded', {}, { limit: 0, in_use: 0 }), RateLimitError],
  ]) {
    const f = mockFetch((req) => (req.method === 'POST' ? ok(running) : res()));
    await assert.rejects(client(f).tasks.run({ model: 'v', input: {} }, fast), (e) => e instanceof cls && e.taskId === ID && e.message.includes(ID));
    assert.equal(f.calls.length, 2);
  }
  const g = mockFetch(() => ok({ ...done, status: 'failed', error: null }));
  await assert.rejects(client(g).tasks.run({ model: 'v', input: {} }), (e) => e instanceof TaskFailedError && e.taskId === done.id);
  await assert.rejects(client(mockFetch(() => fail(500))).tasks.retrieve(ID), (e) => e.taskId === undefined);
});

test('an abort ends a wait whose polls fail, with the reason itself', async () => {
  const ac = new AbortController();
  const f = mockFetch(() => fail(500));
  setTimeout(() => ac.abort(new Error('stop')), 150);
  await assert.rejects(client(f).tasks.wait(ID, { ...fast, signal: ac.signal }), (e) => e.message === 'stop');
});

test('a response body cut or stalled is retried with the same Idempotency-Key', async () => {
  for (const [status, stall] of [[200, false], [200, true], [400, false]]) {
    const s = await serve(({ res, cut, n }) => (n === 1 ? cut(status, 'application/json', '{"object":"ta', stall) : json(res, running)));
    const t = await s.client({ timeout: 300 }).tasks.create({ model: 'v', input: {} });
    assert.equal(t.id, ID);
    assert.equal(s.calls.length, 2);
    assert.equal(s.calls[0].headers['idempotency-key'], s.calls[1].headers['idempotency-key']);
  }
});

test('a body that stays cut or stalled is a connection or timeout error', async () => {
  const cut = await serve(({ cut }) => cut(200, 'application/json', '{'));
  await assert.rejects(cut.client({ maxRetries: 1 }).account.retrieve(), (e) => e instanceof APIConnectionError && !(e instanceof APITimeoutError));
  assert.equal(cut.calls.length, 2);
  const stalled = await serve(({ cut }) => cut(200, 'application/json', '{', true));
  await assert.rejects(stalled.client({ maxRetries: 0, timeout: 100 }).account.retrieve(), APITimeoutError);
});

test('a cut stream throws APIConnectionError and is not retried; an abort keeps its reason', async () => {
  const chunk = `data: ${JSON.stringify({ id: 'c', object: 'chat.completion.chunk', created: 1, model: 'm', choices: [] })}\n\n`;
  const s = await serve(({ cut }) => cut(200, 'text/event-stream', chunk));
  let chunks = 0;
  await assert.rejects(async () => {
    for await (const _ of await s.client().chat.completions.stream({ model: 'm', messages: [] })) chunks++;
  }, APIConnectionError);
  assert.equal(chunks, 1);
  assert.equal(s.calls.length, 1);

  const open = await serve(({ cut }) => cut(200, 'text/event-stream', chunk, true));
  const stream = await open.client().chat.completions.stream({ model: 'm', messages: [] });
  await assert.rejects(async () => {
    for await (const _ of stream) stream.controller.abort();
  }, { name: 'AbortError' });
});

test('a cut download throws APIConnectionError, is not retried and leaves the files as they were', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'vber-'));
  const s = await serve(({ cut }) => cut(200, 'video/mp4', 'partial'));
  const c = s.client();
  const task = { id: 't', status: 'succeeded', output: { video_url: `${s.url}/o.mp4` } };
  await assert.rejects((await c.tasks.download(task)).bytes(), APIConnectionError);
  await assert.rejects((await c.tasks.download(task)).blob(), APIConnectionError);
  assert.equal(s.calls.length, 2);
  await assert.rejects(saveTo(await c.tasks.download(task), join(dir, 'new.mp4')), APIConnectionError);
  await writeFile(join(dir, 'old.mp4'), 'good');
  await assert.rejects(saveTo(await c.tasks.download(task), join(dir, 'old.mp4')), APIConnectionError);
  await assert.rejects(saveTo(await c.audio.speech.create({ model: 'm', input: 'x', voice: 'v' }), join(dir, 'a.mp3')), APIConnectionError);
  assert.deepEqual(await readdir(dir), ['old.mp4']);
  assert.equal(await readFile(join(dir, 'old.mp4'), 'utf8'), 'good');
});

test('saveTo replaces a file in place: its mode and a link to it stay', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'vber-'));
  const f = mockFetch(() => new Response('new bytes', { status: 200 }));
  const get = () => client(f).tasks.download({ id: 't', status: 'succeeded', output: { url: 'https://cdn.test/o' } });
  assert.equal(await saveTo(await get(), join(dir, 'fresh')), 9);
  await writeFile(join(dir, 'real'), 'an older, longer content');
  await chmod(join(dir, 'real'), 0o600);
  await symlink(join(dir, 'real'), join(dir, 'link'));
  assert.equal(await saveTo(await get(), join(dir, 'link')), 9);
  assert.equal(await readFile(join(dir, 'real'), 'utf8'), 'new bytes');
  assert.equal((await stat(join(dir, 'real'))).mode & 0o777, 0o600);
  assert.deepEqual((await readdir(dir)).sort(), ['fresh', 'link', 'real']);
  if (process.platform !== 'win32') assert.equal(await saveTo(await get(), '/dev/null'), 9);
});

test('saveTo writes a writable file in place when its directory lets no file be created', { skip: process.platform === 'win32' || process.getuid?.() === 0 }, async () => {
  const dir = await mkdtemp(join(tmpdir(), 'vber-'));
  const locked = join(dir, 'locked');
  await mkdir(locked);
  await writeFile(join(locked, 'v.mp4'), 'an older, longer content');
  await chmod(locked, 0o555);
  const f = mockFetch(() => new Response('new bytes', { status: 200 }));
  const get = () => client(f).tasks.download({ id: 't', status: 'succeeded', output: { url: 'https://cdn.test/o' } });
  try {
    assert.equal(await saveTo(await get(), join(locked, 'v.mp4')), 9);
    assert.equal(await readFile(join(locked, 'v.mp4'), 'utf8'), 'new bytes');
    await assert.rejects(saveTo(await get(), join(locked, 'fresh.mp4')), { code: 'EACCES' });
  } finally {
    await chmod(locked, 0o755);
  }
  assert.deepEqual(await readdir(locked), ['v.mp4']);
});

test('a connection error names only the host, never the URL or its signature', async () => {
  const signed = 'https://cdn.test/o.mp4?X-Amz-Signature=s3cr3t&X-Amz-Credential=AKIDEXAMPLE';
  const raw = new TypeError(`fetch failed for "${signed}"`);
  const c = client(mockFetch(() => Promise.reject(raw)));
  for (const call of [() => c.tasks.download({ id: 't', status: 'succeeded', output: { url: signed } }), () => c.account.retrieve()]) {
    await assert.rejects(call(), (e) => {
      assert.ok(e instanceof APIConnectionError, String(e));
      for (const secret of ['s3cr3t', 'AKIDEXAMPLE', '?', '://']) assert.ok(!e.message.includes(secret), e.message);
      return true;
    });
  }
  const s = await serve(({ cut }) => cut(200, 'video/mp4', 'partial'));
  const file = await s.client().tasks.download({ id: 't', status: 'succeeded', output: { url: `${s.url}/o.mp4?sig=s3cr3t` } });
  await assert.rejects(file.bytes(), (e) => e instanceof APIConnectionError && !e.message.includes('s3cr3t'));
});

test('the caller’s signal aborts a download it is reading', async () => {
  const s = await serve(({ cut }) => cut(200, 'video/mp4', 'partial', true));
  const ac = new AbortController();
  const file = await s.client().tasks.download({ id: 't', status: 'succeeded', output: { url: `${s.url}/o` } }, { signal: ac.signal });
  setTimeout(() => ac.abort(new Error('stop')), 50);
  await assert.rejects(file.bytes(), /stop/);
});

test('Prefer: wait outlasts a shorter attempt timeout', async () => {
  const s = await serve(({ res }) => setTimeout(() => json(res, running), 300));
  const c = s.client({ timeout: 100, maxRetries: 0 });
  assert.equal((await c.tasks.create({ model: 'v', input: {} }, { wait: 1 })).id, ID);
  await assert.rejects(c.tasks.create({ model: 'v', input: {} }), APITimeoutError);
});

test('aborting an upload throws the abort reason, not a connection error', async () => {
  const reason = new Error('stop');
  const abort = new AbortController();
  const fetch = async (url, init) => {
    if (init.method === 'PUT') {
      abort.abort(reason);
      throw new TypeError('fetch failed');
    }
    const upload = { url: 'https://storage.test/put', method: 'PUT', headers: {}, expires_at: 1 };
    return Response.json({ id: 'file_1', object: 'file', status: 'pending', upload });
  };
  const c = new Vber({ apiKey: 'sk-vb-test', baseURL: 'http://api.test', fetch, maxRetries: 0 });
  await assert.rejects(c.files.upload(new Blob(['x'], { type: 'image/png' }), { filename: 'x.png', signal: abort.signal }), (err) => err === reason);
});
