import { APIConnectionError } from '../errors.js';

/**
 * The error of a body that stopped before its end: the abort's own reason when `signal` was
 * aborted, else an `APIConnectionError` (runtimes throw a bare `TypeError: terminated` or the like).
 */
export function bodyError(err: unknown, signal?: AbortSignal): unknown {
  if (signal?.aborted) return signal.reason;
  return new APIConnectionError(`the connection was lost while reading the response: ${reasonOf(err)}`, { cause: err });
}

/**
 * The message of a runtime's or a custom `fetch`'s error without any URL or query string in it: a
 * pre-signed URL carries its signature. The original stays on `cause`.
 */
export function reasonOf(err: unknown): string {
  const message = String((err as Error)?.message ?? err)
    .replace(/\s*\bfor\s+"?[a-z][a-z0-9+.-]*:\/\/\S*/gi, '')
    .replace(/"?[a-z][a-z0-9+.-]*:\/\/\S*/gi, '')
    .replace(/\?\S*/g, '')
    .trim();
  return message || 'unknown error';
}

/** The same bytes, with a cut connection reported as {@link bodyError}. Locks `body` at the first read only. */
export function guardBody(body: ReadableStream<Uint8Array>, signal?: AbortSignal): ReadableStream<Uint8Array> {
  let reader: ReadableStreamDefaultReader<Uint8Array> | undefined;
  return new ReadableStream<Uint8Array>(
    {
      async pull(c) {
        try {
          reader ??= body.getReader();
          const { done, value } = await reader.read();
          if (done) c.close();
          else c.enqueue(value);
        } catch (err) {
          c.error(bodyError(err, signal));
        }
      },
      cancel: (reason) => (reader ?? body).cancel(reason),
    },
    { highWaterMark: 0 },
  );
}
