<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * The catalogue.
 *
 * @property-read string $object
 * @property-read Model[] $data
 */
final class ModelList extends ApiObject
{
    protected const NESTED = ['data' => [Model::class]];
}
