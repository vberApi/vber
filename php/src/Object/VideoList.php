<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * One page of videos.
 *
 * @property-read string $object
 * @property-read Video[] $data
 * @property-read string|null $first_id
 * @property-read string|null $last_id
 * @property-read bool $has_more
 */
final class VideoList extends ApiObject
{
    protected const NESTED = ['data' => [Video::class]];
}
