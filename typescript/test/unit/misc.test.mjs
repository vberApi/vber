import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { test } from 'node:test';
import { VERSION, formatUSD, parseSSE, toNanoUSD } from '../../dist/esm/index.js';

const require = createRequire(import.meta.url);

test('money helpers are exact', () => {
  assert.equal(toNanoUSD('1.3955'), 1_395_500_000n);
  assert.equal(toNanoUSD('0.1289652'), 128_965_200n);
  assert.equal(toNanoUSD('-4.2310'), -4_231_000_000n);
  assert.equal(toNanoUSD('7'), 7_000_000_000n);
  assert.throws(() => toNanoUSD('1.0e3'), TypeError);
  assert.throws(() => toNanoUSD('0.1234567891'), TypeError);
  assert.equal(formatUSD(1_395_500_000n), '1.3955');
  assert.equal(formatUSD(1_395_400_001n), '1.3955', 'rounded up once, like a charge');
  assert.equal(formatUSD(0n), '0.0000');
  assert.equal(formatUSD(-4_231_000_000n), '-4.2310');
  const sum = ['0.2351', '0.0001', '1.3955'].map(toNanoUSD).reduce((a, b) => a + b, 0n);
  assert.equal(formatUSD(sum), '1.6307');
});

async function collect(chunks) {
  const enc = new TextEncoder();
  const body = new ReadableStream({
    start(c) {
      for (const s of chunks) c.enqueue(enc.encode(s));
      c.close();
    },
  });
  const out = [];
  for await (const ev of parseSSE(body)) out.push(ev);
  return out;
}

test('SSE parser: CRLF split across chunks, multi-line data, comments, names', async () => {
  const evs = await collect([': keep-alive\r\n', 'event: message_start\r', '\ndata: {"a":', '1}\r\n\r\n', 'data: line1\ndata: line2\n\n', 'data: tail']);
  assert.deepEqual(
    evs.map((e) => [e.event, e.data]),
    [
      ['message_start', '{"a":1}'],
      [undefined, 'line1\nline2'],
      [undefined, 'tail'],
    ],
  );
});

test('SSE parser: multi-byte characters split between chunks', async () => {
  const bytes = new TextEncoder().encode('data: 紅狐\n\n');
  const body = new ReadableStream({
    start(c) {
      c.enqueue(bytes.slice(0, 8));
      c.enqueue(bytes.slice(8));
      c.close();
    },
  });
  const out = [];
  for await (const ev of parseSSE(body)) out.push(ev.data);
  assert.deepEqual(out, ['紅狐']);
});

test('the CommonJS build loads with require()', () => {
  const cjs = require('../../dist/cjs/index.js');
  assert.equal(typeof cjs.Vber, 'function');
  assert.equal(cjs.default, cjs.Vber);
  assert.equal(cjs.VERSION, VERSION);
  const node = require('../../dist/cjs/node.js');
  assert.equal(typeof node.saveTo, 'function');
});

test('the package version matches package.json', () => {
  assert.equal(VERSION, require('../../package.json').version);
});
