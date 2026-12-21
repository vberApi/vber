<?php

declare(strict_types=1);

namespace Vber\Exception;

/** 403 permission_error: account suspended, IP not allowed, key scope insufficient. */
class PermissionDeniedException extends ApiException
{
}
