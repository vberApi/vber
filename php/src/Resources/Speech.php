<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\BinaryResponse;
use Vber\Object\Quote;

final class Speech extends Resource
{
    /**
     * Synthesises speech; the charge is $result->meta->cost (X-Cost).
     *
     * @param array<string, mixed> $params model, input, voice, response_format, speed, max_cost_estimate
     * @param array<string, mixed> $options
     */
    public function create(array $params, array $options = []): BinaryResponse
    {
        [$response, $meta] = $this->t->send('POST', '/v1/audio/speech', json: self::body($params), headers: ['Accept' => 'audio/*'], options: $options, stream: true);
        return new BinaryResponse($response->getBody(), $response->getHeaderLine('Content-Type') ?: null, $meta);
    }

    /**
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    public function quote(array $params, array $options = []): Quote
    {
        return $this->quoteAt('/v1/audio/speech', $params, $options);
    }
}
