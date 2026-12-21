<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A verified webhook delivery; data is the task snapshot for task.* events.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read string $type
 * @property-read int $created_at
 * @property-read ApiObject $data
 */
final class WebhookEvent extends ApiObject
{
    /** The task snapshot of a task.* event. */
    public function task(): Task
    {
        return Task::from((array) ($this->toArray()['data'] ?? []));
    }
}
