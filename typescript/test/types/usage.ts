// Compile-time checks of the public surface (`npm run typecheck`): overloads, narrowing and the
// generated contract types. Never executed.
import Vber, {
  type ChatCompletion,
  type ChatCompletionStream,
  type Quote,
  type Task,
  type WebhookEvent,
  type WithMeta,
  APIError,
  ModelRetiredError,
  QueueFullError,
  RateLimitError,
  TaskNotCancellableError,
  type ConcurrencyCategoryPool,
  type ConcurrencyModelPool,
  verifyWebhook,
} from '../../src/index.js';
import { readUpload, saveTo } from '../../src/node.js';

type Equal<A, B> = (<T>() => T extends A ? 1 : 2) extends <T>() => T extends B ? 1 : 2 ? true : false;
const assertType = <T extends true>(_v?: T) => undefined;

export async function usage(client: Vber): Promise<void> {
  const sync = await client.chat.completions.create({ model: 'm', messages: [{ role: 'user', content: 'hi' }] });
  assertType<Equal<typeof sync, WithMeta<ChatCompletion>>>();
  const stream = await client.chat.completions.create({ model: 'm', messages: [], stream: true });
  assertType<Equal<typeof stream, ChatCompletionStream>>();
  const quote = await client.tasks.quote({ model: 'v', input: {}, max_cost_estimate: '0.5000' });
  assertType<Equal<typeof quote, WithMeta<Quote>>>();
  assertType<Equal<typeof quote.charge_basis, 'actual_usage'>>();
  const cap: string | null = quote.max_cost_estimate;
  void cap;
  // max_cost_estimate is a 4-decimal USD string on every billable call, never a float.
  await client.chat.completions.create({ model: 'm', messages: [], max_cost_estimate: '0.0100' });
  await client.audio.transcriptions.create({ file: new Uint8Array(), model: 't', max_cost_estimate: '0.0100' });
  await client.videos.create({ model: 'v', prompt: 'p', max_cost_estimate: '1.0000' });
  // @ts-expect-error max_cost_estimate is a decimal string
  await client.images.generate({ model: 'i', prompt: 'p', max_cost_estimate: 0.5 });
  const task: Task = await client.tasks.run({ model: 'v', input: { prompt: 'x' } }, { maxWait: 60_000 });
  const status: 'queued' | 'processing' | 'succeeded' | 'failed' | 'canceled' = task.status;
  void status;
  // Queue fields: a position while queued, null otherwise; the wait helpers report each state.
  const position: number | null = task.queue_position;
  const queuedAt: number | null = task.queued_at;
  void [position, queuedAt];
  await client.tasks.wait(task, { onUpdate: (t) => void (t.status === 'queued' ? t.queue_position : t.progress) });
  try {
    await client.tasks.cancel(task.id);
  } catch (e) {
    if (e instanceof TaskNotCancellableError) void e.requestId;
    if (e instanceof QueueFullError) void e.details?.queue_limit;
    if (e instanceof ModelRetiredError) {
      const retiredAt: number | undefined = e.retiredAt;
      const replacement: string | null = e.replacement;
      void [retiredAt, replacement, e.details?.retired_at];
    }
  }
  const acct = await client.account.retrieve();
  const pools: ConcurrencyCategoryPool[] = acct.concurrency.categories;
  const own: ConcurrencyModelPool[] = acct.concurrency.models;
  const limit: number | null = pools[0]!.limit;
  void [own, limit];
  const slots: { limit: number; remaining: number } | undefined = sync._meta.concurrency;
  void slots;
  // @ts-expect-error model is required
  await client.chat.completions.create({ messages: [] });
  // @ts-expect-error messages must be chat messages
  await client.chat.completions.create({ model: 'm', messages: [{ role: 'robot' }] });
  // Extra model parameters are accepted (additionalProperties in the contract).
  await client.images.generate({ model: 'i', prompt: 'p', watermark: false });
  // @ts-expect-error dry_run belongs to quote()
  await client.tasks.create({ model: 'v', input: {}, dry_run: true });
  const text: string = await client.audio.transcriptions.create({ file: new Uint8Array(), model: 't', response_format: 'srt' });
  void text;
  const event: WebhookEvent = await verifyWebhook('{}', 't=1,v1=00', { secret: 's' });
  if (event.type === 'balance.low') {
    const available: string = event.data.available;
    void available;
  }
  try {
    await client.account.retrieve();
  } catch (e) {
    if (e instanceof RateLimitError) {
      const s: number | undefined = e.retryAfter;
      void s;
    } else if (e instanceof APIError) {
      const id: string | undefined = e.requestId;
      void id;
    }
  }
  const up = await readUpload('fox.png');
  const file = await client.files.upload(up.data, { filename: up.filename, contentType: up.contentType });
  const url: string | null = file.url;
  void url;
  await saveTo(await client.tasks.download(task), 'out.mp4');
}
