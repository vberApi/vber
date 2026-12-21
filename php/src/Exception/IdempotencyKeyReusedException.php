<?php

declare(strict_types=1);

namespace Vber\Exception;

/** 422 idempotency_key_reused: the key was used with a different body. */
class IdempotencyKeyReusedException extends UnprocessableEntityException
{
}
