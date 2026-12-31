<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\BinaryResponse;
use Vber\Core\Transport;
use Vber\Exception\ApiException;
use Vber\Exception\DownloadException;
use Vber\Exception\TaskFailedException;
use Vber\Exception\VberException;
use Vber\Exception\WaitTimeoutException;
use Vber\Object\OutputFile;
use Vber\Object\Quote;
use Vber\Object\SavedFile;
use Vber\Object\Task;
use Vber\Object\TaskList;
use Vber\Page;

/** Unified asynchronous tasks (video and long-running image or audio models). */
final class Tasks extends Resource
{
    /** The longest pause, in seconds, after a poll that failed. */
    private const MAX_ERROR_DELAY = 30.0;

    /**
     * How long polling goes on without a good answer, in seconds.
     *
     * @internal changed by tests only
     */
    public float $pollGrace = 300.0;

    /**
     * Creates a task. It starts at once when its concurrency pool has a free slot; otherwise it is
     * accepted as queued with a queue_position and starts in order. A full queue throws
     * QueueFullException (nothing created or charged). Option `wait` (seconds, ≤ 60) sends
     * Prefer: wait=N: the call returns as soon as the task finishes, or its current state after N
     * seconds.
     *
     * @param array<string, mixed> $params model, input, webhook_url, metadata, user, max_cost_estimate
     * @param array<string, mixed> $options idempotency_key, max_retries, headers, wait
     */
    public function create(array $params, array $options = []): Task
    {
        unset($params['dry_run']);
        return $this->post('/v1/tasks', Task::class, $params, $options);
    }

    /**
     * The amount that would be authorized (dry_run); nothing runs or is charged.
     *
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    public function quote(array $params, array $options = []): Quote
    {
        return $this->quoteAt('/v1/tasks', $params, $options);
    }

    /** @param array<string, mixed> $options */
    public function retrieve(string $id, array $options = []): Task
    {
        return $this->get('/v1/tasks/' . self::id($id), Task::class, [], $options);
    }

    /**
     * Newest first; iterate the page to walk every following page.
     *
     * @param array{limit?: int, cursor?: string, status?: string, model?: string, created_after?: int, created_before?: int} $params
     * @param array<string, mixed> $options
     * @return Page<Task>
     */
    public function list(array $params = [], array $options = []): Page
    {
        $res = $this->get('/v1/tasks', TaskList::class, $params, $options);
        /** @var list<Task> $data */
        $data = $res->data ?? [];
        return new Page($data, $res->next_cursor, fn (string $c) => $this->list(['cursor' => $c] + $params, $options), $res->meta());
    }

    /**
     * Cancels a task that is still queued: it never starts, its authorized amount is released in full
     * and nothing is charged; returns the canceled task (also when it was canceled already). A task
     * that has started (processing) or finished throws TaskNotCancellableException and is not
     * affected.
     *
     * @param array<string, mixed> $options
     */
    public function cancel(string $id, array $options = []): Task
    {
        return $this->t->object(Task::class, ['method' => 'POST', 'path' => '/v1/tasks/' . self::id($id) . '/cancel', 'options' => $options]);
    }

    /**
     * Polls until the task is terminal (succeeded, failed or canceled) and returns it. A queued task
     * is waited for like a running one; on_update is called with every state seen (show its
     * queue_position). After max_wait it throws WaitTimeoutException and the task carries on (cancel
     * it if it is no longer wanted: free while queued). A poll that fails transiently does not end
     * the wait; after 5 minutes without an answer its exception is thrown. Every exception carries
     * the task's id in taskId.
     *
     * @param array{max_wait?: float, poll_interval?: float, max_poll_interval?: float, on_update?: callable(Task): mixed} $wait seconds (600, 1, 10)
     * @param array<string, mixed> $options
     */
    public function wait(string|Task $task, array $wait = [], array $options = []): Task
    {
        $deadline = microtime(true) + (float) ($wait['max_wait'] ?? 600);
        return $this->poll($task, $wait, $deadline, $options);
    }

