<?php

declare(strict_types=1);

namespace Vber\Tests\Unit;

use Nyholm\Psr7\Response;
use PHPUnit\Framework\TestCase;
use Psr\Http\Client\NetworkExceptionInterface;
use Psr\Http\Message\RequestInterface;
use Psr\Http\Message\StreamInterface;
use Vber\Client;
use Vber\Exception;
use Vber\Tests\Support;

final class ClientTest extends TestCase
{
    private const MSGS = [['role' => 'user', 'content' => 'hi']];

    public function testEnvironmentKeyAndBaseUrl(): void
    {
        $mock = new \Vber\Tests\MockClient(fn () => Support::respond(Support::fixture('account')));
        putenv('VBER_API_KEY=sk-vb-from-env');
        putenv('VBER_BASE_URL=https://gw.example/v1/');
        try {
            $c = new Client(['http_client' => $mock, 'request_factory' => new \Nyholm\Psr7\Factory\Psr17Factory(), 'stream_factory' => new \Nyholm\Psr7\Factory\Psr17Factory()]);
            $this->assertSame('https://gw.example', $c->baseUrl);
            $c->account->retrieve();
            $this->assertSame('Bearer sk-vb-from-env', $mock->calls[0]->getHeaderLine('Authorization'));
            $this->assertSame('https://gw.example/v1/account', (string) $mock->calls[0]->getUri());
        } finally {
            putenv('VBER_API_KEY');
            putenv('VBER_BASE_URL');
        }
        $this->expectException(Exception\VberException::class);
        new Client(['http_client' => $mock]);
    }

