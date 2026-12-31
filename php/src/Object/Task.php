<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A unified asynchronous task. cost is set once the task is terminal; cost_estimate, the
 * conservative estimate it was quoted (not a cap), stays beside it so the two can be compared, and
 * max_cost_estimate is the limit on the estimate it was created under (null when none was set): cost
 * follows the actual usage and can be above it. While queued (waiting for a
 * free concurrency slot), queue_position is its place in its pool's queue (1 = next to start); null
 * in every other status.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read string $model
 * @property-read string $status queued | processing | succeeded | failed | canceled
 * @property-read int|null $queue_position
 * @property-read int $progress
 * @property-read ApiObject|null $output
 * @property-read bool $output_expired true once the result files are gone (retention ended, or deleted): output has no URLs
 * @property-read TaskError|null $error
 * @property-read string|null $cost
 * @property-read string|null $cost_estimate
 * @property-read string|null $max_cost_estimate
 * @property-read string $currency
 * @property-read ApiObject|null $usage
 * @property-read int $created_at
 * @property-read int|null $queued_at when it began waiting in the queue; null when it started at once
 * @property-read int|null $started_at when it left the queue and started; null while queued and if it never started
 * @property-read int|null $completed_at
 * @property-read int $expires_at
 * @property-read ApiObject|null $metadata
 */
final class Task extends ApiObject
{
    protected const NESTED = ['error' => TaskError::class];

    public function isTerminal(): bool
    {
        return in_array($this->status, ['succeeded', 'failed', 'canceled'], true);
    }

    /**
     * Only a queued task (it has not started) can be canceled. The status can change between a read
     * and a cancel, so the cancel's answer is the authority.
     */
    public function isCancellable(): bool
    {
        return $this->status === 'queued';
    }

    /**
     * Every result file of output, each once, with what it is and the filename to save it under: the
     * main artefact first. The links stop working at expires_at at the latest; for an account whose
     * links are signed, retrieving the task again gives fresh ones.
     *
     * @return list<OutputFile>
     */
    public function outputFiles(): array
    {
        return OutputFile::of($this->toArray()['output'] ?? null);
    }

    /** @return list<string> the URL of every file of outputFiles(), in the same order */
    public function outputUrls(): array
    {
        return array_map(static fn (OutputFile $f): string => $f->url, $this->outputFiles());
    }
}
