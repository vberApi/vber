<?php

declare(strict_types=1);

namespace Vber\Exception;

/** A webhook signature is missing, malformed, stale or does not match. */
class WebhookVerificationException extends VberException
{
}
