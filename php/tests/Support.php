<?php

declare(strict_types=1);

namespace Vber\Tests;

use Nyholm\Psr7\Factory\Psr17Factory;
use Nyholm\Psr7\Response;
use Psr\Http\Client\ClientInterface;
use Psr\Http\Message\RequestInterface;
use Psr\Http\Message\ResponseInterface;
use Vber\Client;

/** A PSR-18 client that records requests and answers through a handler. */
final class MockClient implements ClientInterface
{
    /** @var list<RequestInterface> */
    public array $calls = [];
    /** @var list<string> request bodies */
    public array $bodies = [];

    /** @param \Closure(RequestInterface, int): ResponseInterface $handler */
    public function __construct(private readonly \Closure $handler)
    {
    }

    public function sendRequest(RequestInterface $request): ResponseInterface
    {
        $this->calls[] = $request;
        $this->bodies[] = (string) $request->getBody();
        return ($this->handler)($request, count($this->calls) - 1);
    }

    /** @return array<string, mixed> */
    public function json(int $i): array
    {
        return json_decode($this->bodies[$i], true, 512, JSON_THROW_ON_ERROR);
    }
}

final class Support
{
    public const KEY = 'sk-vb-UnitTestKey000000000000000000000000000000';

    /** @return array<string, mixed> */
    public static function fixture(string $name): array
    {
        return json_decode((string) file_get_contents(__DIR__ . '/../../fixtures/' . $name . '.json'), true, 512, JSON_THROW_ON_ERROR);
    }

    /** @param array<string, mixed> $override */
    public static function respond(array $fixture, array $override = []): ResponseInterface
    {
        $r = array_merge($fixture['response'] ?? $fixture, $override);
        $body = match (true) {
            array_key_exists('body', $r) => json_encode($r['body'], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_PRESERVE_ZERO_FRACTION),
            isset($r['body_text']) => $r['body_text'],
            isset($r['body_base64']) => base64_decode($r['body_base64']),
            default => '',
        };
        return new Response($r['status'], $r['headers'] ?? [], $body);
    }

    /** @param array<string, mixed> $body */
    public static function json(int $status, array $body, array $headers = []): ResponseInterface
    {
        return new Response($status, ['Content-Type' => 'application/json'] + $headers, json_encode($body, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES));
    }

    /**
     * @param \Closure(RequestInterface, int): ResponseInterface $handler
     * @param array<string, mixed> $options
     * @return array{0: Client, 1: MockClient, 2: \ArrayObject<int, float>}
     */
    public static function client(\Closure $handler, array $options = []): array
    {
        $mock = new MockClient($handler);
        $sleeps = new \ArrayObject();
        $f = new Psr17Factory();
        $client = new Client($options + [
            'api_key' => self::KEY,
            'base_url' => 'http://api.test',
            'http_client' => $mock,
            'request_factory' => $f,
            'stream_factory' => $f,
            'max_retries' => 0,
            'sleep' => static function (float $s) use ($sleeps): void {
                $sleeps[] = $s;
            },
        ]);
        return [$client, $mock, $sleeps];
    }
}
