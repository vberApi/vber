<?php

declare(strict_types=1);

namespace Vber\Core;

use Psr\Http\Client\ClientExceptionInterface;
use Psr\Http\Client\ClientInterface;
use Psr\Http\Client\NetworkExceptionInterface;
use Psr\Http\Message\RequestFactoryInterface;
use Psr\Http\Message\ResponseInterface;
use Psr\Http\Message\StreamFactoryInterface;
use Vber\Exception\ApiException;
use Vber\Exception\ConnectionException;
use Vber\Exception\TimeoutException;
use Vber\Object\ResponseMeta;
use Vber\Version;

/**
 * Sends requests through any PSR-18 client: authentication, Idempotency-Key, retries with backoff
 * on connection errors, 409 request_in_progress, 429 and 503 (honouring Retry-After up to maxRetryDelay), error mapping.
 *
 * @internal
 */
final class Transport
{
    private const RETRY_STATUS = [409 => true, 429 => true, 503 => true];

    /** @param array<string, string> $defaultHeaders */
    public function __construct(
        private readonly ClientInterface $http,
        private readonly RequestFactoryInterface $requests,
        private readonly StreamFactoryInterface $streams,
        private readonly ?string $apiKey,
        public readonly string $baseUrl,
        private readonly int $maxRetries,
        private readonly float $maxRetryDelay,
        private readonly array $defaultHeaders,
        /** @var \Closure(float): void */
        private readonly \Closure $sleep,
    ) {
    }

    /**
     * @param array<string, scalar|null> $query
     * @param array<string, string> $headers
     * @param array{idempotency_key?: string, max_retries?: int, headers?: array<string, string>} $options
     * @return array{0: ResponseInterface, 1: ResponseMeta}
     */
    public function send(
        string $method,
        string $path,
        array $query = [],
        mixed $json = null,
        ?string $rawBody = null,
        ?string $contentType = null,
        array $headers = [],
        array $options = [],
        bool $external = false,
        bool $redirectOk = false,
    ): array {
        $url = $external ? $path : $this->baseUrl . $path;
        $q = array_filter($query, static fn ($v) => $v !== null && $v !== '');
        if ($q !== []) {
            $url .= '?' . http_build_query(array_map(static fn ($v) => is_bool($v) ? ($v ? 'true' : 'false') : $v, $q), '', '&', PHP_QUERY_RFC3986);
        }
        $h = ['User-Agent' => 'vber-sdk-php/' . Version::VERSION . ' (php/' . PHP_VERSION . ')'];
        $key = null;
        if (!$external) {
            $h['Accept'] = 'application/json';
            $h = array_merge($h, $this->defaultHeaders);
            if ($this->apiKey !== null) {
                $h['Authorization'] = 'Bearer ' . $this->apiKey;
            }
            if ($method === 'POST') {
                $key = $options['idempotency_key'] ?? 'sdk-' . self::uuid4();
                $h['Idempotency-Key'] = $key;
            }
        }
        $body = $rawBody;
        if ($json !== null) {
            $body = json_encode($json, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_PRESERVE_ZERO_FRACTION);
            $contentType = 'application/json';
        }
        if ($contentType !== null) {
            $h['Content-Type'] = $contentType;
        }
        $h = array_merge($h, $headers, $options['headers'] ?? []);
        $retries = $options['max_retries'] ?? $this->maxRetries;

        for ($attempt = 0; ; $attempt++) {
            $last = $attempt >= $retries;
            $request = $this->requests->createRequest($method, $url);
            foreach ($h as $name => $value) {
                $request = $request->withHeader($name, $value);
            }
            if ($body !== null) {
                $request = $request->withBody($this->streams->createStream($body));
            }
            try {
                $response = $this->http->sendRequest($request);
            } catch (ClientExceptionInterface $e) {
                $timeout = stripos($e->getMessage(), 'timeout') !== false || stripos($e->getMessage(), 'timed out') !== false;
                if (!$last && ($e instanceof NetworkExceptionInterface || $timeout)) {
                    ($this->sleep)(self::backoff($attempt));
                    continue;
                }
                $host = parse_url($url, PHP_URL_HOST);
                throw $timeout
                    ? new TimeoutException("no response from $host within the timeout: {$e->getMessage()}", 0, $e)
                    : new ConnectionException("connection to $host failed: {$e->getMessage()}", 0, $e);
            }
            $status = $response->getStatusCode();
            $meta = self::meta($response, $key);
            if (($status >= 200 && $status < 300) || ($redirectOk && $status >= 300 && $status < 400)) {
                return [$response, $meta];
            }
            $error = $external && self::origin($url) !== self::origin($this->baseUrl)
                ? Errors::download($response, self::shownHost($url), upload: $method !== 'GET')
                : Errors::fromResponse($response);
            if (!$last) {
                $delay = null;
                if ($external && $status >= 500) {
                    $delay = self::backoff($attempt);
                } elseif (!$external && self::retryable($error)) {
                    if ($error->retryAfter !== null) {
                        $delay = $error->retryAfter <= $this->maxRetryDelay ? $error->retryAfter : null;
                    } else {
                        $delay = self::backoff($attempt);
                    }
                }
                if ($delay !== null) {
                    ($this->sleep)($delay);
                    continue;
                }
            }
            throw $error;
        }
    }

