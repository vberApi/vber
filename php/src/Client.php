<?php

declare(strict_types=1);

namespace Vber;

use Http\Discovery\Psr17FactoryDiscovery;
use Http\Discovery\Psr18ClientDiscovery;
use Psr\Http\Client\ClientInterface;
use Psr\Http\Message\RequestFactoryInterface;
use Psr\Http\Message\StreamFactoryInterface;
use Vber\Core\Transport;
use Vber\Exception\VberException;

/**
 * The vber.ai API client.
 *
 *     $client = new Vber\Client();               // VBER_API_KEY from the environment
 *     $task = $client->tasks->run(['model' => 'seedance-2-5', 'input' => ['prompt' => 'A red fox']]);
 *     $client->tasks->downloadTo($task, 'fox.mp4');
 *
 * Options: api_key (default VBER_API_KEY; null for anonymous catalogue calls), base_url (default
 * VBER_BASE_URL, then the production API), timeout (seconds, for the default transport, 600),
 * max_retries (2), max_retry_delay (seconds, 60), default_headers, http_client (any PSR-18 client),
 * http_client_timeout (seconds, the timeout of that client, 0 for none: without it a Prefer: wait
 * through that client asks for at most 20 s), request_factory / stream_factory (PSR-17),
 * webhook_secret (default VBER_WEBHOOK_SECRET).
 */
final class Client
{
    public const DEFAULT_BASE_URL = 'https://api.vber.ai';

    public readonly Resources\Models $models;
    public readonly Resources\Chat $chat;
    public readonly Resources\Embeddings $embeddings;
    public readonly Resources\Images $images;
    public readonly Resources\Audio $audio;
    public readonly Resources\Tasks $tasks;
    public readonly Resources\Videos $videos;
    public readonly Resources\Files $files;
    public readonly Resources\Account $account;
    public readonly Resources\Messages $messages;
    public readonly Resources\Responses $responses;
    public readonly Webhooks $webhooks;
    public readonly string $baseUrl;

    /** @param array<string, mixed> $options */
    public function __construct(array $options = [])
    {
        if (array_key_exists('api_key', $options)) {
            $apiKey = $options['api_key'];
        } else {
            $apiKey = getenv('VBER_API_KEY') ?: null;
            if ($apiKey === null) {
                throw new VberException('Missing API key: pass api_key or set VBER_API_KEY (api_key => null for anonymous catalogue calls).');
            }
        }
        $base = rtrim(trim((string) ($options['base_url'] ?? (getenv('VBER_BASE_URL') ?: self::DEFAULT_BASE_URL))), '/');
        if (str_ends_with($base, '/v1')) {
            $base = substr($base, 0, -3);
        }
        $scheme = parse_url($base, PHP_URL_SCHEME);
        if (!in_array($scheme, ['http', 'https'], true) || parse_url($base, PHP_URL_HOST) === null) {
            throw new VberException("invalid base_url: $base");
        }
        $this->baseUrl = $base;
        $timeout = (float) ($options['timeout'] ?? 600);
        $withTimeout = isset($options['http_client']) ? null : self::ownClient();
        $clientTimeout = isset($options['http_client_timeout']) ? (float) $options['http_client_timeout'] : null;
        $http = $options['http_client'] ?? ($withTimeout !== null ? $withTimeout($timeout) : self::discover(Psr18ClientDiscovery::find(...)));
        if (!$http instanceof ClientInterface) {
            throw new VberException('http_client must implement Psr\Http\Client\ClientInterface');
        }
        $requests = $options['request_factory'] ?? ($http instanceof RequestFactoryInterface ? $http : self::discover(Psr17FactoryDiscovery::findRequestFactory(...)));
        $streams = $options['stream_factory'] ?? ($http instanceof StreamFactoryInterface ? $http : self::discover(Psr17FactoryDiscovery::findStreamFactory(...)));
        $sleep = $options['sleep'] ?? static function (float $s): void {
            usleep((int) round($s * 1_000_000));
        };
        $t = new Transport(
            $http,
            $requests,
            $streams,
            is_string($apiKey) && trim($apiKey) !== '' ? trim($apiKey) : null,
            $base,
            (int) ($options['max_retries'] ?? 2),
            (float) ($options['max_retry_delay'] ?? 60),
            (array) ($options['default_headers'] ?? []),
            \Closure::fromCallable($sleep),
            $withTimeout !== null ? $timeout : null,
            $withTimeout,
            $withTimeout !== null ? null : $clientTimeout,
        );
        $this->models = new Resources\Models($t);
        $this->chat = new Resources\Chat($t);
        $this->embeddings = new Resources\Embeddings($t);
        $this->images = new Resources\Images($t);
        $this->audio = new Resources\Audio($t);
        $this->tasks = new Resources\Tasks($t);
        $this->videos = new Resources\Videos($t);
        $this->files = new Resources\Files($t);
        $this->account = new Resources\Account($t);
        $this->messages = new Resources\Messages($t);
        $this->responses = new Resources\Responses($t);
        $this->webhooks = new Webhooks($options['webhook_secret'] ?? null);
    }

    /**
     * Symfony HttpClient or Guzzle when installed (no redirects), as a function of the timeout; the
     * clients it makes share their connections.
     *
     * @return (\Closure(float): ClientInterface)|null
     */
    private static function ownClient(): ?\Closure
    {
        if (class_exists(\Symfony\Component\HttpClient\Psr18Client::class)) {
            $base = \Symfony\Component\HttpClient\HttpClient::create(['max_redirects' => 0]);
            return static fn (float $timeout) => new \Symfony\Component\HttpClient\Psr18Client($base->withOptions(['timeout' => $timeout]));
        }
        if (class_exists(\GuzzleHttp\Client::class)) {
            $handler = \GuzzleHttp\HandlerStack::create();
            return static fn (float $timeout) => new \GuzzleHttp\Client(['handler' => $handler, 'timeout' => $timeout, 'allow_redirects' => false, 'http_errors' => false]);
        }
        return null;
    }

    /**
     * Runs a php-http discovery lookup; finding nothing is a VberException that names the fix.
     *
     * @template T of object
     * @param \Closure(): T $find
     * @return T
     */
    private static function discover(\Closure $find): object
    {
        try {
            return $find();
        } catch (\Http\Discovery\Exception $e) {
            throw new VberException(
                'No PSR-18 HTTP client or PSR-17 factory was found: run `composer require symfony/http-client nyholm/psr7`, or pass http_client.',
                0,
                $e,
            );
        }
    }
}
