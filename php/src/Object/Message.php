<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * An Anthropic Messages-compatible response.
 *
 * @property-read string $id
 * @property-read string $type
 * @property-read string $role
 * @property-read string $model
 * @property-read ApiObject[] $content
 * @property-read string|null $stop_reason
 * @property-read string|null $stop_sequence
 * @property-read ApiObject $usage
 */
final class Message extends ApiObject
{
    /** The text blocks joined. */
    public function text(): string
    {
        $out = '';
        foreach ($this->toArray()['content'] ?? [] as $block) {
            if (($block['type'] ?? null) === 'text') {
                $out .= (string) ($block['text'] ?? '');
            }
        }
        return $out;
    }
}
