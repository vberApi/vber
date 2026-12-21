<?php

declare(strict_types=1);

namespace Vber\Exception;

/** No response within the client timeout. */
class TimeoutException extends ConnectionException
{
}
