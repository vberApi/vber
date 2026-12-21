<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * Balance, available amount, every concurrency pool with what is in use and queued, and the calling
 * key's limits.
 *
 * @property-read string $object
 * @property-read string $id
 * @property-read string $status
 * @property-read string $balance
 * @property-read string $available
 * @property-read string $currency
 * @property-read AccountConcurrency $concurrency
 * @property-read ApiObject $limits
 * @property-read ApiObject $key
 */
final class Account extends ApiObject
{
    protected const NESTED = ['concurrency' => AccountConcurrency::class];
}
