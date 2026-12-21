<?php

declare(strict_types=1);

namespace Vber\Exception;

/**
 * 409 task_not_cancellable: the task has started (processing) or finished and can no longer be
 * canceled; it is not affected. Only a queued task can be canceled. Never retried.
 */
class TaskNotCancellableException extends ConflictException
{
}
