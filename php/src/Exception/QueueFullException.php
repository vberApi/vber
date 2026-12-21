<?php

declare(strict_types=1);

namespace Vber\Exception;

/**
 * 429 queue_full: the task queue of the concurrency pool is full; nothing was created or charged.
 * details names the pool (category, model) with queued and queue_limit. Retry after retryAfter
 * seconds, or cancel queued tasks of that pool.
 */
class QueueFullException extends RateLimitException
{
}