    public function testAnonymousCatalogue(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('models_list')), ['api_key' => null]);
        $list = $c->models->list(['modality' => 'video', 'locale' => 'zh-TW']);
        $this->assertNotEmpty($list->data);
        $this->assertInstanceOf(\Vber\Object\Model::class, $list->data[0]);
        $this->assertFalse($m->calls[0]->hasHeader('Authorization'));
        $this->assertSame('modality=video&locale=zh-TW', $m->calls[0]->getUri()->getQuery());
    }

    public function testRetiringModel(): void
    {
        $n = 0;
        [$c] = Support::client(function () use (&$n) {
            return Support::respond(Support::fixture($n++ === 0 ? 'model_deprecated' : 'model_retrieve'));
        });
        $m = $c->models->retrieve('seedance-1-0-pro-fast');
        $this->assertSame('deprecated', $m->status);
        $this->assertSame(1799625600, $m->retires_at);
        $this->assertSame('seedance-2-5', $m->replacement);
        // Both are absent for a model that is not being retired.
        $m = $c->models->retrieve('seedance-1-0-pro-fast');
        $this->assertNull($m->retires_at);
        $this->assertNull($m->replacement);
    }

    public function testNoDiscoverableTransportIsAVberException(): void
    {
        $strategies = \Http\Discovery\ClassDiscovery::getStrategies();
        \Http\Discovery\ClassDiscovery::setStrategies([]);
        try {
            new Client(['api_key' => 'k', 'http_client' => new \Vber\Tests\MockClient(fn () => new Response(200))]);
            $this->fail('no exception');
        } catch (Exception\VberException $e) {
            $this->assertStringContainsString('composer require symfony/http-client nyholm/psr7', $e->getMessage());
            $this->assertStringContainsString('http_client', $e->getMessage());
            $this->assertInstanceOf(\Http\Discovery\Exception\NotFoundException::class, $e->getPrevious());
        } finally {
            \Http\Discovery\ClassDiscovery::setStrategies(is_array($strategies) ? $strategies : iterator_to_array($strategies));
        }
    }

    public function testInvalidBaseUrl(): void
    {
        $this->expectExceptionMessage('invalid base_url');
        Support::client(fn () => new Response(200), ['base_url' => 'ftp://x']);
    }

    public function testHeadersAndMeta(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('account')), ['default_headers' => ['X-Trace' => 'abc']]);
        $acct = $c->account->retrieve();
        $r = $m->calls[0];
        $this->assertSame('Bearer ' . Support::KEY, $r->getHeaderLine('Authorization'));
        $this->assertStringStartsWith('vber-sdk-php/0.3.1', $r->getHeaderLine('User-Agent'));
        $this->assertSame('abc', $r->getHeaderLine('X-Trace'));
        $this->assertFalse($r->hasHeader('Idempotency-Key'));
        $this->assertSame(Support::fixture('account')['response']['headers']['X-Request-Id'], $acct->meta()->requestId);
        $this->assertSame(3000, $acct->meta()->rateLimit['limit']);
        $this->assertSame('account', $acct['object']);
        $this->assertIsString($acct->concurrency->spend_28d);
        $this->assertNull($acct->meta()->concurrency);
        $pools = $acct->concurrency->categories;
        $this->assertSame(['text', 'image', 'video', 'audio', 'embedding'], array_map(fn ($p) => $p->category, $pools));
        $this->assertInstanceOf(\Vber\Object\ConcurrencyPool::class, $pools[2]);
        $this->assertIsInt($pools[2]->queued);
        $this->assertSame(28, $acct->concurrency->window_days);
        $this->assertSame([], $acct->concurrency->models);
        [$c] = Support::client(fn () => Support::respond(Support::fixture('chat_completion')));
        $r = $c->chat->completions->create(['model' => 'dev-chat', 'messages' => self::MSGS]);
        $this->assertSame(['limit' => 50, 'remaining' => 49], $r->meta()->concurrency);
    }

    public function testIdempotencyKeys(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('chat_completion')));
        $r = $c->chat->completions->create(['model' => 'dev-chat', 'messages' => self::MSGS]);
        $k = $m->calls[0]->getHeaderLine('Idempotency-Key');
        $this->assertMatchesRegularExpression('/^sdk-[0-9a-f-]{36}$/', $k);
        $this->assertSame($k, $r->meta()->idempotencyKey);
        $this->assertSame('0.0001', $r->meta()->cost);
        $c->chat->completions->create(['model' => 'dev-chat', 'messages' => self::MSGS], ['idempotency_key' => 'order-42']);
        $this->assertSame('order-42', $m->calls[1]->getHeaderLine('Idempotency-Key'));
    }

    public function testRetry503WithSameKeyHonouringRetryAfter(): void
    {
        [$c, $m, $sleeps] = Support::client(
            fn (RequestInterface $r, int $i) => $i === 0 ? Support::respond(Support::fixture('error_503')) : Support::respond(Support::fixture('chat_completion')),
            ['max_retries' => 2],
        );
        $c->chat->completions->create(['model' => 'm', 'messages' => self::MSGS]);
        $this->assertCount(2, $m->calls);
        $this->assertSame([1.0], $sleeps->getArrayCopy());
        $this->assertSame($m->calls[0]->getHeaderLine('Idempotency-Key'), $m->calls[1]->getHeaderLine('Idempotency-Key'));
    }

    public function testLongRetryAfterIsThrownAtOnce(): void
    {
        $fx = Support::fixture('error_429');
        [$c, $m] = Support::client(fn () => Support::respond($fx, ['headers' => ['Retry-After' => '120'] + $fx['response']['headers']]), ['max_retries' => 2]);
        try {
            $c->tasks->create(['model' => 'm', 'input' => []]);
            $this->fail('no exception');
        } catch (Exception\RateLimitException $e) {
            $this->assertSame(120.0, $e->retryAfter);
            $this->assertSame(['limit' => 5, 'in_use' => 5, 'category' => 'text', 'model' => null], $e->details);
        }
        $this->assertCount(1, $m->calls);
        $this->assertSame('{}', json_encode(json_decode($m->bodies[0])->input), 'an empty input is sent as {}');
    }

    public function testConflictRetries(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('error_409_not_cancellable')), ['max_retries' => 2]);
        try {
            $c->tasks->cancel('task_1');
            $this->fail('no exception');
        } catch (Exception\TaskNotCancellableException $e) {
            $this->assertInstanceOf(Exception\ConflictException::class, $e);
            $this->assertSame(409, $e->status);
        }
        $this->assertCount(1, $m->calls);
        $busy = ['error' => ['type' => 'conflict_error', 'code' => 'request_in_progress', 'message' => 'm', 'request_id' => 'req_x']];
        [$c, $m] = Support::client(
            fn (RequestInterface $r, int $i) => $i === 0 ? Support::json(409, $busy, ['Retry-After' => '0']) : Support::respond(Support::fixture('task_create')),
            ['max_retries' => 2],
        );
        $this->assertSame('task', $c->tasks->create(['model' => 'm', 'input' => []])->object);
        $this->assertCount(2, $m->calls);
        $this->assertSame($m->calls[0]->getHeaderLine('Idempotency-Key'), $m->calls[1]->getHeaderLine('Idempotency-Key'));
    }

    public function testARunningRequestIsWaitedForOutsideTheRetryCount(): void
    {
        $busy = fn () => Support::json(409, ['error' => ['type' => 'conflict_error', 'code' => 'request_in_progress', 'message' => 'm', 'request_id' => 'req_x']]);
        // One retry, spent on the 503; the conflicts do not count.
        [$c, $m] = Support::client(
            fn (RequestInterface $r, int $i) => $i === 0 ? Support::respond(Support::fixture('error_503')) : ($i < 20 ? $busy() : Support::respond(Support::fixture('task_create'))),
            ['max_retries' => 1],
        );
        $this->assertSame('task', $c->tasks->create(['model' => 'm', 'input' => []])->object);
        $this->assertCount(21, $m->calls);
        $this->assertCount(1, array_unique(array_map(static fn ($r) => $r->getHeaderLine('Idempotency-Key'), (array) $m->calls)));

        [$c, $m, $sleeps] = Support::client($busy, ['max_retries' => 1]);
        try {
            $c->tasks->create(['model' => 'm', 'input' => []]);
            $this->fail('no exception');
        } catch (Exception\ConflictException $e) {
            $total = array_sum($sleeps->getArrayCopy());
            $this->assertTrue($total > 590 && $total <= 600, "waited $total s");
            $key = $m->calls[0]->getHeaderLine('Idempotency-Key');
            $this->assertSame($key, $e->idempotencyKey);
            $this->assertStringContainsString($key, $e->getMessage());
        }

        [$c, $m] = Support::client($busy, ['max_retries' => 0]);
        try {
            $c->tasks->create(['model' => 'm', 'input' => []]);
            $this->fail('no exception');
        } catch (Exception\ConflictException) {
            $this->assertCount(1, $m->calls, 'no retries: thrown at once');
        }
    }

    public function testALostPostNamesItsKey(): void
    {
        $lost = fn () => throw new class ('reset') extends \RuntimeException implements \Psr\Http\Client\ClientExceptionInterface {
        };
        [$c, $m] = Support::client($lost, ['max_retries' => 0]);
        try {
            $c->tasks->create(['model' => 'm', 'input' => []]);
            $this->fail('no exception');
        } catch (Exception\ConnectionException $e) {
            $key = $m->calls[0]->getHeaderLine('Idempotency-Key');
            $this->assertSame($key, $e->idempotencyKey);
            $this->assertStringContainsString($key, $e->getMessage());
        }
        try {
            $c->account->retrieve();
            $this->fail('no exception');
        } catch (Exception\ConnectionException $e) {
            $this->assertNull($e->idempotencyKey);
        }
    }

    public function testPoolRefusals(): void
    {
        $fx = Support::fixture('error_429');
        $zero = ['error' => ['details' => ['limit' => 0, 'in_use' => 0, 'category' => 'video', 'model' => 'm']] + $fx['response']['body']['error']];
        [$c, $m] = Support::client(fn () => Support::json(429, $zero, ['Retry-After' => '0']), ['max_retries' => 2]);
        try {
            $c->tasks->create(['model' => 'm', 'input' => []]);
            $this->fail('no exception');
        } catch (Exception\RateLimitException $e) {
            $this->assertSame(0, $e->details['limit']);
        }
        $this->assertCount(1, $m->calls, 'a pool whose limit is 0 is not retried');
        [$c, $m] = Support::client(
            fn (RequestInterface $r, int $i) => $i === 0 ? Support::respond($fx, ['headers' => ['Retry-After' => '0'] + $fx['response']['headers']]) : Support::respond(Support::fixture('chat_completion')),
            ['max_retries' => 2],
        );
        $c->chat->completions->create(['model' => 'dev-chat', 'messages' => self::MSGS]);
        $this->assertCount(2, $m->calls, 'a full pool is retried');
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('error_429_queue_full')), ['max_retries' => 2]);
        try {
            $c->tasks->create(['model' => 'seedance-1-0-pro-fast', 'input' => []]);
            $this->fail('no exception');
        } catch (Exception\QueueFullException $e) {
            $this->assertInstanceOf(Exception\RateLimitException::class, $e);
            $this->assertSame(90.0, $e->retryAfter);
            $this->assertSame(['limit' => 2, 'in_use' => 2, 'category' => 'video', 'model' => 'seedance-1-0-pro-fast', 'queued' => 100, 'queue_limit' => 100], $e->details);
        }
        $this->assertCount(1, $m->calls, '90 s is above max_retry_delay');
    }

    public function testRetriesExhaustedAnd400NotRetried(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('error_503'), ['headers' => ['Retry-After' => '0']]), ['max_retries' => 2]);
        try {
            $c->account->retrieve();
            $this->fail('no exception');
        } catch (Exception\ServiceUnavailableException $e) {
            $this->assertInstanceOf(Exception\ServerException::class, $e);
        }
        $this->assertCount(3, $m->calls);
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('error_400')), ['max_retries' => 2]);
        try {
            $c->tasks->create(['model' => 'm', 'input' => ['duration' => 99]]);
            $this->fail('no exception');
        } catch (Exception\BadRequestException $e) {
            $this->assertSame('duration', $e->param);
        }
        $this->assertCount(1, $m->calls);
    }

    public function testNetworkErrorsAreRetriedThenThrown(): void
    {
        $err = new class ('refused') extends \RuntimeException implements NetworkExceptionInterface {
            public function getRequest(): RequestInterface
            {
                return new \Nyholm\Psr7\Request('GET', 'http://api.test');
            }
        };
        [$c, $m] = Support::client(fn () => throw $err, ['max_retries' => 1]);
        $this->expectException(Exception\ConnectionException::class);
        try {
            $c->account->retrieve();
        } finally {
            $this->assertCount(2, $m->calls);
        }
    }

    public function testIdsAreEncodedAndRequired(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('error_404_task')));
        try {
            $c->tasks->retrieve('a/b?c');
        } catch (Exception\NotFoundException) {
        }
        $this->assertSame('/v1/tasks/a%2Fb%3Fc', $m->calls[0]->getUri()->getPath());
        $this->expectException(\InvalidArgumentException::class);
        $c->tasks->retrieve('');
    }

    public function testUnreadableAnswersCarryTheirKey(): void
    {
        $chunk = 'data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"}}]}' . "\n\n";
        $failed = 'data: {"error":{"type":"api_error","code":"generation_failed","message":"m"}}' . "\n\n";
        $chat = static fn (Client $c) => $c->chat->completions->stream(['model' => 'm', 'messages' => []])->finalCompletion();
        $cut = function () use ($chunk): StreamInterface {
            $sent = false;
            $body = $this->createStub(StreamInterface::class);
            $body->method('read')->willReturnCallback(static function () use (&$sent, $chunk): string {
                if ($sent) {
                    throw new \RuntimeException('reset');
                }
                $sent = true;
                return $chunk;
            });
            return $body;
        };
        // Named in the message where the result is not known; an error event says how the request ended.
        $cases = [
            'error event' => [static fn () => $chunk . $failed, $chat, false],
            'malformed' => [static fn () => $chunk . "data: oops\n\n", $chat, true],
            'ended early' => [static fn () => $chunk, $chat, true],
            'cut stream' => [$cut, $chat, true],
            'cut audio' => [$cut, static fn (Client $c) => $c->audio->speech->create(['model' => 'm', 'input' => 'x', 'voice' => 'v'])->contents(), true],
            'invalid JSON' => [static fn () => '<html>', static fn (Client $c) => $c->tasks->create(['model' => 'm', 'input' => []]), true],
        ];
        foreach ($cases as $name => [$body, $call, $named]) {
            [$c, $m] = Support::client(static fn () => new Response(200, [], $body()));
            try {
                $call($c);
                $this->fail("$name: no exception");
            } catch (Exception\VberException $e) {
                $key = $m->calls[0]->getHeaderLine('Idempotency-Key');
                $this->assertNotSame('', $key);
                $this->assertSame($key, $e->idempotencyKey, $name);
                $this->assertSame($named, str_contains($e->getMessage(), $key), $name . ': ' . $e->getMessage());
            }
        }
    }
}
