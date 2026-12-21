import assert from 'node:assert/strict';
import { test } from 'node:test';
import { Vber, WebhookVerificationError, signWebhook, verifyWebhook } from '../../dist/esm/index.js';
import { fixture, withEnv } from '../helpers.mjs';

const v = fixture('webhook');
const at = { now: v.timestamp };

test('verifies the shared vector and returns the parsed event', async () => {
  const ev = await verifyWebhook(v.body, v.signature, { secret: v.secret, ...at });
  assert.equal(ev.id, v.event_id);
  assert.equal(ev.type, 'task.succeeded');
});

test('accepts raw bytes, a Headers object and a Node-style header record', async () => {
  const bytes = new TextEncoder().encode(v.body);
  await verifyWebhook(bytes, new Headers({ 'x-vber-signature': v.signature }), { secret: v.secret, ...at });
  await verifyWebhook(v.body, { 'X-Vber-Signature': v.signature, 'x-event-id': v.event_id }, { secret: v.secret, ...at });
});

test('during a rotation either secret verifies', async () => {
  await verifyWebhook(v.body, v.signature_rotating, { secret: v.secret, ...at });
  await verifyWebhook(v.body, v.signature_rotating, { secret: v.retired_secret, ...at });
  await verifyWebhook(v.body, v.signature, { secret: ['whsec_other', v.secret], ...at });
});

test('rejects a tampered signature, a changed body, a wrong secret', async () => {
  const bad = (p) => assert.rejects(p, WebhookVerificationError);
  await bad(verifyWebhook(v.body, v.signature_tampered, { secret: v.secret, ...at }));
  await bad(verifyWebhook(v.body + ' ', v.signature, { secret: v.secret, ...at }));
  await bad(verifyWebhook(v.body, v.signature, { secret: 'whsec_wrong', ...at }));
});

test('rejects stale timestamps unless the tolerance is disabled', async () => {
  await assert.rejects(verifyWebhook(v.body, v.signature, { secret: v.secret, now: v.timestamp + 301 }), /tolerance/);
  await verifyWebhook(v.body, v.signature, { secret: v.secret, now: v.timestamp + 10_000, tolerance: 0 });
});

test('rejects missing or malformed headers and a missing secret', async () => {
  await assert.rejects(verifyWebhook(v.body, undefined, { secret: v.secret }), /missing/);
  await assert.rejects(verifyWebhook(v.body, 'v1=abc', { secret: v.secret }), /malformed/);
  await assert.rejects(verifyWebhook(v.body, `t=${v.timestamp}`, { secret: v.secret }), /malformed/);
  await withEnv({ VBER_WEBHOOK_SECRET: undefined }, () =>
    assert.rejects(verifyWebhook(v.body, v.signature, { ...at }), /no webhook secret/),
  );
});

test('sign() round-trips and client.webhooks uses the configured secret', async () => {
  const header = await signWebhook(v.body, v.secret, v.timestamp);
  assert.equal(header, v.signature);
  const c = new Vber({ apiKey: null, webhookSecret: v.secret, fetch: () => {} });
  const ev = await c.webhooks.verify(v.body, header, at);
  assert.equal(ev.id, v.event_id);
});

test('VBER_WEBHOOK_SECRET is the default secret', () =>
  withEnv({ VBER_WEBHOOK_SECRET: v.secret }, () => verifyWebhook(v.body, v.signature, at)));
