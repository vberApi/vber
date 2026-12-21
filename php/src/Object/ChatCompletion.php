<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A synchronous chat completion; the charge is usage->cost.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read int $created
 * @property-read string $model
 * @property-read ApiObject[] $choices
 * @property-read ApiObject $usage
 * @property-read string|null $system_fingerprint
 */
final class ChatCompletion extends ApiObject
{
    /** Text of the first choice ('' when it only carries tool calls). */
    public function text(): string
    {
        return (string) ($this->choices[0]->message->content ?? '');
    }
}
