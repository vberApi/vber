<?php

declare(strict_types=1);

namespace Vber\Tests\Unit;

use Nyholm\Psr7\Response;
use PHPUnit\Framework\TestCase;
use Psr\Http\Message\RequestInterface;
use Vber\ChatCompletionStream;
use Vber\Exception;
use Vber\FileInput;
use Vber\Object\FileDeleted;
use Vber\Object\FileMedia;
use Vber\Object\FileObject;
use Vber\Object\FileUsage;
use Vber\Object\FileUsageFolder;
use Vber\Object\Task;
use Vber\Tests\Support;

final class ResourcesTest extends TestCase
{
    private const MSGS = [['role' => 'user', 'content' => 'Write a one-line tagline about red foxes.']];

    public function testChatCreateAndStream(): void
    {
        [$c, $m] = Support::client(fn (RequestInterface $r) => Support::respond(Support::fixture(
            str_contains((string) $r->getBody(), '"stream":true') ? 'chat_stream' : 'chat_completion',
        )));
        $out = $c->chat->completions->create(['model' => 'dev-chat', 'messages' => self::MSGS, 'temperature' => 0.2]);
        $this->assertSame(['model' => 'dev-chat', 'messages' => self::MSGS, 'temperature' => 0.2], $m->json(0));
        $this->assertSame($out->meta()->cost, $out->usage->cost);
        $stream = $c->chat->completions->stream(['model' => 'dev-chat', 'messages' => self::MSGS]);
        $this->assertInstanceOf(ChatCompletionStream::class, $stream);
        $this->assertSame('text/event-stream', $m->calls[1]->getHeaderLine('Accept'));
        $this->assertSame($stream->meta, $stream->meta());
        $this->assertSame(200, $stream->meta()->status);
        $text = implode('', iterator_to_array($stream->text(), false));
        $this->assertNotSame('', $text);
        $this->assertSame('0.0001', $stream->usage['cost']);
        $final = $c->chat->completions->stream(['model' => 'dev-chat', 'messages' => self::MSGS])->finalCompletion();
        $this->assertSame($text, $final->text());
        $this->assertSame('stop', $final->choices[0]->finish_reason);
    }

    public function testStreamErrorEvent(): void
    {
        $sse = "data: {\"id\":\"req_1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hi\"},\"finish_reason\":null}]}\n\n"
            . "data: {\"error\":{\"type\":\"api_error\",\"code\":\"generation_failed\",\"message\":\"Generation failed.\",\"request_id\":\"req_1\"}}\n\ndata: [DONE]\n\n";
        [$c] = Support::client(fn () => new Response(200, ['Content-Type' => 'text/event-stream'], $sse));
        $seen = 0;
        try {
            foreach ($c->chat->completions->stream(['model' => 'm', 'messages' => self::MSGS]) as $_) {
                $seen++;
            }
            $this->fail('no exception');
        } catch (Exception\GenerationFailedException $e) {
            $this->assertNull($e->status);
        }
        $this->assertSame(1, $seen);
    }

    public function testMessagesAndResponses(): void
    {
        [$c] = Support::client(fn (RequestInterface $r) => Support::respond(Support::fixture(match (true) {
            $r->getUri()->getPath() === '/v1/messages' && str_contains((string) $r->getBody(), '"stream":true') => 'messages_stream',
            $r->getUri()->getPath() === '/v1/messages' => 'messages_create',
            default => 'responses_create',
        })));
        $msg = $c->messages->create(['model' => 'dev-chat', 'max_tokens' => 64, 'messages' => self::MSGS]);
        $this->assertSame('message', $msg->type);
        $this->assertNotSame('', $msg->text());
        $this->assertSame($msg->meta()->cost, $msg->usage->cost);
        $types = [];
        foreach ($c->messages->stream(['model' => 'dev-chat', 'max_tokens' => 64, 'messages' => self::MSGS]) as $ev) {
            $types[] = $ev->type;
        }
        $this->assertSame('message_start', $types[0]);
        $this->assertSame('message_stop', end($types));
        $resp = $c->responses->create(['model' => 'dev-chat', 'input' => 'hi']);
        $this->assertSame('completed', $resp->status);
        $this->assertNotSame('', $resp->outputText());
    }

