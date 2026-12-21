<?php

declare(strict_types=1);

namespace Vber\Exception;

/**
 * 409 conflict_error: the first request with this Idempotency-Key is still running
 * (request_in_progress, retried automatically), or the task can no longer be canceled.
 */
class ConflictException extends ApiException
{
}
