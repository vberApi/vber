<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * One page of files.
 *
 * @property-read string $object
 * @property-read FileObject[] $data
 * @property-read string|null $next_cursor
 */
final class FileList extends ApiObject
{
    protected const NESTED = ['data' => [FileObject::class]];
}
