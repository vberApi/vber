<?php

declare(strict_types=1);

namespace Vber\Exception;

/** 504 timeout: the synchronous request timed out and was refunded. */
class GatewayTimeoutException extends ServerException
{
}
