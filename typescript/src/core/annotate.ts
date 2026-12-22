import type { VberError } from '../errors.js';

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
