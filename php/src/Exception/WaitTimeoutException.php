<?php

declare(strict_types=1);

namespace Vber\Exception;

use Vber\Object\Task;

/**
 * tasks->wait() / tasks->run() gave up before the task was terminal. The task carries on (running,
 * or waiting in its queue); $task is the last state seen. A queued task can still be canceled free
 * of charge.
 */
class WaitTimeoutException extends VberException
{
    public function __construct(public readonly Task $task)
    {
        $where = $task->status === 'queued' && $task->queue_position !== null
            ? sprintf('queued (position %d)', $task->queue_position)
            : $task->status;
        parent::__construct(sprintf('task %s is still %s after the wait timeout', $task->id, $where));
    }
}
