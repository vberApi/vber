<?php

declare(strict_types=1);

namespace Vber\Exception;

/**
 * An error answered by the API: the fixed `type` / `code` vocabulary of the platform error table,
 * a `message`, and the request id to quote to support.
 */
class ApiException extends VberException
{
    /**
     * @param array<string, string> $headers lower-case header names
     * @param array<string, mixed>|null $details concurrency_limit_exceeded / queue_full: the refusing pool (category, model, limit, in_use, queued, queue_limit), or only limit and in_use when the API key's own concurrency limit refused; spend_limit_exceeded: scope, spend_limit, remaining, resets_at; model_retired: retired_at, replacement
     */
    public function __construct(
        string $message,
        /** HTTP status; null for an error event inside a stream. */
        public readonly ?int $status = null,
        public readonly ?string $type = null,
        public readonly ?string $errorCode = null,
        public readonly ?string $param = null,
        public readonly ?string $requestId = null,
        /** Seconds from Retry-After (429, 503). */
        public readonly ?float $retryAfter = null,
        public readonly ?array $details = null,
        public readonly array $headers = [],
        public readonly mixed $body = null,
    ) {
        $where = trim(($status !== null ? $status . ' ' : '') . ($errorCode ?? ''));
        parent::__construct($where !== '' ? "$where: $message" : $message, $status ?? 0);
    }
}
