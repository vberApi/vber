<?php

declare(strict_types=1);

namespace Vber\Exception;

/** No response, or no more of its body, within the client timeout. */
class TimeoutException extends ConnectionException
{
}
