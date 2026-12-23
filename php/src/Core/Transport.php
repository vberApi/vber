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
    /**
     * How many seconds one call goes on repeating a request answered request_in_progress: the API's
     * own limit on a synchronous call, after which the first attempt has ended either way.
     */
    private const IN_PROGRESS_WAIT = 600.0;
    /** How many seconds the timeout of an attempt exceeds the Prefer: wait it carries. */
    private const WAIT_MARGIN = 15;
    /**
     * The longest Prefer: wait, in seconds, sent through a client of the caller whose timeout the
     * SDK does not know (and cannot raise): short enough for the 30 s many frameworks set.
     */
    public const CALLER_WAIT = 20;

    /**
     * @param array<string, string> $defaultHeaders
     * @param float|null $timeout the timeout of $http; null when it is not the SDK's own client
     * @param (\Closure(float): ClientInterface)|null $withTimeout builds the SDK's client with another timeout
     * @param float|null $clientTimeout the timeout of a client of the caller, as the caller declared
     *        it (0: none); null when unknown
     */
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
        private readonly ?float $timeout = null,
        private readonly ?\Closure $withTimeout = null,
        private readonly ?float $clientTimeout = null,
    ) {
    }

    /**
     * The body of a successful answer is read here, inside the retries, unless $stream (events,
     * audio) or $redirectOk (downloads) leaves it to the caller. With $until (a microtime) no attempt
     * lasts, and no retry starts, past that moment.
     *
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
        bool $stream = false,
        ?float $until = null,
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
        $h = $this->fitWait(array_merge($h, $headers, $options['headers'] ?? []));
        $retries = $options['max_retries'] ?? $this->maxRetries;
        $host = (string) parse_url($url, PHP_URL_HOST);
        $storage = $external && self::origin($url) !== self::origin($this->baseUrl);

        // How often, and for how long in all, the call has waited for its first attempt to finish.
        $busy = 0;
        $waited = 0.0;
        for ($attempt = 0; ; $attempt++) {
            $last = $attempt >= $retries;
            $pause = self::backoff($attempt);
            $request = $this->requests->createRequest($method, $url);
            foreach ($h as $name => $value) {
                $request = $request->withHeader($name, $value);
            }
            if ($body !== null) {
                $request = $request->withBody($this->streams->createStream($body));
            }
            try {
                $response = $this->clientFor($h['Prefer'] ?? '', $until)->sendRequest($request);
                $response = $response->withBody(new ResponseBody($response->getBody(), $host, $key));
                $status = $response->getStatusCode();
                $ok = ($status >= 200 && $status < 300) || ($redirectOk && $status >= 300 && $status < 400);
                // A storage error is judged by its status alone; its body is never read.
                if ($ok ? !$stream && !$redirectOk : !$storage) {
                    $response = $response->withBody($this->streams->createStream((string) $response->getBody()));
                }
            } catch (ConnectionException $e) {
                if (!$last && self::before($until, $pause)) {
                    ($this->sleep)($pause);
                    continue;
                }
                throw $e->forKey($key);
            } catch (ClientExceptionInterface $e) {
                $timeout = self::isTimeout($e);
                if (!$last && ($timeout || self::isNetwork($e)) && self::before($until, $pause)) {
                    ($this->sleep)($pause);
                    continue;
                }
                // The client's own message can name the whole (pre-signed) URL: only its reason is
                // kept, and the original stays on the previous exception.
                $reason = self::reason($e);
                $failure = $timeout
                    ? new TimeoutException("no response from $host within the timeout" . ($reason === '' ? '' : ": $reason"), 0, $e)
                    : new ConnectionException("connection to $host failed" . ($reason === '' ? '' : ": $reason"), 0, $e);
                throw $failure->forKey($key);
            }
            $meta = self::meta($response, $key);
            if ($ok) {
                return [$response, $meta];
            }
            $error = $storage
                ? Errors::download($response, self::shownHost($url), upload: $method !== 'GET')
                : Errors::fromResponse($response);
            $error->forKey($key);
            if ($key !== null && $retries > 0 && $status === 409 && $error->errorCode === 'request_in_progress') {
                // An earlier attempt is still running. Giving up here loses its result, and running the
                // call again under a new key pays for it twice: wait for it, outside the retry count.
                $told = (float) $error->retryAfter;
                $delay = $told > 0 ? $told : self::backoff($busy);
                if ($told > $this->maxRetryDelay || $waited + $delay > self::IN_PROGRESS_WAIT) {
                    throw $error;
                }
                ($this->sleep)($delay);
                $waited += $delay;
                $busy++;
                $attempt--;
                continue;
            }
            if (!$last) {
                $delay = null;
                if ($external && $status >= 500) {
                    $delay = $pause;
                } elseif (!$external && self::retryable($error)) {
                    if ($error->retryAfter !== null) {
                        $delay = $error->retryAfter <= $this->maxRetryDelay ? $error->retryAfter : null;
                    } else {
                        $delay = $pause;
                    }
                }
                if ($delay !== null && self::before($until, $delay)) {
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
            $error = new ApiException('invalid JSON in the response: ' . substr($text, 0, 200), $meta->status, requestId: $meta->requestId);
            throw $error->forKey($meta->idempotencyKey, unreadable: true);
        }
        return $class::from(is_array($data) ? $data : [], $meta);
    }

    /**
     * The client for one attempt: its timeout outlasts the wait a Prefer header asks for, and ends
     * at $until. A client of the caller is used as it is.
     */
    private function clientFor(string $prefer, ?float $until = null): ClientInterface
    {
        if ($this->withTimeout === null || $this->timeout === null) {
            return $this->http;
        }
        $timeout = $this->timeout;
        if (preg_match('/\bwait=(\d+)/', $prefer, $m) === 1) {
            $timeout = max($timeout, (float) $m[1] + self::WAIT_MARGIN);
        }
        if ($until !== null) {
            $timeout = min($timeout, max(0.001, $until - microtime(true)));
        }
        return $timeout === $this->timeout ? $this->http : ($this->withTimeout)($timeout);
    }

    /**
     * Lowers the wait of a Prefer header to what a client of the caller can outlast: its declared
     * timeout less WAIT_MARGIN seconds, or CALLER_WAIT when it is unknown. The SDK's own client is given a
     * longer timeout for that call instead (clientFor).
     *
     * @param array<string, string> $headers
     * @return array<string, string>
     */
    private function fitWait(array $headers): array
    {
        if ($this->withTimeout !== null && $this->timeout !== null) {
            return $headers;
        }
        $limit = match (true) {
            $this->clientTimeout === null => self::CALLER_WAIT,
            $this->clientTimeout <= 0 => PHP_INT_MAX,
            default => (int) floor($this->clientTimeout - self::WAIT_MARGIN),
        };
        foreach ($headers as $name => $value) {
            if (strcasecmp((string) $name, 'Prefer') !== 0 || preg_match('/\bwait=(\d+)/', $value, $m) !== 1 || (int) $m[1] <= $limit) {
                continue;
            }
            $value = $limit >= 1
                ? (string) preg_replace('/\bwait=\d+/', "wait=$limit", $value, 1)
                : trim((string) preg_replace('/\s*,?\s*\bwait=\d+\s*,?/', ',', $value), " ,");
            if ($value === '') {
                unset($headers[$name]);
            } else {
                $headers[$name] = $value;
            }
        }
        return $headers;
    }

    /** Whether something can still start after $delay seconds. */
    private static function before(?float $until, float $delay): bool
    {
        return $until === null || microtime(true) + $delay < $until;
    }

    /** Whether an HTTP client's exception reports a timeout (PSR-18 has no class for it). */
    public static function isTimeout(\Throwable $e): bool
    {
        $message = (string) preg_replace('~https?://\S+~i', '', $e->getMessage());
        return stripos($message, 'timeout') !== false || stripos($message, 'timed out') !== false;
    }

    /**
     * The message of an HTTP client's exception without any URL or query string in it (Guzzle
     * appends "for <url>", Symfony 'for "<url>"').
     */
    public static function reason(\Throwable $e): string
    {
        $m = (string) preg_replace('~\s*\(see\s+[a-z][a-z0-9+.-]*://[^)]*\)~i', '', $e->getMessage());
        $m = (string) preg_replace('~\s*\bfor\s+"?[a-z][a-z0-9+.-]*://\S*~i', '', $m);
        $m = (string) preg_replace('~"?[a-z][a-z0-9+.-]*://\S*~i', '', $m);
        $m = (string) preg_replace('~\?\S*~', '', $m);
        return trim($m, " \t\n\r.:");
    }

    /** A failed connection; Guzzle has no network exception for one lost after the headers, only curl's error. */
    private static function isNetwork(ClientExceptionInterface $e): bool
    {
        return $e instanceof NetworkExceptionInterface || preg_match('/\bcURL error \d+/', $e->getMessage()) === 1;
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
     * Whether polling a task goes on after this error: the connection, 408, 429 (unless its limit
     * is 0) and any 5xx say nothing about the task.
     */
    public static function transient(\Vber\Exception\VberException $error): bool
    {
        if (!$error instanceof ApiException) {
            return $error instanceof ConnectionException;
        }
        return $error->status === 408 || $error->status >= 500 || ($error->status === 429 && self::retryable($error));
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
