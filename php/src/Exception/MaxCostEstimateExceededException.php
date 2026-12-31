<?php

declare(strict_types=1);

namespace Vber\Exception;

/**
 * 402 max_cost_estimate_exceeded: the request's conservative estimate is above its max_cost_estimate. Nothing ran and
 * nothing was charged; raise max_cost_estimate or make the request smaller.
 */
class MaxCostEstimateExceededException extends BillingException
{
}
