<?php

declare(strict_types=1);

namespace Vber\Exception;

use Vber\Object\Task;

/**
 * tasks->wait() / tasks->run() gave up before the task was terminal. The task carries on (running,
 * or waiting in its queue); $task is the last state seen (only its id when no poll was answered). A queued task can still be canceled free
 * of charge.
 */
class WaitTimeoutException extends VberException
{
    public function __construct(public readonly Task $task)
    {
        $where = $task->status === 'queued' && $task->queue_position !== null
            ? sprintf('queued (position %d)', $task->queue_position)
            : $task->status;
        parent::__construct($where !== null
            ? sprintf('task %s is still %s after the wait timeout', $task->id, $where)
            : sprintf('no state of task %s was received within the wait timeout', $task->id));
        $this->taskId = $task->id;
    }
}