    public function testQuotesSendDryRun(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('chat_quote')));
        $q = $c->chat->completions->quote(['model' => 'dev-chat', 'messages' => self::MSGS]);
        $this->assertSame('quote', $q->object);
        $c->tasks->quote(['model' => 'v', 'input' => ['prompt' => 'x']]);
        $c->images->quote(['model' => 'i', 'prompt' => 'x']);
        $c->embeddings->quote(['model' => 'e', 'input' => 'x']);
        $c->audio->speech->quote(['model' => 's', 'input' => 'x', 'voice' => 'v']);
        $c->videos->quote(['model' => 'v', 'prompt' => 'x']);
        $c->messages->quote(['model' => 'dev-chat', 'max_tokens' => 8, 'messages' => self::MSGS]);
        $c->responses->quote(['model' => 'dev-chat', 'input' => 'x']);
        $paths = array_map(fn (RequestInterface $r) => $r->getUri()->getPath(), $m->calls);
        $this->assertSame(['/v1/chat/completions', '/v1/tasks', '/v1/images/generations', '/v1/embeddings', '/v1/audio/speech', '/v1/videos', '/v1/messages', '/v1/responses'], $paths);
        foreach (array_keys($m->calls) as $i) {
            $this->assertTrue($m->json($i)['dry_run']);
        }
    }

    public function testQuoteStatesChargeBasisAndMaxCostEstimate(): void
    {
        [$c, $m] = Support::client(fn (RequestInterface $r) => Support::respond(Support::fixture($r->getUri()->getPath() === '/v1/tasks' ? 'task_quote' : 'chat_quote')));
        $q = $c->tasks->quote(['model' => 'v', 'input' => ['prompt' => 'x'], 'max_cost_estimate' => '5.0000']);
        $this->assertSame(['5.0000', true], [$m->json(0)['max_cost_estimate'], $m->json(0)['dry_run']]);
        $this->assertSame(['actual_usage', '5.0000'], [$q->charge_basis, $q->max_cost_estimate]);
        $this->assertNull($c->chat->completions->quote(['model' => 'dev-chat', 'messages' => self::MSGS])->max_cost_estimate);
    }

    public function testMaxCostEstimateReachesEveryBillableCall(): void
    {
        [$c, $m] = Support::client(function (RequestInterface $r) {
            $stream = $r->getHeaderLine('Accept') === 'text/event-stream';
            return Support::respond(Support::fixture(match ($r->getUri()->getPath()) {
                '/v1/audio/speech' => 'speech',
                '/v1/audio/transcriptions' => 'transcription',
                '/v1/embeddings' => 'embeddings',
                '/v1/tasks' => 'task_create',
                '/v1/videos' => 'video_create',
                '/v1/responses' => 'responses_create',
                '/v1/messages' => 'messages_create',
                '/v1/chat/completions' => $stream ? 'chat_stream' : 'chat_completion',
                default => 'image_generation',
            }));
        });
        $cap = ['max_cost_estimate' => '0.5000'];
        $c->chat->completions->create(['model' => 'm', 'messages' => self::MSGS] + $cap);
        $c->chat->completions->stream(['model' => 'm', 'messages' => self::MSGS] + $cap)->finalCompletion();
        $c->embeddings->create(['model' => 'e', 'input' => 'x'] + $cap);
        $c->images->generate(['model' => 'i', 'prompt' => 'x'] + $cap);
        $c->images->edit(['model' => 'i', 'prompt' => 'x', 'image' => 'https://example.com/a.png'] + $cap);
        $c->images->edit(['model' => 'i', 'prompt' => 'x', 'image' => new FileInput("\x01", 'a.png')] + $cap);
        $c->audio->speech->create(['model' => 's', 'input' => 'x', 'voice' => 'v'] + $cap);
        $c->audio->transcriptions->create(['file' => new FileInput("\x01", 'a.wav'), 'model' => 't'] + $cap);
        $c->tasks->create(['model' => 'v', 'input' => ['prompt' => 'x']] + $cap);
        $c->videos->create(['model' => 'v', 'prompt' => 'x'] + $cap);
        $c->videos->create(['model' => 'v', 'prompt' => 'x', 'input_reference' => new FileInput("\x01", 'r.png')] + $cap);
        $c->messages->create(['model' => 'm', 'max_tokens' => 8, 'messages' => self::MSGS] + $cap);
        $c->responses->create(['model' => 'm', 'input' => 'x'] + $cap);
        $this->assertCount(13, $m->calls);
        foreach ($m->calls as $i => $r) {
            if (str_starts_with($r->getHeaderLine('Content-Type'), 'multipart/form-data')) {
                $this->assertStringContainsString("name=\"max_cost_estimate\"\r\n\r\n0.5000\r\n", $m->bodies[$i], $r->getUri()->getPath());
            } else {
                $this->assertSame('0.5000', $m->json($i)['max_cost_estimate'], $r->getUri()->getPath());
            }
        }
    }

    public function testMaxCostEstimateExceededIsTypedAndNotRetried(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('error_402_max_cost_estimate')), ['max_retries' => 2]);
        try {
            $c->images->generate(['model' => 'i', 'prompt' => 'x', 'max_cost_estimate' => '0.0001']);
            $this->fail('no exception');
        } catch (Exception\MaxCostEstimateExceededException $e) {
            $this->assertInstanceOf(Exception\BillingException::class, $e);
            $this->assertSame([402, 'max_cost_estimate_exceeded', 'max_cost_estimate'], [$e->status, $e->errorCode, $e->param]);
        }
        $this->assertCount(1, $m->calls);
    }

    public function testEmbeddingsImagesEdit(): void
    {
        [$c, $m] = Support::client(fn (RequestInterface $r) => Support::respond(Support::fixture($r->getUri()->getPath() === '/v1/embeddings' ? 'embeddings' : 'image_generation')));
        $e = $c->embeddings->create(['model' => 'dev-embedding', 'input' => 'fox']);
        $this->assertIsArray($e->data[0]->embedding);
        $img = $c->images->generate(['model' => 'seedream-4-0', 'prompt' => 'fox', 'size' => '1024x1024']);
        $this->assertSame($img->meta()->cost, $img->cost);
        $c->images->edit(['model' => 'm', 'prompt' => 'p', 'image' => 'https://example.com/a.png']);
        $this->assertSame('https://example.com/a.png', $m->json(2)['image']);
        $c->images->edit(['model' => 'm', 'prompt' => 'p', 'n' => 2, 'image' => [new FileInput("\x01", 'a.png', 'image/png'), new FileInput("\x02")], 'mask' => new FileInput("\x03", 'm.png')]);
        $this->assertStringStartsWith('multipart/form-data; boundary=', $m->calls[3]->getHeaderLine('Content-Type'));
        $this->assertSame(2, substr_count($m->bodies[3], 'name="image"'));
        $this->assertStringContainsString('name="mask"', $m->bodies[3]);
        $this->assertStringContainsString("name=\"n\"\r\n\r\n2", $m->bodies[3]);
    }

    public function testSpeechAndTranscription(): void
    {
        [$c, $m] = Support::client(fn (RequestInterface $r) => Support::respond(Support::fixture($r->getUri()->getPath() === '/v1/audio/speech' ? 'speech' : 'transcription')));
        $audio = $c->audio->speech->create(['model' => 's', 'input' => 'Hello', 'voice' => 'v']);
        $this->assertSame('audio/mpeg', $audio->contentType);
        $this->assertSame('0.0012', $audio->meta->cost);
        $this->assertSame('0.0012', $audio->meta()->cost);
        $this->assertSame('ID3', substr($audio->contents(), 0, 3));
        $tr = $c->audio->transcriptions->create(['file' => new FileInput('RIFF', 'a.wav'), 'model' => 't', 'language' => 'en']);
        $this->assertInstanceOf(\Vber\Object\TranscriptionResponse::class, $tr);
        $this->assertSame('Red foxes hunt by sound.', $tr->text);
        $this->assertStringContainsString('filename="a.wav"', $m->bodies[1]);
    }

    public function testTasksCreateListCancel(): void
    {
        $list = Support::fixture('task_list');
        [$c, $m] = Support::client(function (RequestInterface $r) use ($list) {
            parse_str($r->getUri()->getQuery(), $q);
            return match (true) {
                $r->getMethod() === 'POST' && $r->getUri()->getPath() === '/v1/tasks' => Support::respond(Support::fixture('task_create_wait')),
                str_ends_with($r->getUri()->getPath(), '/cancel') => Support::respond(Support::fixture('task_cancel')),
                isset($q['cursor']) => Support::json(200, ['object' => 'list', 'data' => [$list['response']['body']['data'][0]], 'next_cursor' => null]),
                default => Support::respond($list),
            };
        });
        $t = $c->tasks->create(['model' => 'seedance-1-0-pro-fast', 'input' => ['prompt' => 'x']], ['wait' => 90]);
        // A client of the caller whose timeout is unknown: a wait it can outlast.
        $this->assertSame('wait=20', $m->calls[0]->getHeaderLine('Prefer'));
        $this->assertTrue($t->isTerminal());
        $this->assertSame($t->cost, $t->meta()->cost);
        $page = $c->tasks->list(['limit' => 2, 'status' => 'succeeded']);
        $this->assertCount(2, $page->data);
        $this->assertTrue($page->hasNextPage());
        $this->assertSame($page->meta, $page->meta());
        $this->assertSame(200, $page->meta()->status);
        $this->assertCount(3, iterator_to_array($page, false));
        parse_str($m->calls[2]->getUri()->getQuery(), $q);
        $this->assertSame($list['response']['body']['next_cursor'], $q['cursor']);
        $this->assertSame('succeeded', $q['status']);
        $canceled = $c->tasks->cancel('task_1');
        $this->assertSame('task', $canceled->object);
        $this->assertSame('/v1/tasks/task_1/cancel', $m->calls[3]->getUri()->getPath());
        $this->assertSame('POST', $m->calls[3]->getMethod());
        $this->assertSame('canceled', $canceled->status);
        $this->assertSame('0.0000', $canceled->cost);
        $this->assertNull($canceled->started_at);
        $this->assertNull($canceled->queue_position);

        [$c] = Support::client(fn () => Support::respond(Support::fixture('error_409_not_cancellable')));
        try {
            $c->tasks->cancel('task_1');
            $this->fail('no exception');
        } catch (Exception\TaskNotCancellableException $e) {
            $this->assertSame('409 task_not_cancellable: This task has already started or finished and can no longer be canceled.', $e->getMessage());
        }
        $this->expectException(Exception\TaskNotCancellableException::class);
        $c->videos->delete('task_1');
    }

    public function testQueuedTaskAndOnUpdate(): void
    {
        $queued = Support::fixture('task_queued')['response']['body'];
        $done = Support::fixture('task_succeeded')['response']['body'];
        $t = Task::from($queued);
        $this->assertSame('queued', $t->status);
        $this->assertSame(1, $t->queue_position);
        $this->assertNotNull($t->queued_at);
        $this->assertNull($t->started_at);
        $this->assertTrue($t->isCancellable());
        $this->assertFalse($t->isTerminal());
        $this->assertFalse(Task::from($done)->isCancellable());
        $states = [
            ['queue_position' => 3] + $queued, ['queue_position' => 2] + $queued, $queued,
            ['status' => 'processing', 'queue_position' => null, 'started_at' => $queued['created_at'] + 5] + $queued, $done,
        ];
        [$c] = Support::client(fn (RequestInterface $r, int $i) => Support::json(200, $states[min($i, count($states) - 1)]));
        $seen = [];
        $out = $c->tasks->wait($queued['id'], ['poll_interval' => 0.01, 'on_update' => function (Task $u) use (&$seen): void {
            $seen[] = $u->status . ':' . ($u->queue_position ?? '-');
        }]);
        $this->assertSame('succeeded', $out->status);
        $this->assertSame(['queued:3', 'queued:2', 'queued:1', 'processing:-', 'succeeded:-'], $seen);

        // run(): a task that never left the queue fails with queue_timeout and is not charged.
        $timedOut = ['status' => 'failed', 'queue_position' => null, 'cost' => '0.0000', 'error' => ['type' => 'rate_limit_error', 'code' => 'queue_timeout',
            'message' => 'The task waited in the queue longer than the maximum queue time and was not started. Nothing was charged.']] + $queued;
        [$c] = Support::client(fn (RequestInterface $r, int $i) => Support::json(200, $i === 0 ? $queued : $timedOut));
        $runSeen = [];
        try {
            $c->tasks->run(['model' => 'v', 'input' => []], ['poll_interval' => 0.01, 'on_update' => function (Task $u) use (&$runSeen): void {
                $runSeen[] = $u->status;
            }]);
            $this->fail('no exception');
        } catch (Exception\TaskFailedException $e) {
            $this->assertSame('queue_timeout', $e->errorCode);
            $this->assertSame('0.0000', $e->task->cost);
        }
        $this->assertSame(['queued', 'failed'], $runSeen);
    }

    public function testWaitPollsAndRunFails(): void
    {
        $queued = Support::fixture('task_create')['response']['body'];
        $done = Support::fixture('task_succeeded')['response']['body'];
        [$c, $m, $sleeps] = Support::client(fn (RequestInterface $r, int $i) => Support::json(200, $i < 2 ? $queued : $done));
        $t = $c->tasks->wait($queued['id'], ['poll_interval' => 0.01]);
        $this->assertSame('succeeded', $t->status);
        $this->assertCount(3, $m->calls);
        $this->assertCount(2, $sleeps);
        // The quote stays beside the charge once the task is terminal; no max_cost_estimate was set.
        // It is an estimate, not a cap, so the charge may differ from it.
        $this->assertNotNull($t->cost);
        $this->assertNotNull($t->cost_estimate);
        $this->assertNull($t->max_cost_estimate);
        $this->assertSame('0.5000', Task::from(['max_cost_estimate' => '0.5000'] + $done)->max_cost_estimate);

        $failed = ['status' => 'failed', 'output' => null, 'cost' => '0.0000', 'error' => ['type' => 'api_error', 'code' => 'generation_failed', 'message' => 'Generation failed.']] + $done;
        [$c, $m] = Support::client(fn () => Support::json(200, $failed));
        try {
            $c->tasks->run(['model' => 'v', 'input' => []]);
            $this->fail('no exception');
        } catch (Exception\TaskFailedException $e) {
            $this->assertSame('generation_failed', $e->errorCode);
            $this->assertSame('0.0000', $e->task->cost);
        }
        $this->assertMatchesRegularExpression('/^wait=\d+$/', $m->calls[0]->getHeaderLine('Prefer'));

        $waiting = Support::fixture('task_queued')['response']['body'];
        [$c] = Support::client(fn () => Support::json(200, $waiting));
        try {
            $c->tasks->wait(Task::from($waiting), ['max_wait' => 0.05, 'poll_interval' => 0.02]);
            $this->fail('no exception');
        } catch (Exception\WaitTimeoutException $e) {
            $this->assertSame($waiting['id'], $e->task->id);
            $this->assertStringContainsString('still queued (position 1)', $e->getMessage());
        }
    }

    public function testDownloadsNeverSendTheKey(): void
    {
        $done = Task::from(Support::fixture('task_succeeded')['response']['body']);
        $redirect = Support::fixture('video_content');
        [$c, $m] = Support::client(fn (RequestInterface $r) => str_ends_with($r->getUri()->getPath(), '/content')
            ? Support::respond($redirect)
            : new Response(200, ['Content-Type' => 'video/mp4'], "\x00\x00\x00\x18ftypmp42"), ['default_headers' => ['X-Secret' => 's']]);
        $path = tempnam(sys_get_temp_dir(), 'mp4');
        $this->assertSame(12, $c->tasks->downloadTo($done, $path));
        $this->assertSame('ftyp', substr((string) file_get_contents($path), 4, 4));
        $this->assertSame($done->outputUrls()[0], (string) $m->calls[0]->getUri());
        $this->assertFalse($m->calls[0]->hasHeader('Authorization'));
        $this->assertFalse($m->calls[0]->hasHeader('X-Secret'));
        $v = $c->videos->downloadContent('task_1', 'thumbnail');
        $this->assertSame('variant=thumbnail', $m->calls[1]->getUri()->getQuery());
        $this->assertTrue($m->calls[1]->hasHeader('Authorization'));
        $this->assertSame($redirect['response']['headers']['Location'], (string) $m->calls[2]->getUri());
        $this->assertFalse($m->calls[2]->hasHeader('Authorization'));
        $this->assertSame(12, strlen($v->contents()));
        $this->assertSame($v->meta, $v->meta());
        $this->expectExceptionMessage('only succeeded');
        $c->tasks->download(Task::from(['status' => 'failed'] + $done->toArray()));
    }

    public function testFailedDownloadNamesOnlyStatusAndHost(): void
    {
        $done = Task::from(Support::fixture('task_succeeded')['response']['body']);
        $host = (string) parse_url($done->outputUrls()[0], PHP_URL_HOST);
        $xml = '<?xml version="1.0"?><Error><Code>NoSuchKey</Code><BucketName>private-bucket</BucketName><Key>results/secret.mp4</Key></Error>';
        foreach ([404 => Exception\NotFoundException::class, 403 => Exception\PermissionDeniedException::class, 503 => Exception\ServiceUnavailableException::class] as $status => $class) {
            [$c, $m] = Support::client(fn () => new Response($status, ['Content-Type' => 'application/xml'], $xml), ['max_retries' => 2]);
            try {
                $c->tasks->download($done);
                $this->fail('no exception');
            } catch (Exception\ApiException $e) {
                $this->assertInstanceOf($class, $e);
                $this->assertSame($status, $e->status);
                $this->assertSame("$status: could not download the file: HTTP $status from $host", $e->getMessage());
                $this->assertStringNotContainsString('bucket', strtolower($e->getMessage()));
                $this->assertNull($e->body);
                $this->assertNull($e->errorCode);
            }
            $this->assertCount($status >= 500 ? 3 : 1, $m->calls);
        }
        // An error from the API itself keeps its envelope.
        [$c] = Support::client(fn () => Support::respond(Support::fixture('error_409_not_cancellable')));
        try {
            $c->videos->downloadContent('task_1');
            $this->fail('no exception');
        } catch (Exception\TaskNotCancellableException $e) {
            $this->assertSame('task_not_cancellable', $e->errorCode);
        }
    }

    public function testOutputUrlsOrder(): void
    {
        $t = Task::from(['output' => ['thumbnail_url' => 'https://c/t.jpg', 'video_url' => 'https://c/v.mp4', 'image_urls' => ['https://c/1.png'], 'seed' => 7]]);
        $this->assertSame(['https://c/v.mp4', 'https://c/1.png', 'https://c/t.jpg'], $t->outputUrls());
        // One file under two names is one result.
        $t = Task::from(['output' => ['thumbnail_url' => 'https://c/f.jpg', 'last_frame_url' => 'https://c/f.jpg', 'image_url' => 'https://c/1.png', 'image_urls' => ['https://c/1.png', 'https://c/2.png']]]);
        $this->assertSame(['https://c/1.png', 'https://c/2.png', 'https://c/f.jpg'], $t->outputUrls());
    }

    public function testVideosCreateListDelete(): void
    {
        [$c, $m] = Support::client(fn (RequestInterface $r) => match ($r->getMethod()) {
            'DELETE' => Support::json(200, ['id' => 'task_1', 'object' => 'video.deleted', 'deleted' => true]),
            'GET' => Support::respond(Support::fixture('video_list')),
            default => Support::respond(Support::fixture('video_create')),
        });
        $v = $c->videos->create(['model' => 'm', 'prompt' => 'fox', 'seconds' => '4'], ['wait' => 10]);
        $this->assertSame('video', $v->object);
        $this->assertSame('wait=10', $m->calls[0]->getHeaderLine('Prefer'));
        $this->assertSame('video', $c->videos->list(['limit' => 1])->data[0]->object);
        $this->assertTrue($c->videos->delete('task_1')->deleted);
        $c->videos->create(['model' => 'm', 'prompt' => 'p', 'input_reference' => new FileInput('png', 'ref.png', 'image/png')]);
        $this->assertStringContainsString('name="input_reference"; filename="ref.png"', $m->bodies[3]);
    }

    public function testFilesUpload(): void
    {
        $created = Support::fixture('file_create')['response']['body'];
        $created['upload']['url'] = 'http://storage.test/up/x.png?X-Amz-Credential=vber%2F20261214%2Fus-east-1&X-Amz-Signature=abc';
        [$c, $m] = Support::client(function (RequestInterface $r, int $i) use ($created) {
            if ($r->getUri()->getHost() === 'storage.test') {
                return new Response(200);
            }
            if ($r->getMethod() === 'POST') {
                return Support::json(200, $created);
            }
            $ready = $i >= 3;
            return Support::json(200, ['status' => $ready ? 'ready' : 'pending', 'url' => $ready ? 'http://api.test/v1/files/x' : null, 'upload' => null] + $created);
        });
        $f = $c->files->upload(new FileInput('hello png', 'fox.png', 'image/png'));
        $this->assertSame('ready', $f->status);
        $reg = $m->json(0);
        $this->assertSame(9, $reg['size']);
        $this->assertSame(hash('sha256', 'hello png'), $reg['sha256']);
        $put = $m->calls[1];
        $this->assertSame('PUT', $put->getMethod());
        $this->assertFalse($put->hasHeader('Authorization'));
        $this->assertSame($created['upload']['url'], (string) $put->getUri());
        $this->assertSame('hello png', $m->bodies[1]);
    }

    public function testFailedUploadNamesOnlyStatusAndHost(): void
    {
        $created = Support::fixture('file_create')['response']['body'];
        $created['upload']['url'] = 'http://storage.test/up/x.png?X-Amz-Signature=abc';
        $xml = '<?xml version="1.0"?><Error><Code>AccessDenied</Code><BucketName>private-bucket</BucketName></Error>';
        [$c] = Support::client(fn (RequestInterface $r) => $r->getUri()->getHost() === 'storage.test'
            ? new Response(403, ['Content-Type' => 'application/xml'], $xml)
            : Support::json(200, $created));
        try {
            $c->files->upload(new FileInput('x', 'x.png', 'image/png'));
            $this->fail('no exception');
        } catch (Exception\PermissionDeniedException $e) {
            $this->assertSame('403: could not upload the file: HTTP 403 to storage.test', $e->getMessage());
            $this->assertNull($e->body);
        }
    }

    public function testStorageOnTheApiHostNameButAnotherPortIsStillStorage(): void
    {
        // A local stack serves the API on localhost:7080 and storage on localhost:59100.
        $body = Support::fixture('task_succeeded')['response']['body'];
        $body['output'] = ['video_url' => 'http://API.test:59100/r/v.mp4'];
        $xml = '<?xml version="1.0"?><Error><Code>NoSuchKey</Code><BucketName>private-bucket</BucketName></Error>';
        [$c] = Support::client(fn () => new Response(404, ['Content-Type' => 'application/xml'], $xml));
        try {
            $c->tasks->download(Task::from($body));
            $this->fail('no exception');
        } catch (Exception\NotFoundException $e) {
            $this->assertSame('404: could not download the file: HTTP 404 from api.test:59100', $e->getMessage());
            $this->assertNull($e->body);
        }
    }

    /** @return iterable<string, array{string, string}> */
    public static function shownHosts(): iterable
    {
        yield 'upper case, default port' => ['HTTPS://CDN.Example:443/x', 'cdn.example'];
        yield 'other port' => ['https://cdn.example:8443/x', 'cdn.example:8443'];
        yield 'http default port' => ['http://CDN.example:80/x', 'cdn.example'];
        yield 'https port on http' => ['http://cdn.example:443/x', 'cdn.example:443'];
        yield 'local storage' => ['http://localhost:59100/x', 'localhost:59100'];
        yield 'ipv6, default port' => ['https://[2001:DB8::1]:443/x', '[2001:db8::1]'];
        yield 'ipv6, other port' => ['http://[2001:db8::1]:8080/x', '[2001:db8::1]:8080'];
        yield 'userinfo' => ['https://user:pw@Storage.Test/x', 'storage.test'];
    }

    /** The host named in a transfer error is the same in every SDK. */
    #[\PHPUnit\Framework\Attributes\DataProvider('shownHosts')]
    public function testTransferErrorsNameTheHostTheSameWayInEverySdk(string $url, string $host): void
    {
        $this->assertSame($host, \Vber\Core\Transport::shownHost($url));
        $body = Support::fixture('task_succeeded')['response']['body'];
        $body['output'] = ['video_url' => $url];
        [$c] = Support::client(fn () => new Response(404, [], '<Error/>'));
        try {
            $c->tasks->download(Task::from($body));
            $this->fail('no exception');
        } catch (Exception\NotFoundException $e) {
            $this->assertSame("404: could not download the file: HTTP 404 from $host", $e->getMessage());
        }
    }

    public function testApiOriginIgnoresCaseAndTheDefaultPort(): void
    {
        $body = Support::fixture('task_succeeded')['response']['body'];
        $body['output'] = ['video_url' => 'HTTP://API.TEST:80/v1/files/f/content'];
        [$c] = Support::client(fn () => Support::json(404, ['error' => ['type' => 'not_found_error', 'code' => 'resource_not_found', 'message' => 'No such file.']]));
        try {
            $c->tasks->download(Task::from($body));
            $this->fail('no exception');
        } catch (Exception\NotFoundException $e) {
            $this->assertSame('resource_not_found', $e->errorCode);
        }
    }

    public function testResultDownloadsFollowRedirectsWithoutTheKey(): void
    {
        $body = Support::fixture('task_succeeded')['response']['body'];
        $body['output'] = ['video_url' => 'https://cdn.test/a/v.mp4?sig=1'];
        [$c, $m] = Support::client(fn (RequestInterface $r) => match ((string) $r->getUri()) {
            'https://cdn.test/a/v.mp4?sig=1' => new Response(302, ['Location' => 'b.mp4']),
            'https://cdn.test/a/b.mp4' => new Response(307, ['Location' => '//mirror.test:8443/c.mp4']),
            'https://mirror.test:8443/c.mp4' => new Response(200, ['Content-Type' => 'video/mp4'], 'mp4'),
            default => new Response(500),
        }, ['default_headers' => ['X-Secret' => 's']]);
        $this->assertSame('mp4', $c->tasks->download(Task::from($body))->contents());
        $this->assertCount(3, $m->calls);
        foreach ($m->calls as $call) {
            $this->assertFalse($call->hasHeader('Authorization'));
            $this->assertFalse($call->hasHeader('X-Secret'));
        }
        // The error names the host that answered, after the redirects.
        [$c] = Support::client(fn (RequestInterface $r) => $r->getUri()->getHost() === 'cdn.test'
            ? new Response(302, ['Location' => 'https://STORAGE.test:443/k'])
            : new Response(403, ['Content-Type' => 'application/xml'], '<Error><BucketName>private-bucket</BucketName></Error>'));
        try {
            $c->tasks->download(Task::from($body));
            $this->fail('no exception');
        } catch (Exception\PermissionDeniedException $e) {
            $this->assertSame('403: could not download the file: HTTP 403 from storage.test', $e->getMessage());
            $this->assertNull($e->body);
        }
        // The video redirect from the API, then a CDN redirect.
        [$c, $m] = Support::client(fn (RequestInterface $r) => match ($r->getUri()->getHost()) {
            'api.test' => new Response(302, ['Location' => 'https://cdn.test/v.mp4']),
            'cdn.test' => new Response(301, ['Location' => 'https://edge.test/v.mp4']),
            default => new Response(200, [], 'mp4'),
        });
        $this->assertSame('mp4', $c->videos->downloadContent('task_1')->contents());
        $this->assertCount(3, $m->calls);
        $this->assertTrue($m->calls[0]->hasHeader('Authorization'));
        $this->assertFalse($m->calls[1]->hasHeader('Authorization'));
        $this->assertFalse($m->calls[2]->hasHeader('Authorization'));
    }

    public function testResultDownloadsStopAfterFiveRedirectsAndRefuseADowngrade(): void
    {
        $body = Support::fixture('task_succeeded')['response']['body'];
        $body['output'] = ['video_url' => 'https://cdn.test/start'];
        [$c, $m] = Support::client(fn (RequestInterface $r, int $i) => new Response(302, ['Location' => "/hop$i"]));
        try {
            $c->tasks->download(Task::from($body));
            $this->fail('no exception');
        } catch (Exception\VberException $e) {
            $this->assertStringContainsString('too many redirects', $e->getMessage());
        }
        $this->assertCount(6, $m->calls);
        [$c, $m] = Support::client(fn () => new Response(302, ['Location' => 'http://cdn.test/plain']));
        try {
            $c->tasks->download(Task::from($body));
            $this->fail('no exception');
        } catch (Exception\VberException $e) {
            $this->assertStringContainsString('from https to http', $e->getMessage());
        }
        $this->assertCount(1, $m->calls);
    }

    public function testFilesUploadRejected(): void
    {
        $created = Support::fixture('file_create')['response']['body'];
        [$c] = Support::client(fn (RequestInterface $r) => $r->getMethod() === 'PUT' ? new Response(200)
            : ($r->getMethod() === 'POST' ? Support::json(200, $created) : Support::json(200, ['status' => 'rejected'] + $created)));
        $this->expectException(Exception\FileRejectedException::class);
        $c->files->upload(new FileInput('x', 'x.png', 'image/png'));
    }

    public function testFilesListWalksThePagesOfTheLibrary(): void
    {
        $first = Support::fixture('file_list');
        $last = ['object' => 'list', 'data' => [['id' => 'file_3', 'object' => 'file', 'expires_at' => 1797903192]], 'next_cursor' => null];
        [$c, $m] = Support::client(fn (RequestInterface $r, int $i) => $i === 0 ? Support::respond($first) : Support::json(200, $last));
        $page = $c->files->list(['limit' => 2]);
        $this->assertSame('GET', $m->calls[0]->getMethod());
        $this->assertSame('/v1/files', $m->calls[0]->getUri()->getPath());
        $this->assertSame('limit=2', $m->calls[0]->getUri()->getQuery());
        $this->assertSame('req_01M9T0SYNTHETIC0000000L03', $page->meta()?->requestId);
        $this->assertCount(2, $page->data);
        $fox = $page->data[0];
        $this->assertInstanceOf(FileObject::class, $fox);
        $this->assertSame(['library', 'characters/fox', ['reference']], [$fox->purpose, $fox->folder, $fox->tags]);
        $this->assertSame('9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08', $fox->sha256);
        $this->assertNull($fox->expires_at);
        $this->assertInstanceOf(FileMedia::class, $fox->media);
        $this->assertSame([8, 8, null, null], [$fox->media->width, $fox->media->height, $fox->media->duration_seconds, $fox->media->fps]);
        $run = $page->data[1];
        $this->assertSame(['', []], [$run->folder, $run->tags]);
        $this->assertSame([1280, 720, 4.0, 24.0], [$run->media->width, $run->media->height, $run->media->duration_seconds, $run->media->fps]);
        $ids = [];
        foreach ($page as $file) {
            $ids[] = $file->id;
        }
        $this->assertSame(['file_01MAB3PDGVF13BC6QRF30W7B7G', 'file_01MAB3PE2KEQ8A6T0V4N9C5XRD', 'file_3'], $ids);
        $this->assertCount(2, $m->calls);
        $this->assertSame('cursor=file_01MAB3PE2KEQ8A6T0V4N9C5XRD&limit=2', $m->calls[1]->getUri()->getQuery());
        // A one-off input still has its expiry.
        $this->assertSame(1797903192, $page->nextPage()?->data[0]->expires_at);

        // An empty folder is the top level and is sent; a filter left out is not.
        [$c, $m] = Support::client(fn () => Support::json(200, $last));
        $c->files->list(['folder' => '', 'recursive' => true, 'type' => 'image', 'tag' => 'reference', 'q' => 'fox front']);
        $this->assertSame('folder=&recursive=true&type=image&tag=reference&q=fox%20front', $m->calls[0]->getUri()->getQuery());
        $c->files->list(['folder' => 'characters/fox', 'recursive' => false]);
        $this->assertSame('folder=characters%2Ffox&recursive=false', $m->calls[1]->getUri()->getQuery());
        $c->files->list();
        $this->assertSame('', $m->calls[2]->getUri()->getQuery());
    }

    public function testFilesUpdateDeleteUsage(): void
    {
        $updated = Support::fixture('file_update');
        [$c, $m] = Support::client(fn (RequestInterface $r) => match (true) {
            $r->getMethod() === 'PATCH' => Support::respond($updated),
            $r->getMethod() === 'DELETE' => Support::respond(Support::fixture('file_delete')),
            default => Support::respond(Support::fixture('file_usage')),
        });
        $id = 'file_01MAB3PDGVF13BC6QRF30W7B7G';
        $f = $c->files->update($id, $updated['request']['body']);
        $this->assertSame('PATCH', $m->calls[0]->getMethod());
        $this->assertSame("/v1/files/$id", $m->calls[0]->getUri()->getPath());
        $this->assertFalse($m->calls[0]->hasHeader('Idempotency-Key'));
        $this->assertSame($updated['request']['body'], $m->json(0));
        $this->assertSame(['fox-front.png', 'characters/approved', ['reference', 'approved']], [$f->filename, $f->folder, $f->tags]);
        // Only the members given are sent; the top level and "no tags" are values.
        $c->files->update($id, ['folder' => '']);
        $this->assertSame('{"folder":""}', $m->bodies[1]);
        $c->files->update($id, ['tags' => []]);
        $this->assertSame('{"tags":[]}', $m->bodies[2]);
        $c->files->update($id, ['filename' => 'a.png']);
        $this->assertSame('{"filename":"a.png"}', $m->bodies[3]);

        $gone = $c->files->delete($id);
        $this->assertInstanceOf(FileDeleted::class, $gone);
        $this->assertSame([$id, 'file.deleted', true], [$gone->id, $gone->object, $gone->deleted]);
        $this->assertSame(['DELETE', "/v1/files/$id"], [$m->calls[4]->getMethod(), $m->calls[4]->getUri()->getPath()]);

        $usage = $c->files->usage();
        $this->assertSame(['GET', '/v1/files/usage'], [$m->calls[5]->getMethod(), $m->calls[5]->getUri()->getPath()]);
        $this->assertSame(['file.usage', 1048644, 1073741824, 2], [$usage->object, $usage->bytes_used, $usage->bytes_limit, $usage->files]);
        $this->assertCount(2, $usage->folders);
        $this->assertInstanceOf(FileUsageFolder::class, $usage->folders[0]);
        $this->assertSame(['', 1, 1048576], [$usage->folders[0]->path, $usage->folders[0]->files, $usage->folders[0]->bytes]);
        $this->assertSame(['characters/fox', 1, 68], [$usage->folders[1]->path, $usage->folders[1]->files, $usage->folders[1]->bytes]);
        $this->assertSame([true, 1797816000, '10.0000', '25.0000', true], [$usage->enabled, $usage->enabled_at, $usage->min_paid, $usage->paid, $usage->eligible]);
    }

    public function testFilesEnable(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('file_enable')));
        $opened = $c->files->enable();
        $this->assertInstanceOf(FileUsage::class, $opened);
        $this->assertSame(['POST', '/v1/files/enable', ''], [$m->calls[0]->getMethod(), $m->calls[0]->getUri()->getPath(), $m->bodies[0]]);
        $this->assertSame(['file.usage', true, 1797816000, '10.0000', '25.0000', true, 0], [$opened->object, $opened->enabled, $opened->enabled_at, $opened->min_paid, $opened->paid, $opened->eligible, $opened->files]);

        // Not paid enough in total: refused, and the message names both amounts.
        [$c] = Support::client(fn () => Support::respond(Support::fixture('error_400_library_not_eligible')));
        try {
            $c->files->enable();
            $this->fail('no exception');
        } catch (Exception\BadRequestException $e) {
            $this->assertSame([400, 'invalid_parameter', null], [$e->status, $e->errorCode, $e->param]);
            $this->assertStringContainsString('$10.0000 in total', $e->getMessage());
        }
    }

    public function testUploadNeverOpensTheLibrary(): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('error_400_library_not_open')));
        try {
            $c->files->upload(new FileInput('hello png', 'fox.png', 'image/png'), options: ['purpose' => 'library']);
            $this->fail('no exception');
        } catch (Exception\BadRequestException $e) {
            $this->assertSame([400, 'invalid_parameter', 'purpose'], [$e->status, $e->errorCode, $e->param]);
        }
        // Opening the library is the account's own act: nothing but the refused create was sent.
        $this->assertCount(1, $m->calls);
        $this->assertSame('/v1/files', $m->calls[0]->getUri()->getPath());
    }

    public function testFileContentIsDownloadedWithoutTheKey(): void
    {
        $redirect = Support::fixture('file_content');
        [$c, $m] = Support::client(fn (RequestInterface $r) => $r->getUri()->getHost() === 'api.test'
            ? Support::respond($redirect)
            : new Response(200, ['Content-Type' => 'image/png'], 'png bytes'), ['default_headers' => ['X-Secret' => 's']]);
        $content = $c->files->downloadContent('file_01MAB3PDGVF13BC6QRF30W7B7G');
        $this->assertSame('png bytes', $content->contents());
        $this->assertSame('image/png', $content->contentType);
        $this->assertCount(2, $m->calls);
        $this->assertSame('http://api.test' . $redirect['request']['path'], (string) $m->calls[0]->getUri());
        $this->assertTrue($m->calls[0]->hasHeader('Authorization'));
        $this->assertSame($redirect['response']['headers']['Location'], (string) $m->calls[1]->getUri());
        $this->assertFalse($m->calls[1]->hasHeader('Authorization'));
        $this->assertFalse($m->calls[1]->hasHeader('X-Secret'));
        $this->assertFalse($m->calls[1]->hasHeader('Idempotency-Key'));

        // The storage redirects once more: followed by the same rules, still without the key.
        [$c, $m] = Support::client(fn (RequestInterface $r) => match ($r->getUri()->getHost()) {
            'api.test' => new Response(302, ['Location' => 'https://storage.test/a/fox.png?sig=1']),
            'storage.test' => new Response(307, ['Location' => '//edge.test/fox.png']),
            default => new Response(200, [], 'png'),
        });
        $this->assertSame('png', $c->files->downloadContent('file_1')->contents());
        $this->assertSame('https://edge.test/fox.png', (string) $m->calls[2]->getUri());
        $this->assertFalse($m->calls[2]->hasHeader('Authorization'));

        // A failure of the storage names only the status and the host.
        [$c] = Support::client(fn (RequestInterface $r) => $r->getUri()->getHost() === 'api.test'
            ? Support::respond($redirect)
            : new Response(403, ['Content-Type' => 'application/xml'], '<Error><BucketName>private-bucket</BucketName></Error>'));
        try {
            $c->files->downloadContent('file_1');
            $this->fail('no exception');
        } catch (Exception\PermissionDeniedException $e) {
            $this->assertSame('403: could not download the file: HTTP 403 from storage.vber.ai', $e->getMessage());
            $this->assertNull($e->body);
        }
    }

    public function testFileContentWithoutARedirect(): void
    {
        // No such file: the API's own 404, with its code and request id; nothing else is requested.
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture('error_404_task')));
        try {
            $c->files->downloadContent('file_missing');
            $this->fail('no exception');
        } catch (Exception\NotFoundException $e) {
            $this->assertSame([404, 'resource_not_found'], [$e->status, $e->errorCode]);
        }
        $this->assertCount(1, $m->calls);
        [$c, $m] = Support::client(fn () => new Response(200, [], 'not a redirect'));
        try {
            $c->files->downloadContent('file_1');
            $this->fail('no exception');
        } catch (Exception\VberException $e) {
            $this->assertSame('expected a redirect to the file, got HTTP 200', $e->getMessage());
        }
        $this->assertCount(1, $m->calls);
    }

    public function testFilesCreateInTheLibrary(): void
    {
        $fx = Support::fixture('file_create_library');
        [$c, $m] = Support::client(fn () => Support::respond($fx));
        $f = $c->files->create($fx['request']['body']);
        $this->assertSame($fx['request']['body'], $m->json(0));
        $this->assertSame(['pending', 'library', 'characters/fox', ['reference']], [$f->status, $f->purpose, $f->folder, $f->tags]);
        $this->assertNull($f->expires_at);
        $this->assertNull($f->media);
        $this->assertSame('PUT', $f->upload->method);

        $full = Support::fixture('error_400_library_full');
        [$c] = Support::client(fn () => Support::respond($full));
        try {
            $c->files->create($full['request']['body']);
            $this->fail('no exception');
        } catch (Exception\BadRequestException $e) {
            $this->assertSame([400, 'invalid_parameter', 'size'], [$e->status, $e->errorCode, $e->param]);
            $this->assertSame('req_01M9T0SYNTHETIC0000000L08', $e->requestId);
        }
    }

    public function testFilesUploadToTheLibrary(): void
    {
        $created = Support::fixture('file_create_library')['response']['body'];
        [$c, $m] = Support::client(function (RequestInterface $r, int $i) use ($created) {
            if ($r->getUri()->getHost() === 'storage.vber.ai') {
                return new Response(200);
            }
            if ($r->getMethod() === 'POST') {
                return Support::json(200, $created);
            }
            unset($created['upload']);
            return Support::json(200, ['status' => $i >= 3 ? 'ready' : 'pending'] + $created);
        }, ['default_headers' => ['X-Secret' => 's']]);
        $f = $c->files->upload(new FileInput('hello png', 'fox.png', 'image/png'), options: ['purpose' => 'library', 'folder' => 'characters/fox', 'tags' => ['reference'], 'idempotency_key' => 'k1']);
        $this->assertSame(['ready', 'library'], [$f->status, $f->purpose]);
        $this->assertSame([
            'filename' => 'fox.png', 'content_type' => 'image/png', 'size' => 9, 'sha256' => hash('sha256', 'hello png'),
            'purpose' => 'library', 'folder' => 'characters/fox', 'tags' => ['reference'],
        ], $m->json(0));
        $this->assertSame('k1', $m->calls[0]->getHeaderLine('Idempotency-Key'));
        $put = $m->calls[1];
        $this->assertSame(['PUT', $created['upload']['url'], 'hello png'], [$put->getMethod(), (string) $put->getUri(), $m->bodies[1]]);
        $this->assertFalse($put->hasHeader('Authorization'));
        $this->assertFalse($put->hasHeader('X-Secret'));
        $this->assertSame(['GET', 'GET'], [$m->calls[2]->getMethod(), $m->calls[3]->getMethod()]);
        $this->assertCount(4, $m->calls);
    }

    public function testFilesUploadTheLibraryAlreadyHolds(): void
    {
        $fx = Support::fixture('file_create_duplicate');
        [$c, $m] = Support::client(fn () => Support::respond($fx));
        $f = $c->files->upload(new FileInput('hello png', 'fox.png', 'image/png'), options: ['purpose' => 'library', 'folder' => 'characters/fox', 'tags' => ['reference']]);
        $this->assertCount(1, $m->calls);
        $this->assertSame('POST', $m->calls[0]->getMethod());
        $this->assertSame(['file_01MAB3PDGVF13BC6QRF30W7B7G', 'ready'], [$f->id, $f->status]);
        $this->assertSame(8, $f->media->width);

        // Held but not checked yet: nothing is sent, the file is waited for.
        $pending = ['status' => 'pending', 'url' => null] + $fx['response']['body'];
        [$c, $m] = Support::client(fn (RequestInterface $r) => Support::json(200, $r->getMethod() === 'POST' ? $pending : $fx['response']['body']));
        $this->assertSame('ready', $c->files->upload(new FileInput('hello png', 'fox.png', 'image/png'), options: ['purpose' => 'library'])->status);
        $this->assertSame(['POST', 'GET'], array_map(static fn (RequestInterface $r) => $r->getMethod(), $m->calls));
        [$c, $m] = Support::client(fn () => Support::json(200, $pending));
        $this->assertSame('pending', $c->files->upload(new FileInput('hello png', 'fox.png', 'image/png'), false, options: ['purpose' => 'library'])->status);
        $this->assertCount(1, $m->calls);
    }

    public function testOneOffUploadIsUnchanged(): void
    {
        $created = Support::fixture('file_create')['response']['body'];
        [$c, $m] = Support::client(fn (RequestInterface $r) => match ($r->getMethod()) {
            'POST' => Support::json(200, $created),
            'PUT' => new Response(200),
            default => Support::json(200, ['status' => 'ready'] + $created),
        });
        $c->files->upload(new FileInput('hello png', 'fox.png', 'image/png'));
        $this->assertSame(['filename', 'content_type', 'size', 'sha256'], array_keys($m->json(0)));
        $this->assertSame('{"filename":"fox.png","content_type":"image/png","size":9,"sha256":"' . hash('sha256', 'hello png') . '"}', $m->bodies[0]);

        // A one-off input answered without upload instructions stays an error.
        unset($created['upload']);
        [$c, $m] = Support::client(fn () => Support::json(200, ['status' => 'ready'] + $created));
        try {
            $c->files->upload(new FileInput('hello png', 'fox.png', 'image/png'));
            $this->fail('no exception');
        } catch (Exception\VberException $e) {
            $this->assertSame('the file has no upload instructions', $e->getMessage());
        }
        $this->assertCount(1, $m->calls);
    }
}
