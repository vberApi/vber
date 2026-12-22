import type { BinaryResponse } from '../binary.js';
import { withTaskId } from '../core/annotate.js';
import { downloadURL } from '../core/download.js';
import { attachMeta, isTransient, type RequestOptions } from '../core/http.js';
import { sleep } from '../core/runtime.js';
import { APIError, TaskFailedError, VberError, WaitTimeoutError } from '../errors.js';
import { Page } from '../pagination.js';
import type { NoDryRun, Quote, Task, TaskCreateRequest, TaskList, TaskStatus, Without, WithMeta } from '../types.js';
import { APIResource, enc, preferWait } from './core.js';

export type TaskCreateParams = Without<TaskCreateRequest, 'dry_run'> & NoDryRun;

export interface TaskListParams {
  /** Page size, 1–100 (default 20). */
  limit?: number;
  cursor?: string;
  status?: TaskStatus;
  model?: string;
  /** Unix seconds, inclusive. */
  created_after?: number;
  /** Unix seconds, exclusive. */
  created_before?: number;
}

export interface WaitOptions {
  /** Give up after this many milliseconds (default 10 minutes) with `WaitTimeoutError`. */
  maxWait?: number;
  /** First polling interval in milliseconds (default 1000); grows ×1.5 up to `maxPollInterval`. */
  pollInterval?: number;
  /** Longest polling interval in milliseconds (default 10000). */
  maxPollInterval?: number;
  /**
   * Called with every state seen while waiting, the first one included: show `status`, and
   * `queue_position` while the task is `queued`. An exception thrown here ends the wait with it.
   */
  onUpdate?: (task: WithMeta<Task>) => void;
  signal?: AbortSignal;
}

/**
 * How a wait outlives failed polls (ms): it ends when no poll was answered for `giveUpAfter`, and
 * pauses at most `maxDelay` after a failed one. Not an option; an object so the tests can shorten it.
 */
export const polling = { giveUpAfter: 300_000, maxDelay: 30_000 };

const TERMINAL: ReadonlySet<TaskStatus> = new Set(['succeeded', 'failed', 'canceled']);

/** `succeeded`, `failed` and `canceled` are terminal. */
export function isTerminal(task: Pick<Task, 'status'>): boolean {
  return TERMINAL.has(task.status);
}

/**
 * Only a `queued` task (it has not started) can be canceled; a started one answers
 * `TaskNotCancellableError`. The status can change between a read and a cancel, so the cancel's
 * answer is the authority.
 */
export function isCancellable(task: Pick<Task, 'status'>): boolean {
  return task.status === 'queued';
}

/**
 * Every result URL of a task's `output`, in a stable order (`video_url`, then `image_urls[]`, …).
 * All of them point to the platform CDN and expire at `task.expires_at`.
 */
