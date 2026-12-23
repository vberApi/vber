<?php

declare(strict_types=1);

namespace Vber;

use Psr\Http\Message\ResponseInterface;
use Vber\Core\Errors;
use Vber\Core\Sse;
use Vber\Exception\ApiException;
use Vber\Object\ApiObject;
use Vber\Object\ResponseMeta;

/**
 * A streamed response: `foreach ($stream as $event)`. Each item is one parsed JSON event; an error
 * event is thrown as the matching ApiException (the tokens produced until then are still charged).
 *
 * @template T of ApiObject
 * @implements \IteratorAggregate<int, T>
 */
class Stream implements \IteratorAggregate
{
    private bool $consumed = false;

    /** @param class-string<T> $class */
    public function __construct(
        protected readonly ResponseInterface $response,
        protected readonly string $class,
        public readonly ResponseMeta $meta,
    ) {
    }

    /** The request id, X-Cost and rate-limit facts of the streamed response. */
    public function meta(): ResponseMeta
    {
        return $this->meta;
    }

    /** @return \Generator<int, T> */
    public function getIterator(): \Generator
    {
        if ($this->consumed) {
            throw new \LogicException('a Stream can be iterated only once');
        }
        $this->consumed = true;
        $body = $this->response->getBody();
        try {
            foreach (Sse::events($body) as $sse) {
                if ($sse['data'] === '[DONE]') {
                    return;
                }
                if ($sse['data'] === '') {
                    continue;
                }
                $payload = json_decode($sse['data'], true);
                if (!is_array($payload)) {
                    throw (new ApiException('malformed stream event: ' . substr($sse['data'], 0, 200)))->forKey($this->meta->idempotencyKey, unreadable: true);
                }
                $isError = $sse['event'] === 'error'
                    || (isset($payload['error']) && !isset($payload['object']) && (($payload['type'] ?? 'error') === 'error'));
                if ($isError) {
                    throw Errors::make(null, $payload, $this->meta->headers)->forKey($this->meta->idempotencyKey);
                }
                $item = ($this->class)::from($payload);
                $this->onItem($item);
                yield $item;
            }
        } finally {
            $body->close();
        }
    }

    /** @param T $item */
    protected function onItem(ApiObject $item): void
    {
    }

    /** Stops reading and closes the connection. */
    public function close(): void
    {
        $this->response->getBody()->close();
    }
}
