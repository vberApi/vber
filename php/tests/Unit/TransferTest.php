<?php

declare(strict_types=1);

namespace Vber\Tests\Unit;

use PHPUnit\Framework\TestCase;
use Psr\Http\Message\RequestInterface;
use Vber\Client;
use Vber\Exception;
use Vber\Object\Task;
use Vber\Tests\RawServer;
use Vber\Tests\Support;

/** Connections lost or stalled while a body is read, and polling through failures. */
final class TransferTest extends TestCase
{
    private const MSGS = [['role' => 'user', 'content' => 'hi']];

    private static function real(RawServer $s, float $timeout = 5, int $retries = 1): Client
    {
        return new Client(['api_key' => Support::KEY, 'base_url' => $s->url, 'timeout' => $timeout, 'max_retries' => $retries, 'sleep' => static function (): void {
        }]);
    }

    /** @return array{raw: string, stall: bool} */
    private static function whole(string $fixture): array
    {
        return RawServer::reply((string) json_encode(Support::fixture($fixture)['response']['body']));
    }

    private static function task(string $url): Task
    {
        return Task::from(['output' => ['video_url' => $url]] + Support::fixture('task_succeeded')['response']['body']);
    }

    /** @return iterable<string, array{array{raw: string, stall: bool}, class-string<\Throwable>}> */
    public static function broken(): iterable
    {
        yield 'cut' => [RawServer::reply('{"id":', missing: 500), Exception\ConnectionException::class];
        yield 'stalled' => [RawServer::reply('{"id":', missing: 500, stall: true), Exception\TimeoutException::class];
        yield 'error body cut' => [RawServer::reply('{"error":', status: 400, missing: 500), Exception\ConnectionException::class];
        yield 'error body stalled' => [RawServer::reply('{"error":', status: 400, missing: 500, stall: true), Exception\TimeoutException::class];
    }

    /**
     * @dataProvider broken
     * @param array{raw: string, stall: bool} $reply
     * @param class-string<\Throwable> $class
     */
    public function testAJsonBodyLostMidwayIsRetriedWithTheSameKey(array $reply, string $class): void
    {
        $s = new RawServer([$reply, self::whole('chat_completion')]);
        $done = self::real($s, 0.4)->chat->completions->create(['model' => 'm', 'messages' => self::MSGS]);
        $this->assertSame('0.0001', $done->usage->cost);
        $keys = array_map(static fn ($r) => preg_match('/idempotency-key: (\S+)/i', $r, $m) ? $m[1] : null, $s->requests());
        $this->assertCount(2, $keys);
        $this->assertNotNull($keys[0]);
        $this->assertSame($keys[0], $keys[1]);

        $s = new RawServer([$reply]);
        try {
            self::real($s, 0.4)->account->retrieve();
            $this->fail('no exception');
        } catch (Exception\ConnectionException $e) {
            $this->assertSame($class, $e::class);
            $this->assertStringContainsString('127.0.0.1', $e->getMessage());
            $this->assertNull($e->taskId);
        }
        $this->assertCount(2, $s->requests());
    }

    public function testAConnectionGuzzleReportsLostAfterTheHeadersIsRetried(): void
    {
        $lost = new class ('cURL error 18: end of response with 500 bytes missing') extends \RuntimeException implements \Psr\Http\Client\ClientExceptionInterface {
        };
        [$c, $m] = Support::client(fn (RequestInterface $r, int $i) => $i === 0 ? throw $lost : Support::respond(Support::fixture('account')), ['max_retries' => 1]);
        $this->assertSame('account', $c->account->retrieve()->object);
        $this->assertCount(2, $m->calls);
    }

    /** @return iterable<string, array{bool, class-string<\Throwable>}> */
    public static function endings(): iterable
    {
        yield 'cut' => [false, Exception\ConnectionException::class];
        yield 'stalled' => [true, Exception\TimeoutException::class];
    }

    /**
     * @dataProvider endings
     * @param class-string<\Throwable> $class
     */
    public function testAStreamLostMidwayThrowsAndIsNotRetried(bool $stall, string $class): void
    {
        $event = 'data: ' . json_encode(['id' => 'c', 'object' => 'chat.completion.chunk', 'choices' => [['index' => 0, 'delta' => ['content' => 'one']]]]) . "\n\n";
        $s = new RawServer([RawServer::reply($event, 'text/event-stream', missing: 500, stall: $stall)]);
        $seen = [];
        try {
            foreach (self::real($s, 0.4)->chat->completions->stream(['model' => 'm', 'messages' => self::MSGS])->text() as $delta) {
                $seen[] = $delta;
            }
            $this->fail('no exception');
        } catch (Exception\ConnectionException $e) {
            $this->assertSame($class, $e::class);
        }
        $this->assertSame(['one'], $seen);
        $this->assertCount(1, $s->requests());
    }

