import { APIConnectionError, APIError, type VberError } from '../errors.js';

/** Replaces an error's message, also where the runtime copied it into `stack`. */
export function setMessage(err: Error, message: string): void {
  if (err.stack && err.message) err.stack = err.stack.replace(err.message, () => message);
  err.message = message;
}

/** Names the task an error is about, in `taskId` and in the message; the class stays. */
export function withTaskId<E extends VberError>(err: E, taskId: string): E {
  if (err.taskId === undefined) {
    Object.assign(err, { taskId });
    if (!err.message.includes(taskId)) setMessage(err, `${err.message} (task ${taskId})`);
  }
  return err;
}

/**
 * Records the key a failed POST was sent under; the message names it when the result is not known: no
 * answer, still running, or (`unreadable`) a successful answer that cannot be read or ended early.
 */
export function withIdempotencyKey<E extends VberError>(err: E, key: string | undefined, unreadable = false): E {
  if (key === undefined) return err;
  Object.assign(err, { idempotencyKey: key });
  const open = unreadable || err instanceof APIConnectionError || (err instanceof APIError && err.code === 'request_in_progress');
  if (open && !err.message.includes(key)) setMessage(err, `${err.message} (Idempotency-Key ${key})`);
  return err;
}