    /**
     * JSON call decoded into an ApiObject subclass.
     *
     * @template T of \Vber\Object\ApiObject
     * @param class-string<T> $class
     * @param array<string, mixed> $args named arguments of send()
     * @return T
     */
    public function object(string $class, array $args): object
    {
        [$response, $meta] = $this->send(...$args);
        $text = (string) $response->getBody();
        try {
            $data = $text === '' ? [] : json_decode($text, true, 512, JSON_THROW_ON_ERROR);
        } catch (\JsonException $e) {
            throw new ApiException('invalid JSON in the response: ' . substr($text, 0, 200), $meta->status, requestId: $meta->requestId);
        }
        return $class::from(is_array($data) ? $data : [], $meta);
    }

    /** Waits (the injectable sleeper used for retries and polling). */
    public function sleep(float $seconds): void
    {
        ($this->sleep)($seconds);
    }

    public static function meta(ResponseInterface $response, ?string $key): ResponseMeta
    {
        $headers = [];
        foreach ($response->getHeaders() as $name => $values) {
            $headers[strtolower((string) $name)] = implode(', ', $values);
        }
        $limit = $headers['x-ratelimit-limit'] ?? null;
        $pool = $headers['x-concurrency-limit'] ?? null;
        return new ResponseMeta(
            $response->getStatusCode(),
            $headers['x-request-id'] ?? null,
            $headers['x-cost'] ?? null,
            $limit === null ? null : ['limit' => (int) $limit, 'remaining' => (int) ($headers['x-ratelimit-remaining'] ?? 0), 'reset' => (int) ($headers['x-ratelimit-reset'] ?? 0)],
            $key,
            $headers,
            $pool === null ? null : ['limit' => (int) $pool, 'remaining' => (int) ($headers['x-concurrency-remaining'] ?? 0)],
        );
    }

    /**
     * A retried status, except a 409 that is not request_in_progress (a task that can no longer be
     * canceled stays so) and a 429 concurrency_limit_exceeded whose limit is 0 (the model is not
     * available to the account, or the API key's own limit is 0; waiting does not change that).
     */
    public static function retryable(\Vber\Exception\ApiException $error): bool
    {
        if ($error->status === null || !isset(self::RETRY_STATUS[$error->status])) {
            return false;
        }
        if ($error->status === 409) {
            return $error->errorCode === null || $error->errorCode === 'request_in_progress';
        }
        return !($error->errorCode === 'concurrency_limit_exceeded' && ($error->details['limit'] ?? null) === 0);
    }

    /** Scheme, host (case-insensitive) and effective port: storage can share the API's host name on another port. */
    private static function origin(string $url): string
    {
        $scheme = strtolower((string) parse_url($url, PHP_URL_SCHEME));
        $port = parse_url($url, PHP_URL_PORT);
        $port = is_int($port) ? $port : self::defaultPort($scheme);
        return $scheme . '://' . strtolower((string) parse_url($url, PHP_URL_HOST)) . ':' . $port;
    }

    private static function defaultPort(string $scheme): int
    {
        return match (strtolower($scheme)) {
            'https' => 443,
            'http' => 80,
            default => 0,
        };
    }

    /**
     * The host named in a transfer error, the same in every SDK: the lowercased host name, plus
     * ":port" only when the port is not the scheme's default.
     */
    public static function shownHost(string $url): string
    {
        $host = strtolower((string) parse_url($url, PHP_URL_HOST));
        if (str_contains($host, ':') && !str_starts_with($host, '[')) {
            $host = "[$host]";
        }
        $port = parse_url($url, PHP_URL_PORT);
        return is_int($port) && $port !== self::defaultPort((string) parse_url($url, PHP_URL_SCHEME)) ? "$host:$port" : $host;
    }

    /** Resolves a redirect's Location against the URL that answered with it. */
    public static function resolve(string $base, string $location): string
    {
        $location = trim($location);
        if (preg_match('~^[a-z][a-z0-9+.-]*:~i', $location) === 1) {
            return $location;
        }
        $scheme = (string) parse_url($base, PHP_URL_SCHEME);
        if (str_starts_with($location, '//')) {
            return "$scheme:$location";
        }
        $authority = (string) parse_url($base, PHP_URL_HOST);
        $port = parse_url($base, PHP_URL_PORT);
        $origin = "$scheme://$authority" . (is_int($port) ? ":$port" : '');
        if (str_starts_with($location, '/')) {
            return $origin . $location;
        }
        $path = (string) parse_url($base, PHP_URL_PATH);
        if ($location === '' || $location[0] === '?') {
            return $origin . ($path === '' ? '/' : $path) . $location;
        }
        $dir = substr($path, 0, (int) strrpos($path, '/') + 1);
        return $origin . ($dir === '' ? '/' : $dir) . $location;
    }

    public static function backoff(int $attempt): float
    {
        return min(0.5 * 2 ** $attempt, 8.0) * (1 - mt_rand() / mt_getrandmax() * 0.25);
    }

    public static function uuid4(): string
    {
        $b = random_bytes(16);
        $b[6] = chr((ord($b[6]) & 0x0f) | 0x40);
        $b[8] = chr((ord($b[8]) & 0x3f) | 0x80);
        return vsprintf('%s%s-%s-%s-%s-%s%s%s', str_split(bin2hex($b), 4));
    }
}
