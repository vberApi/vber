import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  APIError,
  BadRequestError,
  BillingError,
  ChatCompletionStream,
  MaxCostEstimateExceededError,
  NotFoundError,
  PermissionDeniedError,
  TaskFailedError,
  TaskNotCancellableError,
  Vber,
  WaitTimeoutError,
  isCancellable,
  isTerminal,
  outputUrls,
} from '../../dist/esm/index.js';
import { KEY, fixture, mockFetch, respond } from '../helpers.mjs';

const client = (fetch) => new Vber({ apiKey: KEY, baseURL: 'http://api.test', fetch, maxRetries: 0 });
const msgs = [{ role: 'user', content: 'Write a one-line tagline about red foxes.' }];

test('chat.completions.create posts the body and returns the completion with its cost', async () => {
  const f = mockFetch(() => respond(fixture('chat_completion')));
  const r = await client(f).chat.completions.create({ model: 'dev-chat', messages: msgs, temperature: 0.2 });
  assert.equal(f.calls[0].method, 'POST');
  assert.equal(f.calls[0].url.pathname, '/v1/chat/completions');
  assert.deepEqual(f.calls[0].json, { model: 'dev-chat', messages: msgs, temperature: 0.2 });
  assert.equal(r.usage.cost, r._meta.cost);
  assert.equal(r.choices[0].finish_reason, 'stop');
});

test('chat streaming yields chunks and assembles the final completion', async () => {
  const f = mockFetch(() => respond(fixture('chat_stream')));
  const c = client(f);
  const stream = await c.chat.completions.create({ model: 'dev-chat', messages: msgs, stream: true });
  assert.ok(stream instanceof ChatCompletionStream);
  assert.equal(f.calls[0].json.stream, true);
  assert.equal(f.calls[0].headers.accept, 'text/event-stream');
  let text = '';
  for await (const chunk of stream) text += chunk.choices[0]?.delta.content ?? '';
  assert.ok(text.length > 0);
  assert.equal(stream.usage.cost, '0.0001');

  const again = await c.chat.completions.stream({ model: 'dev-chat', messages: msgs });
  const final = await again.finalCompletion();
  assert.equal(final.object, 'chat.completion');
  assert.equal(final.choices[0].message.content, text);
  assert.equal(final.choices[0].finish_reason, 'stop');
  assert.equal(final.usage.total_tokens, stream.usage.total_tokens);
});

test('an error event inside a stream is thrown as a typed error', async () => {
  const sse =
    'data: {"id":"req_1","object":"chat.completion.chunk","created":1,"model":"dev-chat","choices":[{"index":0,"delta":{"content":"Hi"},"finish_reason":null}]}\n\n' +
    'data: {"error":{"type":"api_error","code":"generation_failed","message":"Generation failed.","request_id":"req_1"}}\n\ndata: [DONE]\n\n';
  const f = mockFetch(() => new Response(sse, { status: 200, headers: { 'content-type': 'text/event-stream' } }));
  const stream = await client(f).chat.completions.stream({ model: 'dev-chat', messages: msgs });
  const seen = [];
  await assert.rejects(
    (async () => {
      for await (const c of stream) seen.push(c);
    })(),
    (e) => e instanceof APIError && e.code === 'generation_failed' && e.status === undefined,
  );
  assert.equal(seen.length, 1);
});

test('messages and responses (compatibility surfaces)', async () => {
  const f = mockFetch((req) =>
    respond(fixture(req.url.pathname === '/v1/messages' ? (req.json.stream ? 'messages_stream' : 'messages_create') : 'responses_create')),
  );
  const c = client(f);
  const m = await c.messages.create({ model: 'dev-chat', max_tokens: 64, messages: msgs });
  assert.equal(m.type, 'message');
  assert.equal(m.usage.cost, m._meta.cost);
  const types = [];
  for await (const ev of await c.messages.create({ model: 'dev-chat', max_tokens: 64, messages: msgs, stream: true })) types.push(ev.type);
  assert.equal(types[0], 'message_start');
  assert.equal(types.at(-1), 'message_stop');
  assert.ok(types.includes('message_delta'));
  const r = await c.responses.create({ model: 'dev-chat', input: 'hi' });
  assert.equal(r.object, 'response');
  assert.equal(r.status, 'completed');
});

test('quote helpers send dry_run and return a Quote', async () => {
  const f = mockFetch(() => respond(fixture('chat_quote')));
  const c = client(f);
  const q = await c.chat.completions.quote({ model: 'dev-chat', messages: msgs });
  assert.equal(q.object, 'quote');
  assert.match(q.cost_estimate, /^\d+\.\d{4}$/);
  await c.tasks.quote({ model: 'v', input: { prompt: 'x' } });
  await c.images.quote({ model: 'i', prompt: 'x' });
  await c.embeddings.quote({ model: 'e', input: 'x' });
  await c.audio.speech.quote({ model: 's', input: 'x', voice: 'v' });
  await c.videos.quote({ model: 'v', prompt: 'x' });
  await c.messages.quote({ model: 'dev-chat', max_tokens: 8, messages: msgs });
  await c.responses.quote({ model: 'dev-chat', input: 'x' });
  assert.ok(f.calls.every((r) => r.json.dry_run === true));
  assert.deepEqual(
    f.calls.map((r) => r.url.pathname),
    ['/v1/chat/completions', '/v1/tasks', '/v1/images/generations', '/v1/embeddings', '/v1/audio/speech', '/v1/videos', '/v1/messages', '/v1/responses'],
  );
});

