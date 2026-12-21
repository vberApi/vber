<?php

declare(strict_types=1);

namespace Vber\Exception;

/**
 * 402 max_cost_exceeded: the request's conservative estimate is above its max_cost. Nothing ran and
 * nothing was charged; raise max_cost or make the request smaller.
 */
class MaxCostExceededException extends BillingException
{
}
