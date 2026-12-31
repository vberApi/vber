<?php

declare(strict_types=1);

namespace Vber\Exception;

/** 402 billing_error: insufficient balance, spend limit reached, estimate above max_cost_estimate, account restricted. */
class BillingException extends ApiException
{
}