export function outputUrls(task: Pick<Task, 'output'>): string[] {
  const out: string[] = [];
  const walk = (v: unknown) => {
    if (typeof v === 'string') {
      if (/^https?:\/\//i.test(v) && !out.includes(v)) out.push(v);
    } else if (Array.isArray(v)) v.forEach(walk);
    else if (v && typeof v === 'object') Object.keys(v).sort(urlKeyOrder).forEach((k) => walk((v as Record<string, unknown>)[k]));
  };
  walk(task.output);
  return out;
}

// The main artefact first: video, image(s), audio; previews (thumbnail, last frame) after.
function urlKeyOrder(a: string, b: string): number {
  const rank = (k: string) => (/thumbnail|last_frame|preview|cover/.test(k) ? 1 : 0);
  return rank(a) - rank(b) || a.localeCompare(b);
}

/** Unified asynchronous tasks: video and long-running image or audio models. */
export class Tasks extends APIResource {
  /**
   * Creates a task. It starts at once when its concurrency pool has a free slot; otherwise it is
   * accepted as `queued` with a `queue_position` and starts in order. A full queue throws
   * `QueueFullError` (nothing created or charged). `wait` (seconds, ≤ 60) sends `Prefer: wait=N`:
   * the call returns as soon as the task finishes, or its current state after N seconds.
   */
  create(params: TaskCreateParams, opts?: RequestOptions & { wait?: number }): Promise<WithMeta<Task>> {
    const pw = preferWait(opts?.wait, opts?.timeout ?? this.http.config.timeout);
    return this.http.json(
      { method: 'POST', path: '/v1/tasks', body: params, headers: pw?.headers },
      pw ? { ...opts, timeout: pw.timeout } : opts,
    );
  }

  /** Prices the task (`dry_run`): the amount that would be authorized. Nothing runs or is charged. */
  quote(params: TaskCreateParams, opts?: RequestOptions): Promise<WithMeta<Quote>> {
    return this.http.json({ method: 'POST', path: '/v1/tasks', body: { ...params, dry_run: true } }, opts);
  }

  retrieve(id: string, opts?: RequestOptions): Promise<WithMeta<Task>> {
    return this.http.json({ method: 'GET', path: `/v1/tasks/${enc(id)}` }, opts);
  }

  /** Lists tasks, newest first. `for await (const t of await client.tasks.list())` walks every page. */
  async list(params: TaskListParams = {}, opts?: RequestOptions): Promise<Page<Task>> {
    const res = await this.http.json<TaskList>({ method: 'GET', path: '/v1/tasks', query: { ...params } }, opts);
    return new Page(res.data, res.next_cursor, (cursor) => this.list({ ...params, cursor }, opts), res._meta);
  }

  /**
   * Cancels a task that is still `queued`: it never starts, its authorized amount is released in
   * full and nothing is charged; resolves with the `canceled` task (also when it was canceled
   * already). A task that has started (`processing`) or finished throws `TaskNotCancellableError`
   * and is not affected.
   */
  cancel(id: string, opts?: RequestOptions): Promise<WithMeta<Task>> {
    return this.http.json({ method: 'POST', path: `/v1/tasks/${enc(id)}/cancel` }, opts);
  }

  /**
   * Polls until the task is terminal (any of `succeeded`, `failed`, `canceled`) and returns it. A
   * `queued` task is waited for like a running one; `onUpdate` sees its `queue_position`. After
   * `maxWait` it throws `WaitTimeoutError` and the task carries on (cancel it if it is no longer
   * wanted: free while queued). A poll that fails for a passing reason (connection, timeout, 408,
   * 429, 5xx) does not end the wait unless none was answered for 5 minutes. Every error thrown here
   * carries the task's ID in `taskId`.
   */
  async wait(task: string | Task, opts: WaitOptions & RequestOptions = {}): Promise<WithMeta<Task>> {
    let answered = Date.now();
    const deadline = answered + (opts.maxWait ?? 600_000);
    let interval = Math.max(100, opts.pollInterval ?? 1000);
    const max = Math.max(interval, opts.maxPollInterval ?? 10_000);
    const { maxWait: _w, pollInterval: _p, maxPollInterval: _m, onUpdate, idempotencyKey: _k, ...reqOpts } = opts;
    const id = typeof task === 'string' ? task : task.id;
    let current = typeof task === 'string' ? undefined : (task as WithMeta<Task>);
    let failure: VberError | undefined;
    if (current) onUpdate?.(current);
    while (!current || !isTerminal(current)) {
      const giveUp = answered + polling.giveUpAfter;
      if (current || failure) {
        const now = Date.now();
        if (now >= deadline) throw new WaitTimeoutError(current ?? ({ id } as Task), failure && { cause: failure });
        let pause = interval;
        if (failure) {
          const retryAfter = failure instanceof APIError ? (failure.retryAfter ?? 0) * 1000 : 0;
          pause = Math.max(0, Math.min(Math.max(interval, retryAfter), polling.maxDelay, giveUp - now));
        }
        await sleep(Math.min(pause, deadline - now), opts.signal);
        interval = Math.min(max, Math.round(interval * 1.5));
      }
      try {
        current = await this.http.json<Task>(
          { method: 'GET', path: `/v1/tasks/${enc(id)}`, deadline: Math.min(deadline, giveUp) },
          reqOpts,
        );
      } catch (err) {
        if (opts.signal?.aborted || !(err instanceof VberError)) throw err;
        failure = withTaskId(err, id);
        if (!isTransient(failure) || (giveUp <= deadline && Date.now() >= giveUp)) throw failure;
        continue;
      }
      answered = Date.now();
      failure = undefined;
      onUpdate?.(current);
    }
    return current;
  }

  /**
   * Creates the task and waits for its result: `Prefer: wait` first (no polling for tasks that
   * finish within a minute), then polling (`onUpdate` sees each state, a queued one with its
   * `queue_position`). Resolves only with a `succeeded` task; throws `TaskFailedError` for
   * `failed` / `canceled` (`code: "queue_timeout"` when it never started: not charged) and
   * `WaitTimeoutError` after `maxWait` ms, leaving the task running or queued. Once the task
   * exists, every error carries its ID in `taskId`: wait for that task again, do not run a new one.
   */
  async run(params: TaskCreateParams, opts: WaitOptions & RequestOptions = {}): Promise<WithMeta<Task>> {
    const maxWait = opts.maxWait ?? 600_000;
    const started = Date.now();
    const { maxWait: _w, pollInterval: _p, maxPollInterval: _m, onUpdate: _u, ...reqOpts } = opts;
    const created = await this.create(params, { ...reqOpts, wait: Math.min(60, Math.max(1, Math.floor(maxWait / 1000))) });
    let done: WithMeta<Task>;
    if (isTerminal(created)) {
      opts.onUpdate?.(created);
      done = created;
    } else {
      done = await this.wait(created, { ...opts, maxWait: Math.max(0, maxWait - (Date.now() - started)) });
    }
    if (done.status !== 'succeeded') throw new TaskFailedError(done);
    return done;
  }

  /** Whether the task can still be canceled (see `isCancellable`). */
  isCancellable(task: Pick<Task, 'status'>): boolean {
    return isCancellable(task);
  }

  /** Every result URL of a task's `output` (see `outputUrls`). */
  outputUrls(task: Pick<Task, 'output'>): string[] {
    return outputUrls(task);
  }

  /**
   * Downloads a result file of a succeeded task: `index` picks one of `outputUrls(task)` (default
   * the first, the main artefact). The API key is never sent to the CDN.
   */
  async download(task: Task | string, opts: RequestOptions & { index?: number } = {}): Promise<BinaryResponse> {
    const t = typeof task === 'string' ? await this.retrieve(task, opts) : task;
    if (t.status !== 'succeeded') throw new VberError(`task ${t.id} is ${t.status}; only succeeded tasks have results`);
    const urls = outputUrls(t);
    const url = urls[opts.index ?? 0];
    if (!url) throw new VberError(`task ${t.id} has no result file at index ${opts.index ?? 0}`);
    return downloadURL(this.http, url, opts);
  }
}

export { attachMeta };
