<?php

declare(strict_types=1);

namespace Vber\Exception;

/** 503 service_unavailable: retry after retryAfter seconds. */
class ServiceUnavailableException extends ServerException
{
}
