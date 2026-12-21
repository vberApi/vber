<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * One concurrency pool of the account: a category's shared pool (model absent) or a model's own
 * pool. limit null means unlimited, 0 that the pool's models are not available.
 *
 * @property-read string|null $model set on a model's own pool
 * @property-read string $category text | image | video | audio | embedding
 * @property-read int|null $limit
 * @property-read int $in_use synchronous requests in progress plus started, unfinished tasks
 * @property-read int $queued tasks waiting for a free slot
 * @property-read ApiObject|null $next_tier min_spend, concurrency, remaining; null when the limit does not depend on spend or is at its top tier
 * @property-read int|null $downgrade_to the limit once the pending downgrade (downgrade_at) takes effect
 */
final class ConcurrencyPool extends ApiObject
{
}
