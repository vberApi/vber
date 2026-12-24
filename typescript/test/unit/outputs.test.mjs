// Results of several files: what each file is, the names they are saved under, and saving them all.
import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { basename, join } from 'node:path';
import { after, test } from 'node:test';
import { APIConnectionError, DownloadError, NotFoundError, Vber, outputFiles, outputUrls, signWebhook, verifyWebhook } from '../../dist/esm/index.js';
import { readUpload, saveAll } from '../../dist/esm/node.js';
import { KEY, fixture, mockFetch } from '../helpers.mjs';

const { cases } = fixture('output_files');
const objSet = cases.find((c) => c.name.startsWith('an OBJ'));
const names = objSet.files.map((f) => f.filename);
const done = fixture('task_succeeded').response.body;
const taskWith = (output, fields = {}) => ({ ...done, output, ...fields });
const client = (fetch, options = {}) => new Vber({ apiKey: KEY, baseURL: 'http://api.test', fetch, maxRetries: 0, ...options });
const file = (body = 'x', headers = {}) => new Response(body, { status: 200, headers });

const root = mkdtempSync(join(tmpdir(), 'vber-outputs-'));
after(() => rmSync(root, { recursive: true, force: true }));
let n = 0;
const dir = () => join(root, String(n++));

for (const c of cases) {
  test(`every file once, with a safe name: ${c.name}`, () => {
    const files = outputFiles({ output: c.output });
    assert.deepEqual(files, c.files.map(({ content_type: contentType, ...f }) => ({ ...f, contentType })));
    assert.deepEqual(outputUrls({ output: c.output }), c.files.map((f) => f.url));
    const lower = files.map((f) => f.filename.toLowerCase());
    assert.equal(new Set(lower).size, lower.length);
    assert.ok(lower.every((f) => !/[/\\]|^\./.test(f)));
  });
}

test('a webhook event carries the same files', async () => {
  const body = JSON.stringify({ id: 'evt_1', object: 'event', type: 'task.succeeded', created_at: 1, data: taskWith(objSet.output) });
  const event = await verifyWebhook(body, await signWebhook(body, 'whsec_x'), { secret: 'whsec_x' });
  assert.deepEqual(outputFiles(event.data).map((f) => f.filename), names);
});

test('saveAll keeps the names a set refers to, without the key, and skips what is there', async () => {
  const f = mockFetch((req) => file(req.url.pathname));
  const c = client(f, { defaultHeaders: { 'X-Secret': 's' } });
  const out = dir();
  const task = taskWith(objSet.output);
  const saved = await saveAll(c, task, out);
  assert.deepEqual(saved.map((s) => s.path), names.map((name) => join(out, task.id, name)));
  assert.equal(readFileSync(join(out, task.id, 'model.mtl'), 'utf8'), '/r7d/d2/model.mtl');
  assert.ok(saved.every((s) => !s.skipped && s.bytes === statSync(s.path).size));
  assert.ok(f.calls.every((r) => r.headers.authorization === undefined && r.headers['x-secret'] === undefined));
  const again = await saveAll(c, task, out);
  assert.ok(again.every((s) => s.skipped) && f.calls.length === 5);
});

for (const c of cases.filter((c) => c.references)) {
  test(`a set opens from its folder: ${c.name}`, async () => {
    const types = Object.fromEntries(c.output.outputs.map((e) => [e.url, e.content_type]));
    const out = dir();
    const task = taskWith(c.output);
    const saved = await saveAll(client(mockFetch((req) => file(c.bodies[req.url.href], { 'content-type': types[req.url.href] }))), task, out);
    assert.deepEqual(saved.map((s) => s.bytes), saved.map((s) => s.file.size));
    for (const ref of c.references) {
      assert.ok(readFileSync(join(out, task.id, ref.in), 'utf8').includes(ref.says));
      assert.ok(existsSync(join(out, task.id, ref.finds)));
    }
  });
}

