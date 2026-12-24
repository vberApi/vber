<?php

declare(strict_types=1);

namespace Vber\Object;

/** A result file on disk (tasks->downloadAll()). */
final class SavedFile
{
    public function __construct(
        public readonly OutputFile $file,
        public readonly string $path,
        public readonly int $bytes,
        /** It was there already, complete, from an earlier call: nothing was downloaded. */
        public readonly bool $skipped,
    ) {
    }
}
