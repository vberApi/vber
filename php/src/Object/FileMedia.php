<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * What was measured from a file's content; members that do not apply to the media type are null.
 *
 * @property-read int|null $width
 * @property-read int|null $height
 * @property-read float|null $duration_seconds
 * @property-read float|null $fps
 */
final class FileMedia extends ApiObject
{
}