test('one failed file leaves the others, and a second call fetches only it', async () => {
  const task = taskWith(objSet.output);
  let broken = true;
  const f = mockFetch((req) => {
    if (req.url.pathname.startsWith('/v1/tasks/')) return Response.json(task);
    return broken && /model\.mtl$|normal\.png$/.test(req.url.pathname) ? new Response('<Key>secret</Key>', { status: 404 }) : file();
  });
  const out = dir();
  await assert.rejects(saveAll(client(f), task, out), (e) => {
    assert.ok(e instanceof DownloadError && e.taskId === task.id && e.saved.length === 3);
    assert.deepEqual(e.failed.map((x) => x.file.filename), ['model.mtl', 'model_normal.png']);
    assert.ok(e.failed[0].error instanceof NotFoundError);
    assert.match(e.message, /2 of 5 files .*model\.mtl: could not download the file: HTTP 404 from cdn\.vber\.ai/);
    assert.doesNotMatch(e.message, /secret/);
    return true;
  });
  assert.equal(f.calls.filter((r) => r.url.pathname.startsWith('/v1/tasks/')).length, 1, 'the links did not change: the task is read again once');
  broken = false;
  const before = f.calls.length;
  assert.deepEqual((await saveAll(client(f), task, out)).map((s) => s.skipped), [true, false, true, false, true]);
  assert.equal(f.calls.length, before + 2);
});

test('an expired link is renewed', async () => {
  const signed = (sig) => {
    const o = structuredClone(objSet.output);
    for (const e of o.outputs) e.url += `?sig=${sig}`;
    o.model_url += `?sig=${sig}`;
    return taskWith(o);
  };
  const f = mockFetch((req) => {
    if (req.url.pathname.startsWith('/v1/tasks/')) return Response.json(signed('new'));
    return req.url.searchParams.get('sig') === 'new' ? file() : new Response(null, { status: 403 });
  });
  const saved = await saveAll(client(f), signed('old'), dir());
  assert.ok(saved.length === 5 && saved.every((s) => s.file.url.endsWith('sig=new')));
  assert.equal(f.calls.length, 1 + 1 + 5, 'one refusal, one read of the task, then the new links');
});

test('a file without an extension gets that of its type', async () => {
  const c = client(mockFetch(() => file('glTF', { 'content-type': 'model/gltf-binary; x=1' })));
  const task = taskWith({ model_url: 'https://cdn.vber.ai/r7d/a/output' });
  const out = dir();
  assert.equal(basename((await saveAll(c, task, out))[0].path), 'model.glb');
  assert.equal((await saveAll(c, task, out))[0].skipped, true);
});

test('a cut download leaves no partial file; an abort ends the call', async () => {
  const cut = () =>
    new ReadableStream({
      pull(controller) {
        controller.enqueue(new Uint8Array([1]));
        controller.error(new Error('reset'));
      },
    });
  const task = taskWith(objSet.output);
  const out = dir();
  await assert.rejects(saveAll(client(mockFetch((req) => file(req.url.pathname.endsWith('.obj') ? cut() : 'x'))), task, out), (e) => {
    assert.ok(e instanceof DownloadError && e.failed[0].error instanceof APIConnectionError);
    return true;
  });
  assert.deepEqual(readdirSync(join(out, task.id)).sort(), names.slice(1).sort());

  const controller = new AbortController();
  const f = mockFetch(() => {
    controller.abort(new Error('stop'));
    throw controller.signal.reason;
  });
  await assert.rejects(saveAll(client(f), task, dir(), { signal: controller.signal }), /^Error: stop$/);
  assert.equal(f.calls.length, 1);
});

test('nothing to download is said', async () => {
  const c = client(mockFetch(() => new Response(null, { status: 500 })));
  const out = dir();
  await assert.rejects(saveAll(c, taskWith(null, { output_expired: true }), out), /they have expired/);
  await assert.rejects(saveAll(c, taskWith({ text: '{}' }), out), /no result files/);
  await assert.rejects(saveAll(c, taskWith(objSet.output, { status: 'failed' }), out), /only succeeded/);
  await assert.rejects(saveAll(c, taskWith(objSet.output, { id: '../../up' }), out), /not a task id/);
  assert.equal(existsSync(out), false);
});

test('readUpload declares the types the API knows', async () => {
  for (const [name, type] of Object.entries({ 'a.GLB': 'model/gltf-binary', 'a.obj': 'model/obj', 'a.pdf': 'application/pdf', 'a.md': 'text/markdown', 'a.jpeg': 'image/jpeg' })) {
    writeFileSync(join(root, name), 'x');
    assert.equal((await readUpload(join(root, name))).contentType, type);
  }
});