    /**
     * Creates the task and returns it once succeeded (Prefer: wait, then polling; on_update sees
     * every state, a queued one with its queue_position). Throws TaskFailedException for failed /
     * canceled (errorCode queue_timeout when it never started: not charged) and
     * WaitTimeoutException after max_wait, leaving the task running or queued. Once the task exists,
     * every exception carries its id in taskId: wait($e->taskId) resumes without paying twice.
     *
     * @param array<string, mixed> $params
     * @param array{max_wait?: float, poll_interval?: float, max_poll_interval?: float, on_update?: callable(Task): mixed} $wait
     * @param array<string, mixed> $options
     */
    public function run(array $params, array $wait = [], array $options = []): Task
    {
        $maxWait = (float) ($wait['max_wait'] ?? 600);
        $deadline = microtime(true) + $maxWait;
        $task = $this->create($params, ['wait' => max(1, min(60, (int) $maxWait))] + $options);
        unset($options['idempotency_key']);
        $task = $this->poll($task, $wait, $deadline, $options);
        if ($task->status !== 'succeeded') {
            throw new TaskFailedException($task);
        }
        return $task;
    }

    /**
     * Polls $task, or the task with that id. A poll that fails transiently does not end the wait
     * until pollGrace seconds have passed without a good answer; every exception names the task. A
     * poll that stalls is cut where the wait ends, but gets at least a thirtieth of pollGrace (10 s).
     *
     * @param array{max_wait?: float, poll_interval?: float, max_poll_interval?: float, on_update?: callable(Task): mixed} $wait
     * @param array<string, mixed> $options
     */
    private function poll(string|Task $task, array $wait, float $deadline, array $options): Task
    {
        $interval = max(0.05, (float) ($wait['poll_interval'] ?? 1));
        $max = max($interval, (float) ($wait['max_poll_interval'] ?? 10));
        $onUpdate = $wait['on_update'] ?? null;
        unset($options['wait']);
        $id = is_string($task) ? $task : $task->id;
        $state = is_string($task) ? null : $task;
        $error = null;
        $answered = microtime(true);
        if ($state !== null && $onUpdate !== null) {
            $onUpdate($state);
        }
        while ($state === null || !$state->isTerminal()) {
            if ($state !== null || $error !== null) {
                $left = $deadline - microtime(true);
                if ($left <= 0) {
                    throw new WaitTimeoutException($state ?? Task::from(['id' => $id]));
                }
                $delay = $interval;
                if ($error !== null) {
                    $asked = $error instanceof ApiException ? (float) $error->retryAfter : 0.0;
                    $delay = min(max($interval, $asked), self::MAX_ERROR_DELAY, max(0.0, $answered + $this->pollGrace - microtime(true)));
                }
                $this->t->sleep(min($delay, $left));
                $interval = min($max, $interval * 1.5);
            }
            try {
                $until = max(min($deadline, $answered + $this->pollGrace), microtime(true) + $this->pollGrace / 30);
                $state = $this->t->object(Task::class, ['method' => 'GET', 'path' => '/v1/tasks/' . self::id($id), 'options' => $options, 'until' => $until]);
            } catch (VberException $e) {
                $error = $e->forTask($id);
                if (!Transport::transient($e) || microtime(true) - $answered >= $this->pollGrace) {
                    throw $error;
                }
                continue;
            }
            $error = null;
            $answered = microtime(true);
            if ($onUpdate !== null) {
                $onUpdate($state);
            }
        }
        return $state;
    }

    /**
     * A result file of a succeeded task ($index into $task->outputFiles()); the API key is never
     * sent to the CDN.
     *
     * @param array<string, mixed> $options
     */
    public function download(string|Task $task, int $index = 0, array $options = []): BinaryResponse
    {
        $t = is_string($task) ? $this->retrieve($task, $options) : $task;
        if ($t->status !== 'succeeded') {
            throw new VberException(sprintf('task %s is %s; only succeeded tasks have results', $t->id, $t->status));
        }
        $url = $t->outputUrls()[$index] ?? null;
        if ($url === null) {
            throw new VberException(sprintf('task %s has no result file at index %d', $t->id, $index));
        }
        return self::fetch($this->t, $url, $options);
    }

    /**
     * Streams a result file to $path; returns the bytes written.
     *
     * @param array<string, mixed> $options
     */
    public function downloadTo(string|Task $task, string $path, int $index = 0, array $options = []): int
    {
        return $this->download($task, $index, $options)->saveTo($path);
    }