    /**
     * @dataProvider endings
     * @param class-string<\Throwable> $class
     */
    public function testADownloadLostMidwayLeavesNoFileBehind(bool $stall, string $class): void
    {
        $s = new RawServer([RawServer::reply(str_repeat('x', 20000), 'video/mp4', missing: 500, stall: $stall)]);
        $c = self::real($s, 0.4);
        $task = self::task($s->url . '/v.mp4?signature=secret');
        $dir = sys_get_temp_dir() . '/vber-' . bin2hex(random_bytes(6));
        mkdir($dir);
        file_put_contents("$dir/old.mp4", 'old');
        $calls = [
            fn () => $c->tasks->download($task)->contents(),
            fn () => $c->tasks->downloadTo($task, "$dir/new.mp4"),
            fn () => $c->tasks->downloadTo($task, "$dir/old.mp4"),
        ];
        foreach ($calls as $call) {
            try {
                $call();
                $this->fail('no exception');
            } catch (Exception\ConnectionException $e) {
                $this->assertSame($class, $e::class);
                $this->assertStringNotContainsString('secret', $e->getMessage());
            }
        }
        $this->assertCount(3, $s->requests());
        $this->assertSame(['old.mp4'], array_values(array_diff((array) scandir($dir), ['.', '..'])));
        $this->assertSame('old', file_get_contents("$dir/old.mp4"));
        unlink("$dir/old.mp4");
        rmdir($dir);
    }

    public function testSavingReplacesTheFileKeepingItsModeAndWritesToStreams(): void
    {
        $s = new RawServer([RawServer::reply('film', 'video/mp4')]);
        $c = self::real($s);
        $task = self::task($s->url . '/v.mp4');
        $dir = sys_get_temp_dir() . '/vber-' . bin2hex(random_bytes(6));
        mkdir($dir);
        file_put_contents("$dir/film.mp4", 'a longer old film');
        chmod("$dir/film.mp4", 0640);
        symlink("$dir/film.mp4", "$dir/link.mp4");
        $this->assertSame(4, $c->tasks->downloadTo($task, "$dir/link.mp4"));
        clearstatcache();
        $this->assertTrue(is_link("$dir/link.mp4"));
        $this->assertSame('film', file_get_contents("$dir/film.mp4"));
        $this->assertSame(0640, fileperms("$dir/film.mp4") & 0777);
        unlink("$dir/link.mp4");
        unlink("$dir/film.mp4");
        rmdir($dir);
        $this->expectOutputString('film');
        $c->tasks->downloadTo($task, 'php://output');
    }

    public function testAnUnwritablePathThrowsWithoutAPhpWarning(): void
    {
        [$c] = Support::client(fn () => new \Nyholm\Psr7\Response(200, [], 'x'));
        // failOnWarning turns a PHP warning into a failure as well.
        $this->expectException(Exception\VberException::class);
        $this->expectExceptionMessage('cannot write /no/such/dir/v.mp4');
        $c->tasks->downloadTo(self::task('http://cdn.test/v.mp4'), '/no/such/dir/v.mp4');
    }

    public function testAConnectionErrorNamesOnlyTheHost(): void
    {
        $signed = 'https://cdn.test/v.mp4?X-Amz-Signature=s3cr3t&X-Amz-Credential=AKIDEXAMPLE';
        $cases = [
            ["cURL error 7: Failed to connect to cdn.test port 443 after 3 ms: Couldn't connect to server (see https://curl.haxx.se/libcurl/c/libcurl-errors.html) for $signed", Exception\ConnectionException::class],
            ["Idle timeout reached for \"$signed\".", Exception\TimeoutException::class],
        ];
        foreach ($cases as [$message, $class]) {
            $raw = new class ($message) extends \RuntimeException implements \Psr\Http\Client\ClientExceptionInterface {
            };
            [$c] = Support::client(fn () => throw $raw);
            try {
                $c->tasks->download(self::task($signed));
                $this->fail('no exception');
            } catch (Exception\ConnectionException $e) {
                $this->assertSame($class, $e::class);
                $this->assertStringContainsString('cdn.test', $e->getMessage());
                foreach (['s3cr3t', 'AKIDEXAMPLE', '?', '://'] as $secret) {
                    $this->assertStringNotContainsString($secret, $e->getMessage());
                }
                $this->assertSame($raw, $e->getPrevious(), 'the raw message stays on the previous exception');
            }
        }
        $this->assertSame("Couldn't connect to server", \Vber\Core\Transport::reason(new \RuntimeException("Couldn't connect to server for \"$signed\".")));
    }

