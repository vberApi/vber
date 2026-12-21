<?php

declare(strict_types=1);

namespace Vber\Object;

/** Transport facts of a response, read from the platform headers. */
final class ResponseMeta
{
    /**
     * @param array{limit: int, remaining: int, reset: int}|null $rateLimit
     * @param array<string, string> $headers lower-case names
     * @param array{limit: int, remaining: int}|null $concurrency
     */
    public function __construct(
        public readonly int $status,
        /** X-Request-Id: quote it in support requests. */
        public readonly ?string $requestId,
        /** X-Cost: the final charge of a billable call, when sent. */
        public readonly ?string $cost,
        public readonly ?array $rateLimit,
        /** The Idempotency-Key the SDK sent (POST only). */
        public readonly ?string $idempotencyKey,
        public readonly array $headers,
        /**
         * X-Concurrency-* of a synchronous generation response: 'limit' of the concurrency pool the
         * request counted in, and 'remaining', how many more requests you can start now (the pool's
         * free slots once it was admitted, or fewer when the API key's own concurrency limit leaves
         * fewer); null when the pool is unlimited or the call is not one.
         */
        public readonly ?array $concurrency = null,
    ) {
    }
}
