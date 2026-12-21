<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * An input file; url is accepted by URL input parameters once status is ready.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read string $filename
 * @property-read string $content_type
 * @property-read int $size
 * @property-read string $status
 * @property-read string|null $url
 * @property-read int $created_at
 * @property-read int $expires_at
 * @property-read ApiObject|null $upload
 */
final class FileObject extends ApiObject
{
}
