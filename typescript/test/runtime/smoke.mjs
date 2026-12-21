// Runtime smoke test of the built ESM package with Web APIs only (no Node built-ins), run on
// Node 18, Deno and Bun by `make sdk-test`: request building, streaming, retries, typed errors,
// Web Crypto webhook verification and money helpers.
import { NotFoundError, Vber, formatUSD, signWebhook, toNanoUSD, verifyWebhook } from '../../dist/esm/index.js';

const fail = (msg) => {
  throw new Error(`runtime smoke: ${msg}`);
};
const json = (status, body, headers = {}) =>
  new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json', 'x-request-id': 'req_smoke', ...headers } });

const calls = [];
const fetchImpl = async (url, init) => {
  calls.push({ url: String(url), init });
  const u = new URL(url);
  if (u.pathname === '/v1/models/missing') {
    return json(404, { error: { type: 'not_found_error', code: 'model_not_found', message: 'The model does not exist.', request_id: 'req_smoke' } });
  }
  if (calls.length === 1) return json(503, { error: { type: 'api_error', code: 'service_unavailable', message: 'busy' } }, { 'retry-after': '0' });
  if (JSON.parse(init.body ?? '{}').stream) {
    const sse =
      'data: {"id":"req_1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"Hi"},"finish_reason":null}]}\n\n' +
      'data: {"id":"req_1","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2,"cost":"0.0001","currency":"USD"}}\n\ndata: [DONE]\n\n';
    const bytes = new TextEncoder().encode(sse);
    const body = new ReadableStream({
      start(c) {
        c.enqueue(bytes.slice(0, 40));
        c.enqueue(bytes.slice(40));
        c.close();
      },
    });
    return new Response(body, { status: 200, headers: { 'content-type': 'text/event-stream' } });
  }
  return json(200, { object: 'quote', cost_estimate: '0.0234', currency: 'USD' }, { 'x-cost': '0.0234' });
};

const client = new Vber({ apiKey: 'sk-vb-smoke', baseURL: 'https://api.example.test/v1', fetch: fetchImpl, maxRetries: 1 });
const quote = await client.tasks.quote({ model: 'v', input: { prompt: 'x' } });
if (quote.cost_estimate !== '0.0234' || quote._meta.requestId !== 'req_smoke') fail('quote');
if (calls.length !== 2 || calls[0].init.headers['idempotency-key'] !== calls[1].init.headers['idempotency-key']) fail('retry with the same key');
const stream = await client.chat.completions.stream({ model: 'm', messages: [{ role: 'user', content: 'hi' }] });
const final = await stream.finalCompletion();
if (final.choices[0].message.content !== 'Hi' || final.usage.cost !== '0.0001') fail('stream');
try {
  await client.models.retrieve('missing');
  fail('missing model accepted');
} catch (e) {
  if (!(e instanceof NotFoundError) || e.code !== 'model_not_found') throw e;
}
const body = '{"id":"evt_1","object":"event","type":"webhook.test","created_at":1,"data":{"message":"hi"}}';
const sig = await signWebhook(body, 'whsec_smoke', 1797000000);
const ev = await verifyWebhook(body, sig, { secret: 'whsec_smoke', now: 1797000000 });
if (ev.type !== 'webhook.test') fail('webhook');
if (formatUSD(toNanoUSD('0.2351') + toNanoUSD('1.3955')) !== '1.6306') fail('money');
const runtime = typeof Deno !== 'undefined' ? `deno ${Deno.version.deno}` : typeof Bun !== 'undefined' ? `bun ${Bun.version}` : `node ${process.version}`;
console.log(`runtime smoke ok on ${runtime}`);
