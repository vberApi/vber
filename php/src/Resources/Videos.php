<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\BinaryResponse;
use Vber\Core\Multipart;
use Vber\Exception\NotFoundException;
use Vber\FileInput;
use Vber\Object\Quote;
use Vber\Object\Video;
use Vber\Object\VideoDeleted;
use Vber\Object\VideoList;
use Vber\Page;

/** OpenAI Videos-compatible endpoints; every video is a task (task_…). */
final class Videos extends Resource
{
    /**
     * `input_reference` may be a URL, a reference object (['file_id' => …]) or a FileInput (multipart).
     *
     * @param array<string, mixed> $params model, prompt, seconds, size, input_reference, webhook_url, metadata, max_cost_estimate
     * @param array<string, mixed> $options idempotency_key, max_retries, headers, wait
     */
    public function create(array $params, array $options = []): Video
    {
        $ref = $params['input_reference'] ?? null;
        if ($ref instanceof FileInput) {
            unset($params['input_reference']);
            [$body, $type] = Multipart::encode($params, ['input_reference' => [$ref]]);
            return $this->t->object(Video::class, ['method' => 'POST', 'path' => '/v1/videos', 'rawBody' => $body, 'contentType' => $type, 'options' => $options, 'headers' => self::prefer($options)]);
        }
        return $this->post('/v1/videos', Video::class, $params, $options);
    }

    /**
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    public function quote(array $params, array $options = []): Quote
    {
        return $this->quoteAt('/v1/videos', $params, $options);
    }

    /** @param array<string, mixed> $options */
    public function retrieve(string $id, array $options = []): Video
    {
        return $this->get('/v1/videos/' . self::id($id), Video::class, [], $options);
    }

    /**
     * @param array{after?: string, limit?: int, order?: string} $params
     * @param array<string, mixed> $options
     * @return Page<Video>
     */
    public function list(array $params = [], array $options = []): Page
    {
        $res = $this->get('/v1/videos', VideoList::class, $params, $options);
        /** @var list<Video> $data */
        $data = $res->data ?? [];
        return new Page($data, $res->has_more ? $res->last_id : null, fn (string $after) => $this->list(['after' => $after] + $params, $options), $res->meta());
    }

    /**
     * Deletes a finished video's files, or cancels one still queued (not charged). A video
     * that has started (in_progress) throws TaskNotCancellableException until it completes.
     *
     * @param array<string, mixed> $options
     */
    public function delete(string $id, array $options = []): VideoDeleted
    {
        return $this->t->object(VideoDeleted::class, ['method' => 'DELETE', 'path' => '/v1/videos/' . self::id($id), 'options' => $options]);
    }

    /**
     * The MP4 (or variant "thumbnail"). The SDK follows the redirect to the CDN itself, without the key.
     *
     * @param array<string, mixed> $options
     */
    public function downloadContent(string $id, ?string $variant = null, array $options = []): BinaryResponse
    {
        [$response] = $this->t->send('GET', '/v1/videos/' . self::id($id) . '/content', query: ['variant' => $variant !== 'video' ? $variant : null], options: $options, redirectOk: true);
        $location = $response->getHeaderLine('Location');
        if ($location === '') {
            throw new NotFoundException('expected a redirect to the video file', $response->getStatusCode());
        }
        if (parse_url($location, PHP_URL_SCHEME) === null) {
            $location = $this->t->baseUrl . '/' . ltrim($location, '/');
        }
        return Tasks::fetch($this->t, $location, $options);
    }
}