    /**
     * Streams every result file of a succeeded task into $directory/<task id>/, under the names of
     * $task->outputFiles(). A file already there is kept, so a second call fetches only what is
     * missing; a link that has expired is renewed. Throws DownloadException when a file could not be
     * saved: the others are kept.
     *
     * @param array<string, mixed> $options
     * @return list<SavedFile>
     */
    public function downloadAll(string|Task $task, string $directory, array $options = []): array
    {
        $t = is_string($task) ? $this->retrieve($task, $options) : $task;
        if ($t->status !== 'succeeded') {
            throw new VberException(sprintf('task %s is %s; only succeeded tasks have results', $t->id, $t->status));
        }
        $files = $t->outputFiles();
        if ($files === []) {
            throw new VberException(sprintf('task %s has no result files%s', $t->id, $t->output_expired ? ': they have expired' : ''));
        }
        if (preg_match('/^[A-Za-z0-9_-]+$/D', (string) $t->id) !== 1) {
            throw new VberException('not a task id: ' . $t->id);
        }
        $folder = rtrim($directory, '/\\') . DIRECTORY_SEPARATOR . $t->id;
        if (!is_dir($folder) && !@mkdir($folder, 0777, true) && !is_dir($folder)) {
            throw new VberException("cannot create $folder");
        }
        $saved = $failed = [];
        $renewable = true;
        foreach (array_keys($files) as $i) {
            try {
                try {
                    $saved[] = $this->saveFile($files[$i], $folder, $options);
                } catch (ApiException $e) {
                    if (!$renewable || !in_array($e->status, [403, 404, 410], true)) {
                        throw $e;
                    }
                    // A signed link lives shorter than its file: reading the task again gives a new one.
                    $old = $files[$i]->url;
                    try {
                        $fresh = array_column($this->retrieve($t->id, $options)->outputFiles(), null, 'filename');
                    } catch (VberException) {
                        $fresh = [];
                    }
                    $files = array_map(static fn (OutputFile $f): OutputFile => $fresh[$f->filename] ?? $f, $files);
                    $renewable = $files[$i]->url !== $old;
                    if (!$renewable) {
                        throw $e;
                    }
                    $saved[] = $this->saveFile($files[$i], $folder, $options);
                }
            } catch (VberException $e) {
                $failed[] = ['file' => $files[$i], 'error' => $e];
            }
        }
        if ($failed !== []) {
            throw new DownloadException($t->id, $saved, $failed);
        }
        return $saved;
    }

    /** @param array<string, mixed> $options */
    private function saveFile(OutputFile $file, string $folder, array $options): SavedFile
    {
        $path = $folder . DIRECTORY_SEPARATOR . $file->filename;
        clearstatcache();
        if (is_file($path)) {
            return new SavedFile($file, $path, (int) filesize($path), true);
        }
        $response = self::fetch($this->t, $file->url, $options);
        if ($file->format === null) {
            $path .= OutputFile::extensionOfType($response->contentType);
            if (is_file($path)) {
                $response->body->close();
                return new SavedFile($file, $path, (int) filesize($path), true);
            }
        }
        return new SavedFile($file, $path, $response->saveTo($path), false);
    }

    /** The most redirects a result download follows. */
    public const MAX_REDIRECTS = 5;

    /**
     * Fetches a result file without the API key or default headers, following its redirects (at
     * most MAX_REDIRECTS, never from https to http); a failure is judged on the URL that answered.
     *
     * @internal
     * @param array<string, mixed> $options
     */
    public static function fetch(\Vber\Core\Transport $t, string $url, array $options): BinaryResponse
    {
        for ($hop = 0; ; $hop++) {
            $scheme = strtolower((string) parse_url($url, PHP_URL_SCHEME));
            if (!in_array($scheme, ['http', 'https'], true)) {
                throw new VberException("refusing to download $url");
            }
            [$response, $meta] = $t->send('GET', $url, options: array_intersect_key($options, ['max_retries' => true]), external: true, redirectOk: true);
            $status = $response->getStatusCode();
            if ($status < 300 || $status >= 400) {
                return new BinaryResponse($response->getBody(), $response->getHeaderLine('Content-Type') ?: null, $meta);
            }
            $location = $response->getHeaderLine('Location');
            if ($location === '') {
                throw \Vber\Core\Errors::download($response, \Vber\Core\Transport::shownHost($url));
            }
            if ($hop >= self::MAX_REDIRECTS) {
                throw new VberException('too many redirects downloading the file from ' . \Vber\Core\Transport::shownHost($url));
            }
            $next = \Vber\Core\Transport::resolve($url, $location);
            if ($scheme === 'https' && strtolower((string) parse_url($next, PHP_URL_SCHEME)) === 'http') {
                throw new VberException('refusing a redirect from https to http downloading the file from ' . \Vber\Core\Transport::shownHost($url));
            }
            $url = $next;
        }
    }
}
