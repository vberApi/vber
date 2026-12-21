<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * One SSE payload of a streamed completion; usage is set on the final chunk only.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read int $created
 * @property-read string $model
 * @property-read ApiObject[] $choices
 * @property-read ApiObject|null $usage
 */
final class ChatCompletionChunk extends ApiObject
{
}
