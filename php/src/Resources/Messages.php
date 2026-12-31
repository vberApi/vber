<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Object\Message;
use Vber\Object\Quote;
use Vber\Object\StreamEvent;
use Vber\Stream;

/** Anthropic Messages-compatible endpoint. */
final class Messages extends Resource
{
    /**
     * @param array<string, mixed> $params model, max_tokens, messages, system, tools, max_cost_estimate, …
     * @param array<string, mixed> $options
     */
    public function create(array $params, array $options = []): Message
    {
        unset($params['stream']);
        return $this->post('/v1/messages', Message::class, $params, $options);
    }

    /**
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     * @return Stream<StreamEvent>
     */
    public function stream(array $params, array $options = []): Stream
    {
        return $this->streamAt('/v1/messages', StreamEvent::class, Stream::class, $params, $options);
    }

    /**
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    public function quote(array $params, array $options = []): Quote
    {
        return $this->quoteAt('/v1/messages', $params, $options);
    }
}
