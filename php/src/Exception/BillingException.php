<?php

declare(strict_types=1);

namespace Vber\Exception;

/** 402 billing_error: insufficient balance, spend limit reached, max cost exceeded, account restricted. */
class BillingException extends ApiException
{
}
