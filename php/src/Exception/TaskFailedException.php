<?php

declare(strict_types=1);

namespace Vber\Exception;

use Vber\Object\Task;

/**
 * tasks->run() ended failed or canceled; any charge is on $task->cost. errorCode is the task's
 * error code, e.g. queue_timeout for a task that never started (not charged).
 */
class TaskFailedException extends VberException
{
    public readonly ?string $errorCode;
    public readonly ?string $type;
    public readonly ?string $param;

    public function __construct(public readonly Task $task)
    {
        $err = $task->error;
        $this->errorCode = $err?->code;
        $this->type = $err?->type;
        $this->param = $err?->param;
        parent::__construct($err !== null
            ? sprintf('task %s %s: %s: %s', $task->id, $task->status, $err->code, $err->message)
            : sprintf('task %s %s', $task->id, $task->status));
        $this->taskId = $task->id;
    }
}
