<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A file: a one-off input or a file of the asset library (purpose "library"). Once status is ready,
 * url (or the id itself) is accepted by URL input parameters. expires_at is null for a library
 * file, which is kept until it is deleted; folder, tags, sha256 and media are those of library files.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read string $filename
 * @property-read string $content_type
 * @property-read int $size
 * @property-read string $status
 * @property-read string|null $url
 * @property-read int $created_at
 * @property-read int|null $expires_at
 * @property-read string|null $purpose
 * @property-read string|null $folder
 * @property-read string[]|null $tags
 * @property-read string|null $sha256
 * @property-read FileMedia|null $media
 * @property-read ApiObject|null $upload
 */
final class FileObject extends ApiObject
{
    protected const NESTED = ['media' => FileMedia::class];
}
