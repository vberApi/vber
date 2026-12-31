<?php

declare(strict_types=1);

namespace Vber\Core;

use Psr\Http\Message\ResponseInterface;
use Vber\Exception;

/**
 * Maps error bodies to typed exceptions: the platform envelope or the Anthropic one of
 * /v1/messages; the class follows the platform code, then the HTTP status.
 */
final class Errors
{
    /** @var array<string, class-string<Exception\ApiException>> */
    private const BY_CODE = [
        'invalid_parameter' => Exception\BadRequestException::class,
        'missing_parameter' => Exception\BadRequestException::class,
        'unsupported_parameter' => Exception\BadRequestException::class,
        'invalid_json' => Exception\BadRequestException::class,
        'invalid_api_key' => Exception\AuthenticationException::class,
        'revoked_api_key' => Exception\AuthenticationException::class,
        'insufficient_balance' => Exception\BillingException::class,
        'spend_limit_exceeded' => Exception\BillingException::class,
        'max_cost_estimate_exceeded' => Exception\MaxCostEstimateExceededException::class,
        'account_restricted' => Exception\BillingException::class,
        'account_suspended' => Exception\PermissionDeniedException::class,
        'ip_not_allowed' => Exception\PermissionDeniedException::class,
        'scope_not_allowed' => Exception\PermissionDeniedException::class,
        'model_not_found' => Exception\NotFoundException::class,
        'model_retired' => Exception\ModelRetiredException::class,
        'resource_not_found' => Exception\NotFoundException::class,
        'request_in_progress' => Exception\ConflictException::class,
        'task_not_cancellable' => Exception\TaskNotCancellableException::class,
        'idempotency_key_reused' => Exception\IdempotencyKeyReusedException::class,
        'content_rejected' => Exception\ContentRejectedException::class,
        'input_unprocessable' => Exception\InputUnprocessableException::class,
        'concurrency_limit_exceeded' => Exception\RateLimitException::class,
        'rate_limit_exceeded' => Exception\RateLimitException::class,
        'rejection_rate_exceeded' => Exception\RateLimitException::class,
        'queue_full' => Exception\QueueFullException::class,
        // Only ever the error code of a task that waited too long in the queue, never an HTTP error.
        'queue_timeout' => Exception\RateLimitException::class,
        'internal_error' => Exception\InternalServerException::class,
        'generation_failed' => Exception\GenerationFailedException::class,
        'service_unavailable' => Exception\ServiceUnavailableException::class,
        'timeout' => Exception\GatewayTimeoutException::class,
    ];

    /** @var array<int, class-string<Exception\ApiException>> */
    private const BY_STATUS = [
        400 => Exception\BadRequestException::class,
        401 => Exception\AuthenticationException::class,
        402 => Exception\BillingException::class,
        403 => Exception\PermissionDeniedException::class,
        404 => Exception\NotFoundException::class,
        409 => Exception\ConflictException::class,
        422 => Exception\UnprocessableEntityException::class,
        429 => Exception\RateLimitException::class,
        500 => Exception\InternalServerException::class,
        502 => Exception\GenerationFailedException::class,
        503 => Exception\ServiceUnavailableException::class,
        504 => Exception\GatewayTimeoutException::class,
    ];

    public static function fromResponse(ResponseInterface $response): Exception\ApiException
    {
        $text = (string) $response->getBody();
        $body = json_decode($text, true);
        $headers = [];
        foreach ($response->getHeaders() as $name => $values) {
            $headers[strtolower((string) $name)] = implode(', ', $values);
        }
        return self::make($response->getStatusCode(), is_array($body) ? $body : $text, $headers);
    }

    /**
     * A failed download from a CDN or storage host: classified by status only, and neither the
     * message nor the exception carries the body (a storage error names its bucket and key).
     */
    public static function download(ResponseInterface $response, string $host, bool $upload = false): Exception\ApiException
    {
        $status = $response->getStatusCode();
        $headers = [];
        foreach ($response->getHeaders() as $name => $values) {
            $headers[strtolower((string) $name)] = implode(', ', $values);
        }
        $class = self::BY_STATUS[$status] ?? Exception\ApiException::class;
        return new $class(
            $upload
                ? "could not upload the file: HTTP $status to $host"
                : "could not download the file: HTTP $status from $host",
            $status,
            retryAfter: self::retryAfter($headers['retry-after'] ?? null),
            headers: $headers,
        );
    }

    /** @param array<string, string> $headers lower-case names */
    public static function make(?int $status, mixed $body, array $headers = []): Exception\ApiException
    {
        $root = is_array($body) ? $body : [];
        $err = is_array($root['error'] ?? null) ? $root['error'] : [];
        $code = is_string($err['code'] ?? null) ? $err['code'] : null;
        $class = ($code !== null ? (self::BY_CODE[$code] ?? null) : null)
            ?? ($status !== null ? (self::BY_STATUS[$status] ?? null) : null)
            ?? Exception\ApiException::class;
        $message = $err['message'] ?? null;
        if (!is_string($message)) {
            $message = is_string($body) && $body !== '' ? substr($body, 0, 500) : ($status !== null ? "HTTP $status" : 'the stream ended with an error event');
        }
        return new $class(
            $message,
            $status,
            is_string($err['type'] ?? null) ? $err['type'] : null,
            $code,
            is_string($err['param'] ?? null) ? $err['param'] : null,
            $err['request_id'] ?? $root['request_id'] ?? $headers['x-request-id'] ?? null,
            self::retryAfter($headers['retry-after'] ?? null),
            is_array($err['details'] ?? null) ? $err['details'] : null,
            $headers,
            $body,
        );
    }

    public static function retryAfter(?string $value): ?float
    {
        if ($value === null || $value === '') {
            return null;
        }
        if (is_numeric($value)) {
            return max(0.0, (float) $value);
        }
        $at = strtotime($value);
        return $at === false ? null : max(0.0, (float) ($at - time()));
    }
}
