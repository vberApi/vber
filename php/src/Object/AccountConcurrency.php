<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * Concurrency limits by pool. A request to a model counts in the model's own pool when it is
 * listed in models, otherwise in its category's pool.
 *
 * @property-read string $spend_28d
 * @property-read int $window_days
 * @property-read int|null $downgrade_at when a pending tier downgrade takes effect (Unix seconds)
 * @property-read list<ConcurrencyPool> $categories one pool per category, always all five
 * @property-read list<ConcurrencyPool> $models models with a pool of their own
 */
final class AccountConcurrency extends ApiObject
{
    protected const NESTED = ['categories' => [ConcurrencyPool::class], 'models' => [ConcurrencyPool::class]];
}
