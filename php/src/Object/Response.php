<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * An OpenAI Responses-compatible response.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read int $created_at
 * @property-read string $status
 * @property-read string $model
 * @property-read ApiObject[] $output
 * @property-read ApiObject|null $usage
 * @property-read ApiObject|null $error
 */
final class Response extends ApiObject
{
    /** The output_text parts of the message items joined. */
    public function outputText(): string
    {
        $out = '';
        foreach ($this->toArray()['output'] ?? [] as $item) {
            if (($item['type'] ?? null) !== 'message') {
                continue;
            }
            foreach ($item['content'] ?? [] as $part) {
                if (($part['type'] ?? null) === 'output_text') {
                    $out .= (string) ($part['text'] ?? '');
                }
            }
        }
        return $out;
    }
}
