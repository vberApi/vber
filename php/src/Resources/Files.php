<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Exception\FileRejectedException;
use Vber\Exception\VberException;
use Vber\FileInput;
use Vber\Object\FileObject;

/** Input files for URL parameters (reference images, audio, video). */
final class Files extends Resource
{
    /**
     * Registers a file and returns its pre-signed upload instructions.
     *
     * @param array{filename: string, content_type: string, size: int, sha256?: string} $params
     * @param array<string, mixed> $options
     */
    public function create(array $params, array $options = []): FileObject
    {
        return $this->post('/v1/files', FileObject::class, $params, $options);
    }

    /** @param array<string, mixed> $options */
    public function retrieve(string $id, array $options = []): FileObject
    {
        return $this->get('/v1/files/' . self::id($id), FileObject::class, [], $options);
    }

    /**
     * Registers the bytes (with their SHA-256), PUTs them to the pre-signed URL without the API key
     * and waits until the file is ready. Pass $file->url to any URL input parameter.
     *
     * @param array<string, mixed> $options
     */
    public function upload(FileInput $file, bool $waitReady = true, float $readyTimeout = 60, array $options = []): FileObject
    {
        $type = $file->contentType ?? FileInput::guess($file->filename);
        if ($type === null) {
            throw new VberException('files->upload needs a content type (FileInput contentType)');
        }
        $created = $this->create(['filename' => $file->filename, 'content_type' => $type, 'size' => strlen($file->contents), 'sha256' => hash('sha256', $file->contents)], $options);
        $upload = $created->toArray()['upload'] ?? null;
        if (!is_array($upload)) {
            throw new VberException('the file has no upload instructions');
        }
        // The HTTP stack sets the transport headers itself; a pre-signed upload must not override them.
        $headers = array_filter(
            (array) $upload['headers'],
            static fn ($name) => !in_array(strtolower((string) $name), ['host', 'content-length', 'connection', 'expect', 'upgrade', 'transfer-encoding'], true),
            ARRAY_FILTER_USE_KEY,
        );
        $this->t->send((string) $upload['method'], (string) $upload['url'], rawBody: $file->contents, headers: $headers, external: true);
        if (!$waitReady) {
            return $created;
        }
        unset($options['idempotency_key']);
        $deadline = microtime(true) + $readyTimeout;
        $interval = 0.25;
        while (true) {
            $current = $this->retrieve($created->id, $options);
            if ($current->status === 'ready') {
                return $current;
            }
            if ($current->status === 'rejected') {
                throw new FileRejectedException("file {$current->id} was rejected by validation");
            }
            if (microtime(true) > $deadline) {
                throw new VberException("file {$current->id} is still {$current->status} after the wait");
            }
            $this->t->sleep($interval);
            $interval = min(2.0, $interval * 2);
        }
    }
}
