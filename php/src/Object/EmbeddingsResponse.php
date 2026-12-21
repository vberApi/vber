<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * Embedding vectors and the charge (usage->cost).
 *
 * @property-read string $object
 * @property-read ApiObject[] $data
 * @property-read string $model
 * @property-read ApiObject $usage
 */
final class EmbeddingsResponse extends ApiObject
{
}
