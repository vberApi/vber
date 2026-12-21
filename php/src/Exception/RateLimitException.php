<?php

declare(strict_types=1);

namespace Vber\Exception;

/**
 * 429 rate_limit_error: the concurrency pool of a synchronous request is full (or its limit is 0:
 * the model is not available to this account), or the API key's own concurrency limit is reached
 * (details then names no pool); abuse-protection rate, too many rejections.
 */
class RateLimitException extends ApiException
{
}