test('a quote states the charge basis and the max_cost_estimate it was given', async () => {
  const f = mockFetch(() => respond(fixture('task_quote')));
  const q = await client(f).tasks.quote({ model: 'v', input: { prompt: 'x' }, max_cost_estimate: '5.0000' });
  assert.equal(f.calls[0].json.max_cost_estimate, '5.0000');
  assert.equal(q.charge_basis, 'actual_usage');
  assert.equal(q.max_cost_estimate, '5.0000');
  const none = await client(mockFetch(() => respond(fixture('chat_quote')))).chat.completions.quote({ model: 'dev-chat', messages: msgs });
  assert.equal(none.max_cost_estimate, null);
});

test('max_cost_estimate reaches the API on every billable call, JSON and multipart', async () => {
  const f = mockFetch((req) => {
    const p = req.url.pathname;
    if (p === '/v1/audio/speech') return respond(fixture('speech'));
    if (p === '/v1/audio/transcriptions') return respond(fixture('transcription'));
    if (p === '/v1/chat/completions') return respond(fixture(req.json?.stream ? 'chat_stream' : 'chat_completion'));
    if (p === '/v1/messages') return respond(fixture(req.json?.stream ? 'messages_stream' : 'messages_create'));
    if (p === '/v1/responses') return respond(fixture('responses_create'));
    if (p === '/v1/embeddings') return respond(fixture('embeddings'));
    if (p === '/v1/tasks') return respond(fixture('task_create'));
    if (p === '/v1/videos') return respond(fixture('video_create'));
    return respond(fixture('image_generation'));
  });
  const c = client(f);
  const max_cost_estimate = '0.5000';
  await c.chat.completions.create({ model: 'dev-chat', messages: msgs, max_cost_estimate });
  await (await c.chat.completions.stream({ model: 'dev-chat', messages: msgs, max_cost_estimate })).finalCompletion();
  await c.embeddings.create({ model: 'e', input: 'x', max_cost_estimate });
  await c.images.generate({ model: 'i', prompt: 'x', max_cost_estimate });
  await c.images.edit({ model: 'i', prompt: 'x', image: 'https://example.com/a.png', max_cost_estimate });
  await c.images.edit({ model: 'i', prompt: 'x', image: new Uint8Array([1]), max_cost_estimate });
  await (await c.audio.speech.create({ model: 's', input: 'x', voice: 'v', max_cost_estimate })).bytes();
  await c.audio.transcriptions.create({ file: new Uint8Array([1]), model: 't', max_cost_estimate });
  await c.tasks.create({ model: 'v', input: { prompt: 'x' }, max_cost_estimate });
  await c.videos.create({ model: 'v', prompt: 'x', max_cost_estimate });
  await c.videos.create({ model: 'v', prompt: 'x', input_reference: new Uint8Array([1]), max_cost_estimate });
  await c.messages.create({ model: 'dev-chat', max_tokens: 8, messages: msgs, max_cost_estimate });
  await c.responses.create({ model: 'dev-chat', input: 'x', max_cost_estimate });
  assert.equal(f.calls.length, 13);
  for (const r of f.calls) {
    const sent = r.form ? r.form.get('max_cost_estimate') : r.json.max_cost_estimate;
    assert.equal(sent, max_cost_estimate, `${r.url.pathname} ${r.form ? 'multipart' : 'JSON'}`);
  }
});

test('max_cost_estimate_exceeded is a MaxCostEstimateExceededError (a BillingError) and is not retried', async () => {
  const f = mockFetch(() => respond(fixture('error_402_max_cost_estimate')));
  const c = new Vber({ apiKey: KEY, baseURL: 'http://api.test', fetch: f, maxRetries: 2 });
  await assert.rejects(c.images.generate({ model: 'i', prompt: 'x', max_cost_estimate: '0.0001' }), (e) => {
    assert.ok(e instanceof MaxCostEstimateExceededError && e instanceof BillingError);
    assert.equal(e.status, 402);
    assert.equal(e.code, 'max_cost_estimate_exceeded');
    assert.equal(e.param, 'max_cost_estimate');
    return true;
  });
  assert.equal(f.calls.length, 1);
});

