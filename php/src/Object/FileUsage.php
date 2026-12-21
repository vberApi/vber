<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * What the asset library holds (bytes_used, uploads still pending included) against what it may
 * hold (bytes_limit), with every folder that holds a file, and whether the account has opened its
 * library: files can be added only to an open one (Files::enable()). min_paid is the total the
 * account must have paid before it can open its library ("0.0000" = no condition), paid what it
 * has paid so far; both are decimal strings.
 *
 * @property-read string $object
 * @property-read int $bytes_used
 * @property-read int $bytes_limit
 * @property-read int $files
 * @property-read bool $enabled
 * @property-read ?int $enabled_at
 * @property-read string $min_paid
 * @property-read string $paid
 * @property-read bool $eligible
 * @property-read FileUsageFolder[] $folders
 */
final class FileUsage extends ApiObject
{
    protected const NESTED = ['folders' => [FileUsageFolder::class]];
}
