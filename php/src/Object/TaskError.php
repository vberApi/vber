<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * The error stored on a failed task.
 *
 * @property-read string $type
 * @property-read string $code
 * @property-read string $message
 * @property-read string|null $param
 */
final class TaskError extends ApiObject
{
}
