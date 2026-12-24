<?php

declare(strict_types=1);

namespace Vber\Exception;

use Vber\Object\OutputFile;
use Vber\Object\SavedFile;

/**
 * tasks->downloadAll() could not save every file of a task. The others are complete on disk ($saved);
 * $failed holds each missing file with its exception. Call it again to fetch only those.
 */
class DownloadException extends VberException
{
    /**
     * @param list<SavedFile> $saved
     * @param list<array{file: OutputFile, error: VberException}> $failed
     */
    public function __construct(string $taskId, public readonly array $saved, public readonly array $failed)
    {
        $shown = array_map(static fn (array $f): string => $f['file']->filename . ': ' . $f['error']->getMessage(), array_slice($failed, 0, 3));
        if (count($failed) > 3) {
            $shown[] = 'and ' . (count($failed) - 3) . ' more';
        }
        parent::__construct(sprintf(
            '%d of %d files of task %s were not saved (%s); call again to fetch only what is missing',
            count($failed),
            count($saved) + count($failed),
            $taskId,
            implode('; ', $shown),
        ), 0, $failed[0]['error'] ?? null);
        $this->taskId = $taskId;
    }
}
