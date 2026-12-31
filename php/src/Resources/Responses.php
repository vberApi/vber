<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Object\Response;
use Vber\Object\Quote;
use Vber\Object\StreamEvent;
use Vber\Stream;

/** OpenAI Responses-compatible endpoint (stateless). */
final class Responses extends Resource
{
    /**
     * @param array<string, mixed> $params model, input, instructions, max_output_tokens, tools, max_cost_estimate, …
     * @param array<string, mixed> $options
     */
    public function create(array $params, array $options = []): Response
    {
        unset($params['stream']);
        return $this->post('/v1/responses', Response::class, $params, $options);
    }

    /**
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     * @return Stream<StreamEvent>
     */
    public function stream(array $params, array $options = []): Stream
    {
        return $this->streamAt('/v1/responses', StreamEvent::class, Stream::class, $params, $options);
    }

    /**
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    public function quote(array $params, array $options = []): Quote
    {
        return $this->quoteAt('/v1/responses', $params, $options);
    }
}
