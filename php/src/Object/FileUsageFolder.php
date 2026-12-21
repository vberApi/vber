<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * What one folder of the asset library holds directly; path "" is the top level.
 *
 * @property-read string $path
 * @property-read int $files
 * @property-read int $bytes
 */
final class FileUsageFolder extends ApiObject
{
}
