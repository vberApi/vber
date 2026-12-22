<?php

declare(strict_types=1);

namespace Vber\Exception;

/** The request produced no response (DNS, TLS, reset), or the connection was lost while its body was read. */
class ConnectionException extends VberException
{
}
