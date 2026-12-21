<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A catalogue entry with its prices.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read string $display_name
 * @property-read string|null $vendor
 * @property-read string $modality
 * @property-read string[] $task_types
 * @property-read string $mode
 * @property-read string $endpoint
 * @property-read string $status
 * @property-read string[] $tags
 * @property-read string $description
 * @property-read ApiObject $pricing
 * @property-read int $created_at
 */
final class Model extends ApiObject
{
}