test('embeddings and image generation', async () => {
  const f = mockFetch((req) => respond(fixture(req.url.pathname === '/v1/embeddings' ? 'embeddings' : 'image_generation')));
  const c = client(f);
  const e = await c.embeddings.create({ model: 'dev-embedding', input: 'A red fox' });
  assert.ok(Array.isArray(e.data[0].embedding));
  assert.equal(e.usage.cost, e._meta.cost);
  const img = await c.images.generate({ model: 'seedream-4-0', prompt: 'A red fox', size: '1024x1024' });
  assert.match(img.data[0].url, /^https?:\/\//);
  assert.equal(img.cost, img._meta.cost);
});

test('image edit sends JSON for URLs and multipart for bytes', async () => {
  const f = mockFetch(() => respond(fixture('image_generation')));
  const c = client(f);
  await c.images.edit({ model: 'm', prompt: 'p', image: 'https://example.com/a.png' });
  assert.equal(f.calls[0].json.image, 'https://example.com/a.png');
  await c.images.edit({ model: 'm', prompt: 'p', image: [new Uint8Array([1, 2]), new Uint8Array([3])], mask: new Uint8Array([4]), n: 2 });
  const form = f.calls[1].form;
  assert.ok(form instanceof FormData);
  assert.equal(form.getAll('image').length, 2);
  assert.equal(form.get('mask').size, 1);
  assert.equal(form.get('n'), '2');
  assert.equal(f.calls[1].headers['content-type'], undefined, 'fetch sets the multipart boundary');
});

test('speech returns the bytes with the X-Cost charge; transcription posts multipart', async () => {
  const f = mockFetch((req) => respond(fixture(req.url.pathname === '/v1/audio/speech' ? 'speech' : 'transcription')));
  const c = client(f);
  const audio = await c.audio.speech.create({ model: 's', input: 'Hello', voice: 'v' });
  assert.equal(audio.contentType, 'audio/mpeg');
  assert.equal(audio._meta.cost, '0.0012');
  const bytes = await audio.bytes();
  assert.equal(new TextDecoder().decode(bytes.slice(0, 3)), 'ID3');
  const tr = await c.audio.transcriptions.create({ file: new Uint8Array([1, 2, 3]), filename: 'a.mp3', model: 't', language: 'en' });
  assert.equal(tr.text, 'Red foxes hunt by sound.');
  assert.equal(f.calls[1].form.get('file').size, 3);
  assert.equal(f.calls[1].form.get('language'), 'en');
});

test('a model being retired carries retires_at and replacement', async () => {
  const f = mockFetch((req, i) => respond(fixture(i === 0 ? 'model_deprecated' : 'model_retrieve')));
  const c = client(f);
  const m = await c.models.retrieve('seedance-1-0-pro-fast');
  assert.equal(m.status, 'deprecated');
  assert.equal(m.retires_at, 1799625600);
  assert.equal(m.replacement, 'seedance-2-5');
  const active = await c.models.retrieve('seedance-1-0-pro-fast');
  assert.equal(active.retires_at, undefined);
  assert.equal(active.replacement, undefined);
});

test('models.retrieve and account.retrieve', async () => {
  const f = mockFetch((req) => respond(fixture(req.url.pathname === '/v1/account' ? 'account' : 'model_retrieve')));
  const c = client(f);
  const m = await c.models.retrieve('seedance-1-0-pro-fast');
  assert.equal(m.id, 'seedance-1-0-pro-fast');
  assert.equal(m.input_schema.type, 'object');
  const a = await c.account.retrieve();
  assert.match(a.balance, /^-?\d+\.\d{4}$/);
  assert.deepEqual(a.concurrency.categories.map((p) => p.category), ['text', 'image', 'video', 'audio', 'embedding']);
  const video = a.concurrency.categories.find((p) => p.category === 'video');
  assert.ok(Number.isInteger(video.limit) && Number.isInteger(video.in_use) && Number.isInteger(video.queued));
  assert.equal(a.concurrency.window_days, 28);
  assert.ok(Array.isArray(a.concurrency.models));
});

test('tasks.create with wait sends Prefer and stretches the timeout', async () => {
  const f = mockFetch(() => respond(fixture('task_create_wait')));
  const t = await client(f).tasks.create({ model: 'seedance-1-0-pro-fast', input: { prompt: 'x' } }, { wait: 90 });
  assert.equal(f.calls[0].headers.prefer, 'wait=60');
  assert.equal(t.status, 'succeeded');
  assert.equal(t._meta.cost, t.cost);
  assert.ok(isTerminal(t));
});

test('tasks.list pages lazily through next_cursor', async () => {
  const first = fixture('task_list');
  const f = mockFetch((req) => {
    if (!req.url.searchParams.get('cursor')) return respond(first);
    const body = { ...first.response.body, next_cursor: null, data: [first.response.body.data[0]] };
    return respond(first, { body });
  });
  const page = await client(f).tasks.list({ limit: 2, status: 'succeeded' });
  assert.equal(page.data.length, 2);
  assert.ok(page.hasNextPage());
  const all = [];
  for await (const t of page) all.push(t.id);
  assert.equal(all.length, 3);
  assert.equal(f.calls[1].url.searchParams.get('cursor'), first.response.body.next_cursor);
  assert.equal(f.calls[1].url.searchParams.get('status'), 'succeeded');
});

test('tasks.wait polls until terminal; run() throws TaskFailedError for a failure', async () => {
  const queued = fixture('task_create').response.body;
  const done = fixture('task_succeeded').response.body;
  let polls = 0;
  const f = mockFetch(() => respond({ status: 200, headers: { 'Content-Type': 'application/json' }, body: ++polls < 3 ? queued : done }));
  const c = client(f);
  const t = await c.tasks.wait(queued.id, { pollInterval: 10 });
  assert.equal(t.status, 'succeeded');
  assert.equal(polls, 3);
  // The quote stays beside the charge once the task is terminal; no max_cost_estimate was set.
  // It is an estimate, not a cap, so the charge may differ from it.
  assert.ok(t.cost !== null && t.cost_estimate !== null);
  assert.equal(t.max_cost_estimate, null);
  assert.ok(f.calls.every((r) => r.url.pathname === `/v1/tasks/${queued.id}`));

  const failed = { ...done, status: 'failed', output: null, cost: '0.0000', error: { type: 'api_error', code: 'generation_failed', message: 'Generation failed.' } };
  const g = mockFetch(() => respond({ status: 200, headers: {}, body: failed }));
  await assert.rejects(client(g).tasks.run({ model: 'v', input: {} }), (e) => {
    assert.ok(e instanceof TaskFailedError);
    assert.equal(e.code, 'generation_failed');
    assert.equal(e.task.cost, '0.0000');
    return true;
  });
  assert.match(g.calls[0].headers.prefer, /^wait=\d+$/);
});

test('tasks.wait gives up with WaitTimeoutError carrying the last state', async () => {
  const queued = fixture('task_queued').response.body;
  const f = mockFetch(() => respond({ status: 200, headers: {}, body: queued }));
  await assert.rejects(client(f).tasks.wait(queued, { maxWait: 60, pollInterval: 20 }), (e) => {
    assert.ok(e instanceof WaitTimeoutError && e.task.id === queued.id);
    assert.match(e.message, /still queued \(position 1\)/);
    return true;
  });
});

test('a queued task: queue fields, onUpdate sees the position until it starts and ends', async () => {
  const queued = fixture('task_queued').response.body;
  assert.equal(queued.status, 'queued');
  assert.equal(queued.queue_position, 1);
  assert.ok(queued.queued_at >= queued.created_at);
  assert.equal(queued.started_at, null);
  assert.ok(isCancellable(queued) && !isTerminal(queued));
  const done = fixture('task_succeeded').response.body;
  assert.equal(done.queue_position, null);
  assert.ok(!isCancellable(done));
  const second = { ...queued, queue_position: 2 };
  const processing = { ...queued, status: 'processing', queue_position: null, started_at: queued.created_at + 5 };
  const states = [{ ...queued, queue_position: 3 }, second, queued, processing, done];
  let i = 0;
  const f = mockFetch(() => respond({ status: 200, headers: {}, body: states[Math.min(i++, states.length - 1)] }));
  const seen = [];
  const c = client(f);
  const t = await c.tasks.wait(queued.id, { pollInterval: 5, maxPollInterval: 5, onUpdate: (u) => seen.push([u.status, u.queue_position]) });
  assert.equal(t.status, 'succeeded');
  assert.deepEqual(seen, [['queued', 3], ['queued', 2], ['queued', 1], ['processing', null], ['succeeded', null]]);
  assert.ok(c.tasks.isCancellable(queued));

  // run(): a task that never left the queue fails with queue_timeout and is not charged.
  const timedOut = { ...queued, status: 'failed', queue_position: null, cost: '0.0000', completed_at: queued.created_at + 21600,
    error: { type: 'rate_limit_error', code: 'queue_timeout', message: 'The task waited in the queue longer than the maximum queue time and was not started. Nothing was charged.' } };
  let n = 0;
  const g = mockFetch(() => respond({ status: 200, headers: {}, body: n++ === 0 ? queued : timedOut }));
  const runSeen = [];
  await assert.rejects(client(g).tasks.run({ model: 'v', input: {} }, { pollInterval: 5, onUpdate: (u) => runSeen.push(u.status) }), (e) => {
    assert.ok(e instanceof TaskFailedError);
    assert.equal(e.code, 'queue_timeout');
    assert.equal(e.task.cost, '0.0000');
    return true;
  });
  assert.deepEqual(runSeen, ['queued', 'failed']);
});

test('tasks.cancel: a queued task is canceled free; a started one is TaskNotCancellableError', async () => {
  const f = mockFetch(() => respond(fixture('task_cancel')));
  const t = await client(f).tasks.cancel('task_123');
  assert.equal(f.calls[0].url.pathname, '/v1/tasks/task_123/cancel');
  assert.equal(f.calls[0].method, 'POST');
  assert.equal(t.object, 'task');
  assert.equal(t.status, 'canceled');
  assert.equal(t.cost, '0.0000');
  assert.equal(t.started_at, null);
  assert.equal(t.queue_position, null);

  const g = mockFetch(() => respond(fixture('error_409_not_cancellable')));
  await assert.rejects(client(g).tasks.cancel('task_123'), (e) => {
    assert.ok(e instanceof TaskNotCancellableError);
    assert.equal(e.status, 409);
    assert.equal(e.message, '409 task_not_cancellable: This task has already started or finished and can no longer be canceled.');
    return true;
  });
  const v = mockFetch(() => respond(fixture('error_409_not_cancellable')));
  await assert.rejects(client(v).videos.delete('task_123'), TaskNotCancellableError);
});

test('downloads never send the API key to the CDN', async () => {
  const done = fixture('task_succeeded').response.body;
  const mp4 = new Uint8Array([0, 0, 0, 24, 102, 116, 121, 112]);
  const f = mockFetch(() => new Response(mp4, { status: 200, headers: { 'content-type': 'video/mp4' } }));
  const c = new Vber({ apiKey: KEY, baseURL: 'http://api.test', fetch: f, defaultHeaders: { 'X-Secret': 's' } });
  assert.deepEqual(outputUrls(done), [done.output.video_url]);
  const file = await c.tasks.download(done);
  assert.equal(f.calls[0].url.toString(), done.output.video_url);
  assert.equal(f.calls[0].headers.authorization, undefined);
  assert.equal(f.calls[0].headers['x-secret'], undefined);
  assert.equal(new TextDecoder().decode((await file.bytes()).slice(4, 8)), 'ftyp');
  await assert.rejects(c.tasks.download({ ...done, status: 'failed' }), /only succeeded/);
});

test('a failed download from the CDN names the status and the host, never the storage body', async () => {
  const done = fixture('task_succeeded').response.body;
  const xml =
    '<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><BucketName>results-bucket</BucketName><Key>t/secret-key.mp4</Key></Error>';
  const f = mockFetch(() => new Response(xml, { status: 404, headers: { 'content-type': 'application/xml' } }));
  const err = await client(f).tasks.download(done).catch((e) => e);
  assert.ok(err instanceof NotFoundError);
  assert.equal(err.status, 404);
  const host = new URL(done.output.video_url).host;
  assert.equal(err.message, `could not download the file: HTTP 404 from ${host}`);
  assert.equal(err.body, undefined);
  assert.ok(!String(err.stack).includes('NoSuchKey'));
  assert.ok(String(err.stack).startsWith(`NotFoundError: ${err.message}`));
  const forbidden = mockFetch(() => new Response(xml, { status: 403 }));
  const denied = await client(forbidden).tasks.download(done).catch((e) => e);
  assert.equal(denied.name, 'PermissionDeniedError');
  assert.equal(denied.message, `could not download the file: HTTP 403 from ${host}`);
});

test('result downloads follow at most five redirects, never from https to http', async () => {
  const hops = (start) =>
    mockFetch((req) => {
      assert.equal(req.init.redirect, 'manual');
      const n = Number(req.url.searchParams.get('n'));
      if (n > 0) return new Response(null, { status: 302, headers: { location: `/r?n=${n - 1}&sig=secret` } });
      return new Response(new Uint8Array([7]), { status: 200 });
    });
  const task = (url) => ({ id: 't', status: 'succeeded', output: { video_url: url } });
  const five = hops();
  assert.equal((await (await client(five).tasks.download(task('https://CDN.Example/r?n=5'))).bytes()).length, 1);
  assert.equal(five.calls.length, 6);
  assert.equal(five.calls[5].url.toString(), 'https://cdn.example/r?n=0&sig=secret');
  const six = await client(hops()).tasks.download(task('https://cdn.example/r?n=6')).catch((e) => e);
  assert.equal(six.message, 'too many redirects downloading the file from cdn.example');

  const down = mockFetch(() => new Response(null, { status: 302, headers: { location: 'http://cdn.example:8080/o.mp4?sig=secret' } }));
  const err = await client(down).tasks.download(task('https://cdn.example/o.mp4')).catch((e) => e);
  assert.equal(err.message, 'refusing a redirect from https to http downloading the file from cdn.example');
  assert.equal(down.calls.length, 1, 'a refused redirect is neither followed nor retried');
  const up = mockFetch((req) =>
    req.url.protocol === 'http:' ? new Response(null, { status: 302, headers: { location: 'https://cdn.example/o.mp4' } }) : new Response(new Uint8Array([1]), { status: 200 }),
  );
  assert.equal((await (await client(up).tasks.download(task('http://cdn.example/o.mp4'))).bytes()).length, 1);

  // In a web page the browser hides the Location (an opaque redirect) and follows them itself.
  const page = mockFetch((req) => {
    if (req.init.redirect === 'follow') return new Response(new Uint8Array([1, 2]), { status: 200 });
    const res = new Response(null, { status: 200 });
    Object.defineProperty(res, 'ok', { value: false });
    Object.defineProperty(res, 'status', { value: 0 });
    Object.defineProperty(res, 'type', { value: 'opaqueredirect' });
    return res;
  });
  assert.equal((await (await client(page).tasks.download(task('https://cdn.example/o.mp4'))).bytes()).length, 2);
  assert.deepEqual(page.calls.map((c) => c.init.redirect), ['manual', 'follow']);
});

test('outputUrls lists each file once, the main artefact first', () => {
  const urls = outputUrls({ output: { thumbnail_url: 'https://c/t.jpg', last_frame_url: 'https://c/t.jpg', video_url: 'https://c/v.mp4', image_url: 'https://c/1.png', image_urls: ['https://c/1.png', 'https://c/2.png'], seed: 7 } });
  assert.deepEqual(urls, ['https://c/v.mp4', 'https://c/1.png', 'https://c/2.png', 'https://c/t.jpg']);
});

test('videos.downloadContent follows the redirect itself, without the key', async () => {
  const redirect = fixture('video_content');
  const f = mockFetch((req) =>
    req.url.pathname.endsWith('/content') ? respond(redirect) : new Response(new Uint8Array([1, 2, 3]), { status: 200, headers: { 'content-type': 'video/mp4' } }),
  );
  const v = await client(f).videos.downloadContent('task_1', { variant: 'thumbnail' });
  assert.equal(f.calls[0].init.redirect, 'manual');
  assert.equal(f.calls[0].url.searchParams.get('variant'), 'thumbnail');
  assert.equal(f.calls[0].headers.authorization, `Bearer ${KEY}`);
  assert.equal(f.calls[1].url.toString(), redirect.response.headers.Location);
  assert.equal(f.calls[1].headers.authorization, undefined);
  assert.equal((await v.bytes()).length, 3);
});

test('videos create/list/delete', async () => {
  const f = mockFetch((req) => {
    if (req.method === 'DELETE') return respond({ status: 200, headers: {}, body: { id: 'task_1', object: 'video.deleted', deleted: true } });
    return respond(fixture(req.method === 'GET' ? 'video_list' : 'video_create'));
  });
  const c = client(f);
  const v = await c.videos.create({ model: 'seedance-1-0-pro-fast', prompt: 'A fox', seconds: '4' }, { wait: 10 });
  assert.equal(v.object, 'video');
  assert.equal(f.calls[0].headers.prefer, 'wait=10');
  const page = await c.videos.list({ limit: 1 });
  assert.equal(page.data[0].object, 'video');
  assert.equal(page.nextCursor, page.data.at(-1) && fixture('video_list').response.body.has_more ? fixture('video_list').response.body.last_id : null);
  const d = await c.videos.delete('task_1');
  assert.equal(d.deleted, true);
  await c.videos.create({ model: 'm', prompt: 'p', input_reference: new Uint8Array([9]) });
  assert.ok(f.calls.at(-1).form.get('input_reference'));
});

test('files.upload registers, PUTs without the key, and waits until ready', async () => {
  const created = fixture('file_create').response.body;
  let gets = 0;
  const f = mockFetch((req) => {
    if (req.url.toString() === created.upload.url) return new Response(null, { status: 200 });
    if (req.method === 'POST') return respond(fixture('file_create'));
    gets++;
    return respond({ status: 200, headers: {}, body: { ...created, upload: undefined, status: gets < 2 ? 'pending' : 'ready', url: gets < 2 ? null : 'http://api.test/v1/files/' + created.id } });
  });
  const bytes = new TextEncoder().encode('hello png');
  const file = await client(f).files.upload(bytes, { filename: 'fox.png', contentType: 'image/png' });
  assert.equal(file.status, 'ready');
  assert.equal(f.calls[0].json.size, bytes.length);
  assert.match(f.calls[0].json.sha256, /^[0-9a-f]{64}$/);
  const put = f.calls[1];
  assert.equal(put.method, 'PUT');
  assert.equal(put.headers.authorization, undefined);
  assert.equal(put.headers['content-type'], created.upload.headers['Content-Type']);
});

test('files.upload surfaces a rejected file', async () => {
  const created = fixture('file_create').response.body;
  const f = mockFetch((req) => {
    if (req.url.toString() === created.upload.url) return new Response(null, { status: 200 });
    if (req.method === 'POST') return respond(fixture('file_create'));
    return respond({ status: 200, headers: {}, body: { ...created, status: 'rejected' } });
  });
  await assert.rejects(client(f).files.upload(new Uint8Array([1]), { filename: 'x.png', contentType: 'image/png' }), /rejected/);
});

test('a failed upload to storage names only the status and host', async () => {
  const created = fixture('file_create').response.body;
  const xml = '<?xml version="1.0"?><Error><Code>AccessDenied</Code><BucketName>private-bucket</BucketName></Error>';
  const f = mockFetch((req) => {
    if (req.url.toString() === created.upload.url) return new Response(xml, { status: 403, headers: { 'content-type': 'application/xml' } });
    return respond(fixture('file_create'));
  });
  const err = await client(f).files.upload(new Uint8Array([1]), { filename: 'x.png', contentType: 'image/png' }).catch((e) => e);
  assert.ok(err instanceof PermissionDeniedError);
  assert.equal(err.message, `could not upload the file: HTTP 403 to ${new URL(created.upload.url).host}`);
  assert.ok(!String(err.stack).includes('private-bucket'));
  assert.equal(err.body, undefined);
});

test('files.list sends the filters, types library files and pages through next_cursor', async () => {
  const first = fixture('file_list');
  const f = mockFetch((req) => {
    if (!req.url.searchParams.get('cursor')) return respond(first);
    return respond(first, { body: { ...first.response.body, next_cursor: null, data: [first.response.body.data[0]] } });
  });
  const page = await client(f).files.list({ limit: 2, folder: '', recursive: true, type: 'image', tag: 'reference', q: 'fox' });
  const q = f.calls[0].url.searchParams;
  assert.equal(f.calls[0].method, 'GET');
  assert.equal(f.calls[0].url.pathname, '/v1/files');
  assert.deepEqual([q.get('limit'), q.get('folder'), q.get('recursive'), q.get('type'), q.get('tag'), q.get('q')], ['2', '', 'true', 'image', 'reference', 'fox']);
  const fox = page.data[0];
  assert.equal(fox.purpose, 'library');
  assert.equal(fox.expires_at, null);
  assert.equal(fox.folder, 'characters/fox');
  assert.deepEqual(fox.tags, ['reference']);
  assert.match(fox.sha256, /^[0-9a-f]{64}$/);
  assert.equal(fox.media.width, 8);
  assert.equal(page.data[1].media.duration_seconds, 4);
  const all = [];
  for await (const file of page) all.push(file.id);
  assert.equal(all.length, 3);
  assert.equal(f.calls[1].url.searchParams.get('cursor'), first.response.body.next_cursor);
  assert.equal(f.calls[1].url.searchParams.get('folder'), '');
  assert.equal(page._meta.requestId, first.response.headers['X-Request-Id']);
});

test('files.update, delete and usage', async () => {
  const f = mockFetch((req) => {
    if (req.method === 'PATCH') return respond(fixture('file_update'));
    if (req.method === 'DELETE') return respond(fixture('file_delete'));
    return respond(fixture('file_usage'));
  });
  const c = client(f);
  const id = fixture('file_update').response.body.id;
  const moved = await c.files.update(id, { folder: '', tags: [] });
  assert.equal(f.calls[0].url.pathname, `/v1/files/${id}`);
  assert.deepEqual(f.calls[0].json, { folder: '', tags: [] });
  assert.equal(moved.filename, 'fox-front.png');
  const gone = await c.files.delete(id);
  assert.equal(f.calls[1].url.pathname, `/v1/files/${id}`);
  assert.deepEqual([gone.object, gone.deleted], ['file.deleted', true]);
  const usage = await c.files.usage();
  assert.equal(f.calls[2].url.pathname, '/v1/files/usage');
  assert.ok(usage.bytes_used < usage.bytes_limit);
  assert.deepEqual(usage.folders[1], { path: 'characters/fox', files: 1, bytes: 68 });
  assert.deepEqual(
    [usage.enabled, usage.enabled_at, usage.min_paid, usage.paid, usage.eligible],
    [true, 1797816000, '10.0000', '25.0000', true],
  );
});

test('files.enable opens the library; it is refused until enough was paid, and upload never opens it', async () => {
  const f = mockFetch(() => respond(fixture('file_enable')));
  const opened = await client(f).files.enable();
  assert.deepEqual([f.calls[0].init.method, f.calls[0].url.pathname, f.calls[0].init.body ?? null], ['POST', '/v1/files/enable', null]);
  assert.deepEqual([opened.object, opened.enabled, opened.enabled_at, opened.eligible], ['file.usage', true, 1797816000, true]);
  assert.equal(typeof opened.min_paid, 'string');
  assert.equal(opened._meta.requestId, fixture('file_enable').response.headers['X-Request-Id']);

  const refused = mockFetch(() => respond(fixture('error_400_library_not_eligible')));
  await assert.rejects(
    client(refused).files.enable(),
    (e) => e instanceof BadRequestError && e.code === 'invalid_parameter' && e.param === undefined && /\$10\.0000 in total/.test(e.message),
  );

  // Opening the library is the account owner's act: a refused upload stays refused.
  const closed = mockFetch(() => respond(fixture('error_400_library_not_open')));
  await assert.rejects(
    client(closed).files.upload(new Uint8Array([1]), { filename: 'fox.png', contentType: 'image/png', purpose: 'library' }),
    (e) => e instanceof BadRequestError && e.param === 'purpose',
  );
  assert.equal(closed.calls.length, 1);
  assert.equal(closed.calls[0].url.pathname, '/v1/files');
});

test('files.downloadContent follows the redirect itself, without the key', async () => {
  const redirect = fixture('file_content');
  const f = mockFetch((req) =>
    req.url.pathname.endsWith('/content') ? respond(redirect) : new Response(new Uint8Array([1, 2, 3]), { status: 200, headers: { 'content-type': 'image/png' } }),
  );
  const c = new Vber({ apiKey: KEY, baseURL: 'http://api.test', fetch: f, maxRetries: 0, defaultHeaders: { 'x-team': 'a' } });
  const got = await c.files.downloadContent('file_1');
  assert.equal(f.calls[0].init.redirect, 'manual');
  assert.equal(f.calls[0].url.pathname, '/v1/files/file_1/content');
  assert.equal(f.calls[0].headers.authorization, `Bearer ${KEY}`);
  assert.equal(f.calls[1].url.toString(), redirect.response.headers.Location);
  assert.equal(f.calls[1].headers.authorization, undefined);
  assert.equal(f.calls[1].headers['x-team'], undefined);
  assert.equal((await got.bytes()).length, 3);
  const none = mockFetch(() => new Response(null, { status: 404 }));
  await assert.rejects(client(none).files.downloadContent('file_1'), NotFoundError);
});

test('files.upload to the library sends purpose, folder, tags and the SHA-256, then PUTs without the key', async () => {
  const created = fixture('file_create_library').response.body;
  const f = mockFetch((req) => {
    if (req.url.toString() === created.upload.url) return new Response(null, { status: 200 });
    if (req.method === 'POST') return respond(fixture('file_create_library'));
    return respond({ status: 200, headers: {}, body: { ...created, upload: undefined, status: 'ready', url: 'http://api.test/v1/files/' + created.id } });
  });
  const file = await client(f).files.upload(new TextEncoder().encode('test'), {
    filename: 'fox.png',
    contentType: 'image/png',
    purpose: 'library',
    folder: 'characters/fox',
    tags: ['reference'],
  });
  assert.deepEqual(f.calls[0].json, {
    filename: 'fox.png',
    content_type: 'image/png',
    size: 4,
    sha256: '9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08',
    purpose: 'library',
    folder: 'characters/fox',
    tags: ['reference'],
  });
  assert.equal(f.calls[1].method, 'PUT');
  assert.equal(f.calls[1].headers.authorization, undefined);
  assert.equal(file.status, 'ready');
  assert.equal(file.expires_at, null);
});

test('files.upload sends nothing when the library already holds the bytes', async () => {
  const f = mockFetch(() => respond(fixture('file_create_duplicate')));
  const file = await client(f).files.upload(new TextEncoder().encode('test'), { filename: 'fox.png', contentType: 'image/png', purpose: 'library' });
  assert.equal(f.calls.length, 1);
  assert.equal(f.calls[0].method, 'POST');
  assert.equal(file.status, 'ready');
  assert.equal(file.upload, undefined);
  // A one-off input without upload instructions stays an error.
  await assert.rejects(client(f).files.upload(new Uint8Array([1]), { filename: 'x.png', contentType: 'image/png' }), /no upload instructions/);
});

test('a one-off upload sends no library members; a full library is a 400 on size', async () => {
  const created = fixture('file_create').response.body;
  const f = mockFetch((req) => (req.method === 'POST' ? respond(fixture('file_create')) : new Response(null, { status: 200 })));
  await client(f).files.upload(new Uint8Array([1]), { filename: 'fox.png', contentType: 'image/png', waitReady: false });
  assert.deepEqual(Object.keys(f.calls[0].json).sort(), ['content_type', 'filename', 'sha256', 'size']);
  assert.equal(f.calls[1].url.toString(), created.upload.url);
  const full = mockFetch(() => respond(fixture('error_400_library_full')));
  await assert.rejects(
    client(full).files.create({ filename: 'big.mp4', content_type: 'video/mp4', size: 209715200, sha256: 'a'.repeat(64), purpose: 'library' }),
    (e) => e instanceof BadRequestError && e.param === 'size',
  );
});

test('path parameters are encoded and required', async () => {
  const f = mockFetch(() => respond(fixture('error_404_task')));
  await assert.rejects(client(f).tasks.retrieve('a/b?c'), NotFoundError);
  assert.equal(f.calls[0].url.pathname, '/v1/tasks/a%2Fb%3Fc');
  assert.throws(() => client(f).tasks.retrieve(''), TypeError);
});

test('a 400 on create carries the offending parameter', async () => {
  const f = mockFetch(() => respond(fixture('error_400')));
  await assert.rejects(client(f).tasks.create({ model: 'seedance-1-0-pro-fast', input: { duration: 99 } }), (e) => e instanceof BadRequestError && e.param === 'duration');
});

test('transfer errors name the host the same way in every SDK', async () => {
  const table = {
    'HTTPS://CDN.Example:443/x': 'cdn.example',
    'https://cdn.example:8443/x': 'cdn.example:8443',
    'http://CDN.example:80/x': 'cdn.example',
    'http://cdn.example:443/x': 'cdn.example:443',
    'http://localhost:59100/x': 'localhost:59100',
    'https://[2001:DB8::1]:443/x': '[2001:db8::1]',
    'http://[2001:db8::1]:8080/x': '[2001:db8::1]:8080',
    'https://user:pw@Storage.Test/x': 'storage.test',
  };
  for (const [url, host] of Object.entries(table)) {
    const f = mockFetch(() => new Response('<Error/>', { status: 404 }));
    const err = await client(f).tasks.download({ id: 't', status: 'succeeded', output: { video_url: url } }).catch((e) => e);
    assert.equal(err.message, `could not download the file: HTTP 404 from ${host}`, url);
  }
});

test('the API origin is scheme, host and effective port of the URL that answered', async () => {
  const envelope = JSON.stringify({ error: { type: 'not_found_error', code: 'resource_not_found', message: 'No such file.' } });
  const c = (fetch) => new Vber({ apiKey: KEY, baseURL: 'https://api.vber.ai', fetch, maxRetries: 0 });
  const download = async (url, answered) => {
    const f = mockFetch(() => respond({ status: 404, headers: { 'content-type': 'application/json' }, body_text: envelope, url: answered }));
    return c(f).tasks.download({ id: 't', status: 'succeeded', output: { video_url: url } }).catch((e) => e);
  };
  // Same origin, spelled differently: the API's error envelope is kept.
  assert.equal((await download('https://API.VBER.AI:443/v1/files/f/content')).code, 'resource_not_found');
  // Another port or scheme on the same host name is not the API.
  assert.equal((await download('https://api.vber.ai:8443/f')).message, 'could not download the file: HTTP 404 from api.vber.ai:8443');
  assert.equal((await download('http://api.vber.ai/f')).message, 'could not download the file: HTTP 404 from api.vber.ai');
  // Judged on the URL that answered, after redirects.
  assert.equal((await download('https://api.vber.ai/v1/files/f/content', 'https://cdn.vber.ai/o.mp4')).message, 'could not download the file: HTTP 404 from cdn.vber.ai');
  assert.equal((await download('https://cdn.vber.ai/o.mp4', 'https://api.vber.ai/v1/files/f/content')).code, 'resource_not_found');
});

test('a failed upload checks the API origin and names the host that answered', async () => {
  const created = fixture('file_create').response.body;
  const envelope = JSON.stringify({ error: { type: 'invalid_request_error', code: 'upload_expired', message: 'The upload URL expired.' } });
  const run = async (uploadURL, answered, res) => {
    const f = mockFetch((req) => {
      if (req.method === 'POST') return respond({ status: 200, headers: {}, body: { ...created, upload: { ...created.upload, url: uploadURL } } });
      return respond({ ...res, url: answered });
    });
    return client(f).files.upload(new Uint8Array([1]), { filename: 'x.png', contentType: 'image/png' }).catch((e) => e);
  };
  const own = await run('http://API.test:80/v1/uploads/x', undefined, { status: 400, headers: { 'content-type': 'application/json' }, body_text: envelope });
  assert.ok(own instanceof BadRequestError);
  assert.equal(own.code, 'upload_expired');
  const moved = await run('http://api.test/v1/uploads/x', 'https://Storage.Example:9000/b/k', { status: 403, headers: {}, body_text: '<Error><BucketName>b</BucketName></Error>' });
  assert.ok(moved instanceof PermissionDeniedError);
  assert.equal(moved.message, 'could not upload the file: HTTP 403 to storage.example:9000');
  assert.equal(moved.body, undefined);
});
