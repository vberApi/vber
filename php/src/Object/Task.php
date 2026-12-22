<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A unified asynchronous task. cost is set once the task is terminal; cost_estimate, the
 * conservative estimate it was quoted (not a cap), stays beside it so the two can be compared, and
 * max_cost is the charge limit it runs under (null when none was set). While queued (waiting for a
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
 * @property-read string|null $max_cost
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

    /** @return list<string> every result URL of output, each once: the main artefact first, previews last */
    public function outputUrls(): array
    {
        $out = [];
        $walk = static function (mixed $v) use (&$walk, &$out): void {
            if (is_string($v)) {
                if (preg_match('#^https?://#i', $v) === 1) {
                    $out[] = $v;
                }
            } elseif (is_array($v) && array_is_list($v)) {
                foreach ($v as $x) {
                    $walk($x);
                }
            } elseif (is_array($v)) {
                $keys = array_keys($v);
                usort($keys, static function ($a, $b): int {
                    $ra = preg_match('/thumbnail|last_frame|preview|cover/', (string) $a);
                    $rb = preg_match('/thumbnail|last_frame|preview|cover/', (string) $b);
                    return $ra <=> $rb ?: strcmp((string) $a, (string) $b);
                });
                foreach ($keys as $k) {
                    $walk($v[$k]);
                }
            }
        };
        $walk($this->toArray()['output'] ?? null);
        return array_values(array_unique($out));
    }
}
