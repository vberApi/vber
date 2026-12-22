<?php

declare(strict_types=1);

namespace Vber\Exception;

/** Base class of every exception thrown by this SDK. */
class VberException extends \RuntimeException
{
    /**
     * The task the call was waiting for: set on every exception that tasks->run() and tasks->wait()
     * throw once the task exists. The task carries on: wait for it again instead of creating another.
     */
    public ?string $taskId = null;

    /** @internal */
    public function forTask(string $id): static
    {
        $this->taskId = $id;
        if (!str_contains($this->message, $id)) {
            $this->message .= " (task $id)";
        }
        return $this;
    }
}
