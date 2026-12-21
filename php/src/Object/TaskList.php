<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * One page of tasks.
 *
 * @property-read string $object
 * @property-read Task[] $data
 * @property-read string|null $next_cursor
 */
final class TaskList extends ApiObject
{
    protected const NESTED = ['data' => [Task::class]];
}