    public function testTheWaitFitsTheTimeoutOfAClientOfTheCaller(): void
    {
        $cases = [
            'unknown' => [[], ['wait' => 60], 'wait=20'],
            'unknown, shorter' => [[], ['wait' => 10], 'wait=10'],
            'declared 30 s' => [['http_client_timeout' => 30], ['wait' => 60], 'wait=15'],
            'declared 75 s' => [['http_client_timeout' => 75], ['wait' => 60], 'wait=60'],
            'declared none' => [['http_client_timeout' => 0], ['wait' => 60], 'wait=60'],
            'declared 10 s' => [['http_client_timeout' => 10], ['wait' => 60], ''],
            'other preferences kept' => [['http_client_timeout' => 10], ['headers' => ['prefer' => 'respond-async, wait=30']], 'respond-async'],
        ];
        foreach ($cases as $name => [$client, $options, $prefer]) {
            [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('task_create_wait')), $client);
            $c->tasks->create(['model' => 'm', 'input' => ['prompt' => 'x']], $options);
            $this->assertSame($prefer, $m->calls[0]->getHeaderLine('Prefer'), $name);
        }
        // tasks->run() through a client of the caller asks for no more than it can outlast.
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('task_create_wait')));
        $c->tasks->run(['model' => 'm', 'input' => []]);
        $this->assertSame('wait=20', $m->calls[0]->getHeaderLine('Prefer'));
    }

    public function testATimeoutShorterThanTheWaitIsRaisedForThatCall(): void
    {
        $probe = new \ReflectionMethod(\Vber\Core\Transport::class, 'clientFor');
        $http = new \Vber\Tests\MockClient(fn () => throw new \LogicException());
        $made = [];
        $f = new \Nyholm\Psr7\Factory\Psr17Factory();
        $withTimeout = function (float $t) use (&$made) {
            $made[] = $t;
            return new \Vber\Tests\MockClient(fn () => throw new \LogicException());
        };
        $transport = fn (?float $timeout) => new \Vber\Core\Transport($http, $f, $f, null, 'http://api.test', 0, 60, [], static function (): void {
        }, $timeout, $withTimeout);
        $this->assertNotSame($http, $probe->invoke($transport(30.0), 'wait=60'));
        $this->assertSame([75.0], $made);
        $this->assertSame($http, $probe->invoke($transport(600.0), 'wait=60'));
        $this->assertSame($http, $probe->invoke($transport(30.0), ''));
        $probe->invoke($transport(600.0), '', microtime(true) + 20);
        $this->assertEqualsWithDelta(20, end($made), 1);
        $this->assertSame($http, $probe->invoke($transport(5.0), '', microtime(true) + 20));
        $this->assertSame($http, $probe->invoke($transport(null), 'wait=60'), 'a client of the caller is used as it is');

        // End to end: an answer that takes longer than the client's timeout.
        $s = new RawServer([['delay' => 0.8] + self::whole('task_succeeded')]);
        $this->assertSame('succeeded', self::real($s, 0.3, 0)->tasks->run(['model' => 'v', 'input' => []])->status);
        $this->assertCount(1, $s->requests());
    }

    public function testAFailedPollDoesNotEndTheWait(): void
    {
        $queued = Support::fixture('task_create')['response']['body'];
        $done = Support::fixture('task_succeeded')['response']['body'];
        $lost = new class ('refused') extends \RuntimeException implements \Psr\Http\Client\NetworkExceptionInterface {
            public function getRequest(): RequestInterface
            {
                return new \Nyholm\Psr7\Request('GET', 'http://api.test');
            }
        };
        $replies = [
            fn () => Support::json(200, $queued),
            fn () => Support::json(500, ['error' => ['code' => 'internal_error', 'message' => 'm']]),
            fn () => throw $lost,
            fn () => Support::json(408, []),
            fn () => Support::json(429, [], ['Retry-After' => '7']),
            fn () => Support::json(503, [], ['Retry-After' => '90']),
            fn () => Support::json(200, $done),
        ];
        [$c, $m, $sleeps] = Support::client(fn (RequestInterface $r, int $i) => $replies[$i]());
        $seen = [];
        $t = $c->tasks->run(['model' => 'v', 'input' => []], ['poll_interval' => 1, 'max_poll_interval' => 1, 'on_update' => function (Task $u) use (&$seen): void {
            $seen[] = $u->status;
        }]);
        $this->assertSame('succeeded', $t->status);
        $this->assertCount(7, $m->calls);
        $this->assertSame([1.0, 1.0, 1.0, 1.0, 7.0, 30.0], $sleeps->getArrayCopy());
        $this->assertSame([$queued['status'], 'succeeded'], $seen);

        // The very first poll of a wait by id is a poll like any other.
        [$c, $m] = Support::client(fn (RequestInterface $r, int $i) => $i === 0 ? Support::json(502, []) : Support::json(200, $done));
        $this->assertSame('succeeded', $c->tasks->wait($done['id'])->status);
        $this->assertCount(2, $m->calls);
    }

    public function testAStalledPollIsCutWhereTheWaitEnds(): void
    {
        $s = new RawServer([RawServer::reply('{"id":', missing: 500, stall: true)]);
        $c = new Client(['api_key' => Support::KEY, 'base_url' => $s->url]); // the default timeout and retries
        $started = microtime(true);

        // The 5 minutes without an answer come first.
        $c->tasks->pollGrace = 0.4;
        try {
            $c->tasks->wait('task_1', ['poll_interval' => 0.05]);
            $this->fail('no exception');
        } catch (Exception\TimeoutException $e) {
            $this->assertSame('task_1', $e->taskId);
        }

        // max_wait comes first, with and without a state seen before.
        $c->tasks->pollGrace = 3;
        foreach (['task_1', Task::from(['id' => 'task_1', 'status' => 'processing'])] as $task) {
            try {
                $c->tasks->wait($task, ['max_wait' => 0.4, 'poll_interval' => 0.05]);
                $this->fail('no exception');
            } catch (Exception\WaitTimeoutException $e) {
                $this->assertSame('task_1', $e->taskId);
                $this->assertSame('task_1', $e->task->id);
            }
        }
        $this->assertLessThan(5, microtime(true) - $started);
    }

    public function testAPermanentPollFailureNamesTheTask(): void
    {
        $queued = Support::fixture('task_create')['response']['body'];
        $id = $queued['id'];
        $create = fn (int $i, \Closure $then) => $i === 0 ? Support::json(200, $queued) : $then();

        // Unreachable for longer than the grace: the last poll error.
        [$c, $m] = Support::client(fn (RequestInterface $r, int $i) => $create($i, fn () => Support::json(500, ['error' => ['code' => 'internal_error', 'message' => 'boom']])), ['sleep' => static fn (float $s) => usleep((int) ($s * 1e6))]);
        $c->tasks->pollGrace = 0.2;
        try {
            $c->tasks->run(['model' => 'v', 'input' => []], ['poll_interval' => 0.05]);
            $this->fail('no exception');
        } catch (Exception\InternalServerException $e) {
            $this->assertSame($id, $e->taskId);
            $this->assertSame("500 internal_error: boom (task $id)", $e->getMessage());
        }
        $this->assertGreaterThan(2, count($m->calls));

        // The wait's own maximum comes first: the wait timeout, with the last state seen.
        $c->tasks->pollGrace = 300;
        try {
            $c->tasks->wait(Task::from($queued), ['max_wait' => 0.1, 'poll_interval' => 0.05]);
            $this->fail('no exception');
        } catch (Exception\WaitTimeoutException $e) {
            $this->assertSame($id, $e->taskId);
        }

        // An answer about the request itself ends the wait at once.
        $zero = ['error' => ['code' => 'concurrency_limit_exceeded', 'message' => 'm', 'details' => ['limit' => 0]]];
        foreach ([[401, []], [403, []], [404, []], [429, $zero]] as [$status, $body]) {
            [$c, $m] = Support::client(fn (RequestInterface $r, int $i) => $create($i, fn () => Support::json($status, $body)));
            try {
                $c->tasks->run(['model' => 'v', 'input' => []]);
                $this->fail('no exception');
            } catch (Exception\ApiException $e) {
                $this->assertSame([$status, $id], [$e->status, $e->taskId]);
            }
            $this->assertCount(2, $m->calls);
        }

        $failed = ['status' => 'failed'] + $queued;
        [$c] = Support::client(fn () => Support::json(200, $failed));
        try {
            $c->tasks->run(['model' => 'v', 'input' => []]);
            $this->fail('no exception');
        } catch (Exception\TaskFailedException $e) {
            $this->assertSame($id, $e->taskId);
        }
    }
}
