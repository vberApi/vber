<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\ChatCompletionStream;
use Vber\Object\ChatCompletion;
use Vber\Object\ChatCompletionChunk;
use Vber\Object\Quote;

/** /v1/chat/completions. Options: idempotency_key, max_retries, headers. */
final class ChatCompletions extends Resource
{
    /**
     * @param array<string, mixed> $params model, messages, max_tokens, temperature, tools, max_cost_estimate, … (model parameters pass through)
     * @param array<string, mixed> $options
     */
    public function create(array $params, array $options = []): ChatCompletion
    {
        unset($params['stream']);
        return $this->post('/v1/chat/completions', ChatCompletion::class, $params, $options);
    }

    /**
     * Streams the completion; finalCompletion() joins it and $stream->usage holds the cost.
     *
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    public function stream(array $params, array $options = []): ChatCompletionStream
    {
        /** @var ChatCompletionStream */
        return $this->streamAt('/v1/chat/completions', ChatCompletionChunk::class, ChatCompletionStream::class, $params, $options);
    }

    /**
     * Prices the request (dry_run) without running or charging it.
     *
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    public function quote(array $params, array $options = []): Quote
    {
        return $this->quoteAt('/v1/chat/completions', $params, $options);
    }
}
