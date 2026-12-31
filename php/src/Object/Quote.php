<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * Returned by every quote() (dry_run). Nothing runs and nothing is charged.
 *
 * `cost_estimate` is a conservative estimate sized from the request, not a cap: the final charge
 * follows the actual usage (`charge_basis` "actual_usage"), is usually lower, and can be higher when
 * the model used more than estimated, whether or not the call sets `max_cost_estimate`: that limit checks
 * the estimate only.
 *
 * @property-read string $object
 * @property-read string $cost_estimate
 * @property-read string $currency
 * @property-read string $charge_basis
 * @property-read string|null $max_cost_estimate The request's max_cost_estimate; null when none was set.
 */
final class Quote extends ApiObject
{
}
