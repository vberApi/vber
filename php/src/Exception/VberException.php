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

    /**
     * The Idempotency-Key the failed request was sent under, on every exception of a POST (also in the
     * message when its result is not known: no answer, one that cannot be read, or still running).
     * Repeat the same call with this `idempotency_key` and nothing runs or is charged twice.
     */
    public ?string $idempotencyKey = null;

    /**
     * @internal
     * @param bool $unreadable a successful answer that cannot be read, or that ended early: the request ran
     */
    public function forKey(?string $key, bool $unreadable = false): static
    {
        $this->idempotencyKey = $key;
        $open = $unreadable || $this instanceof ConnectionException || ($this instanceof ApiException && $this->errorCode === 'request_in_progress');
        if ($key !== null && $open && !str_contains($this->message, $key)) {
            $this->message .= " (Idempotency-Key $key)";
        }
        return $this;
    }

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
