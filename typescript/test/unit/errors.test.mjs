import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import * as sdk from '../../dist/esm/index.js';
import { KEY, SPEC, fixture, mockFetch, respond } from '../helpers.mjs';

const client = (fetch) => new sdk.Vber({ apiKey: KEY, baseURL: 'http://api.test', fetch, maxRetries: 0 });

const cases = [
  ['error_401', sdk.AuthenticationError, 401, 'authentication_error', 'invalid_api_key'],
  ['error_404_model', sdk.NotFoundError, 404, 'not_found_error', 'model_not_found'],
  ['error_404_model_retired', sdk.ModelRetiredError, 404, 'not_found_error', 'model_retired'],
  ['error_404_model_retired_no_replacement', sdk.ModelRetiredError, 404, 'not_found_error', 'model_retired'],
  ['error_404_task', sdk.NotFoundError, 404, 'not_found_error', 'resource_not_found'],
  ['error_400', sdk.BadRequestError, 400, 'invalid_request_error', 'invalid_parameter'],
  ['error_402_max_cost_estimate', sdk.MaxCostEstimateExceededError, 402, 'billing_error', 'max_cost_estimate_exceeded'],
  ['error_429', sdk.RateLimitError, 429, 'rate_limit_error', 'concurrency_limit_exceeded'],
  ['error_429_queue_full', sdk.QueueFullError, 429, 'rate_limit_error', 'queue_full'],
  ['error_409_not_cancellable', sdk.TaskNotCancellableError, 409, 'conflict_error', 'task_not_cancellable'],
  ['error_503', sdk.ServiceUnavailableError, 503, 'api_error', 'service_unavailable'],
  ['error_messages_404', sdk.NotFoundError, 404, 'not_found_error', 'model_not_found'],
];

for (const [name, Cls, status, type, code] of cases) {
  test(`recorded ${name} maps to ${Cls.name}`, async () => {
    const fx = fixture(name);
    const f = mockFetch(() => respond(fx));
    await assert.rejects(client(f).account.retrieve(), (e) => {
      assert.ok(e instanceof Cls, `${e.constructor.name} is ${Cls.name}`);
      assert.ok(e instanceof sdk.APIError && e instanceof sdk.VberError);
      assert.equal(e.status, status);
      assert.equal(e.type, type);
      assert.equal(e.code, code);
      assert.match(e.requestId, /^req_/);
      assert.equal(e.requestId, fx.response.headers['X-Request-Id']);
      if (name === 'error_400') assert.equal(e.param, 'duration');
      if (name === 'error_402_max_cost_estimate') assert.equal(e.param, 'max_cost_estimate');
      if (name === 'error_503') assert.equal(e.retryAfter, 1);
      return true;
    });
  });
}

test('every code of the contract error catalogue maps to its row’s class', () => {
  const spec = JSON.parse(readFileSync(SPEC, 'utf8'));
  const byStatus = {
    400: sdk.BadRequestError,
    401: sdk.AuthenticationError,
    402: sdk.BillingError,
    403: sdk.PermissionDeniedError,
    404: sdk.NotFoundError,
    409: sdk.ConflictError,
    422: sdk.UnprocessableEntityError,
    429: sdk.RateLimitError,
    500: sdk.InternalServerError,
    502: sdk.GenerationFailedError,
    503: sdk.ServiceUnavailableError,
    504: sdk.GatewayTimeoutError,
  };
  const special = {
    idempotency_key_reused: sdk.IdempotencyKeyReusedError,
    max_cost_estimate_exceeded: sdk.MaxCostEstimateExceededError,
    content_rejected: sdk.ContentRejectedError,
    input_unprocessable: sdk.InputUnprocessableError,
    task_not_cancellable: sdk.TaskNotCancellableError,
    queue_full: sdk.QueueFullError,
    model_retired: sdk.ModelRetiredError,
  };
  let n = 0;
  for (const row of spec['x-error-catalog']) {
    for (const code of row.codes) {
      const body = { error: { type: row.type, code, message: 'm', request_id: 'req_x' } };
      const viaStatus = sdk.makeAPIError(row.status, body);
      const viaStream = sdk.makeAPIError(undefined, body); // stream error events carry no status
      for (const e of [viaStatus, viaStream]) {
        assert.ok(e instanceof byStatus[row.status], `${code} → ${byStatus[row.status].name}`);
        if (special[code]) assert.ok(e instanceof special[code], `${code} → ${special[code].name}`);
      }
      n++;
    }
  }
  assert.equal(n, 30, 'the error table has 30 codes');
});

test('model_retired is a NotFoundError with when it was retired and what replaces it; never retried', async () => {
  for (const [name, replacement] of [
    ['error_404_model_retired', 'seedance-2-5'],
    ['error_404_model_retired_no_replacement', null],
  ]) {
    const f = mockFetch(() => respond(fixture(name)));
    const c = new sdk.Vber({ apiKey: KEY, baseURL: 'http://api.test', fetch: f, maxRetries: 2 });
    await assert.rejects(c.tasks.create({ model: 'seedance-1-0-pro-fast', input: {} }), (e) => {
      assert.ok(e instanceof sdk.ModelRetiredError && e instanceof sdk.NotFoundError);
      assert.equal(e.retiredAt, 1799625600);
      assert.equal(e.replacement, replacement);
      assert.deepEqual(e.details, { retired_at: 1799625600, replacement });
      assert.match(e.message, /was retired on 2027-01-11/);
      return true;
    });
    assert.equal(f.calls.length, 1, 'a 404 is not retried');
  }
  // A body without details (an older gateway) still maps to the class, with nothing to read.
  const bare = sdk.makeAPIError(404, { error: { type: 'not_found_error', code: 'model_retired', message: 'm' } });
  assert.ok(bare instanceof sdk.ModelRetiredError);
  assert.equal(bare.retiredAt, undefined);
  assert.equal(bare.replacement, null);
});

test('an unknown code falls back to the HTTP status, then APIError', () => {
  assert.ok(sdk.makeAPIError(402, { error: { code: 'new_code', message: 'x' } }) instanceof sdk.BillingError);
  const e = sdk.makeAPIError(418, 'teapot');
  assert.equal(e.constructor, sdk.APIError);
  assert.equal(e.message, '418: teapot');
});

test('Retry-After accepts seconds and HTTP dates', () => {
  assert.equal(sdk.makeAPIError(503, {}, new Headers({ 'retry-after': '7' })).retryAfter, 7);
  const later = new Date(Date.now() + 5000).toUTCString();
  const s = sdk.makeAPIError(503, {}, new Headers({ 'retry-after': later })).retryAfter;
  assert.ok(s > 3 && s <= 5);
});
