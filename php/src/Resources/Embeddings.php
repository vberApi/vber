<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Object\EmbeddingsResponse;
use Vber\Object\Quote;

final class Embeddings extends Resource
{
    /**
     * @param array<string, mixed> $params model, input, encoding_format, dimensions, user, max_cost_estimate
     * @param array<string, mixed> $options
     */
    public function create(array $params, array $options = []): EmbeddingsResponse
    {
        return $this->post('/v1/embeddings', EmbeddingsResponse::class, $params, $options);
    }

    /**
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    public function quote(array $params, array $options = []): Quote
    {
        return $this->quoteAt('/v1/embeddings', $params, $options);
    }
}
