<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\BinaryResponse;
use Vber\Exception\FileRejectedException;
use Vber\Exception\VberException;
use Vber\FileInput;
use Vber\Object\FileDeleted;
use Vber\Object\FileList;
use Vber\Object\FileObject;
use Vber\Object\FileUsage;
use Vber\Page;

/** Input files for URL parameters (reference images, audio, video), and the account's asset library. */
final class Files extends Resource
{
    /**
     * Registers a file and returns its pre-signed upload instructions (`upload`). With `purpose`
     * "library" (which needs `sha256`) a file the library already holds comes back as it is, without
     * `upload`: there is nothing to send.
     *
     * @param array{filename: string, content_type: string, size: int, sha256?: string, purpose?: string, folder?: string, tags?: list<string>} $params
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
     * Lists the asset library, newest first; iterate the page to walk every following page.
     * `folder` "" is the top level (omitted: every folder); `recursive` includes the folders below
     * `folder`; `q` keeps the files whose name contains the text.
     *
     * @param array{cursor?: string, limit?: int, folder?: string, recursive?: bool, type?: string, tag?: string, q?: string} $params
     * @param array<string, mixed> $options
     * @return Page<FileObject>
     */
    public function list(array $params = [], array $options = []): Page
    {
        // Built here because an empty `folder` is a value (the top level) and has to be sent.
        $query = [];
        foreach ($params as $name => $value) {
            if ($value !== null && ($value !== '' || $name === 'folder')) {
                $query[$name] = is_bool($value) ? ($value ? 'true' : 'false') : $value;
            }
        }
        $path = '/v1/files' . ($query === [] ? '' : '?' . http_build_query($query, '', '&', PHP_QUERY_RFC3986));
        $res = $this->get($path, FileList::class, [], $options);
        /** @var list<FileObject> $data */
        $data = $res->data ?? [];
        return new Page($data, $res->next_cursor, fn (string $c) => $this->list(['cursor' => $c] + $params, $options), $res->meta());
    }

    /**
     * Renames, moves (`folder`; "" is the top level) or re-tags (`tags`; [] clears them) a library
     * file. Only the members given are changed.
     *
     * @param array{filename?: string, folder?: string, tags?: list<string>} $params
     * @param array<string, mixed> $options
     */
    public function update(string $id, array $params, array $options = []): FileObject
    {
        if (isset($params['tags'])) {
            $params['tags'] = array_values($params['tags']);
        }
        return $this->t->object(FileObject::class, ['method' => 'PATCH', 'path' => '/v1/files/' . self::id($id), 'json' => (object) $params, 'options' => $options]);
    }

    /**
     * Deletes a file and its content at once.
     *
     * @param array<string, mixed> $options
     */
    public function delete(string $id, array $options = []): FileDeleted
    {
        return $this->t->object(FileDeleted::class, ['method' => 'DELETE', 'path' => '/v1/files/' . self::id($id), 'options' => $options]);
    }

    /**
     * What the asset library holds against what it may hold, with its folders, and whether the
     * account has opened it (enabled). While it is not open, min_paid is the total the account
     * must have paid before it can open it, paid what it has paid so far and eligible whether
     * enable() would succeed now.
     *
     * @param array<string, mixed> $options
     */
    public function usage(array $options = []): FileUsage
    {
        return $this->get('/v1/files/usage', FileUsage::class, [], $options);
    }

    /**
     * Opens the account's asset library; nothing can be added to it before. Done once per account
     * and free; opening an open library changes nothing. An account that has not paid min_paid in
     * total yet is refused with a BadRequestException (invalid_parameter) whose message names both
     * amounts. upload() never opens the library for you.
     *
     * @param array<string, mixed> $options
     */
    public function enable(array $options = []): FileUsage
    {
        return $this->t->object(FileUsage::class, ['method' => 'POST', 'path' => '/v1/files/enable', 'options' => $options]);
    }

    /**
     * The content of a library file. The SDK follows the redirect to the storage itself, without the key.
     *
     * @param array<string, mixed> $options
     */
    public function downloadContent(string $id, array $options = []): BinaryResponse
    {
        [$response] = $this->t->send('GET', '/v1/files/' . self::id($id) . '/content', options: $options, redirectOk: true);
        $location = $response->getHeaderLine('Location');
        if ($location === '') {
            throw new VberException('expected a redirect to the file, got HTTP ' . $response->getStatusCode());
        }
        if (parse_url($location, PHP_URL_SCHEME) === null) {
            $location = $this->t->baseUrl . '/' . ltrim($location, '/');
        }
        return Tasks::fetch($this->t, $location, $options);
    }

    /**
     * Registers the bytes (with their SHA-256), PUTs them to the pre-signed URL without the API key
     * and waits until the file is ready. Pass $file->url (or $file->id) to any URL input parameter.
     *
     * The options `purpose`, `folder` and `tags` go into the registration: with `purpose` "library"
     * the file is kept until it is deleted, and bytes the library already holds are not sent again
     * (that file is returned).
     *
     * @param array<string, mixed> $options purpose, folder, tags, idempotency_key, max_retries, headers
     */
    public function upload(FileInput $file, bool $waitReady = true, float $readyTimeout = 60, array $options = []): FileObject
    {
        $type = $file->contentType ?? FileInput::guess($file->filename);
        if ($type === null) {
            throw new VberException('files->upload needs a content type (FileInput contentType)');
        }
        $params = ['filename' => $file->filename, 'content_type' => $type, 'size' => strlen($file->contents), 'sha256' => hash('sha256', $file->contents)];
        foreach (['purpose', 'folder', 'tags'] as $k) {
            if (isset($options[$k])) {
                $params[$k] = $k === 'tags' ? array_values((array) $options[$k]) : $options[$k];
            }
            unset($options[$k]);
        }
        $created = $this->create($params, $options);
        $upload = $created->toArray()['upload'] ?? null;
        if (is_array($upload)) {
            // The HTTP stack sets the transport headers itself; a pre-signed upload must not override them.
            $headers = array_filter(
                (array) $upload['headers'],
                static fn ($name) => !in_array(strtolower((string) $name), ['host', 'content-length', 'connection', 'expect', 'upgrade', 'transfer-encoding'], true),
                ARRAY_FILTER_USE_KEY,
            );
            $this->t->send((string) $upload['method'], (string) $upload['url'], rawBody: $file->contents, headers: $headers, external: true);
        } elseif (($params['purpose'] ?? null) !== 'library') {
            throw new VberException('the file has no upload instructions');
        } elseif ($created->status === 'ready') {
            // The library already holds these bytes: there is nothing to send.
            return $created;
        }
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
