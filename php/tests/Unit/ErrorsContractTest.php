<?php

declare(strict_types=1);

namespace Vber\Tests\Unit;

use PHPUnit\Framework\Attributes\DataProvider;
use PHPUnit\Framework\TestCase;
use Vber\Core\Errors;
use Vber\Exception;
use Vber\Tests\Support;

final class ErrorsContractTest extends TestCase
{
    /** @return list<array{string, class-string, int, string, string}> */
    public static function recorded(): array
    {
        return [
            ['error_401', Exception\AuthenticationException::class, 401, 'authentication_error', 'invalid_api_key'],
            ['error_404_model', Exception\NotFoundException::class, 404, 'not_found_error', 'model_not_found'],
            ['error_404_model_retired', Exception\ModelRetiredException::class, 404, 'not_found_error', 'model_retired'],
            ['error_404_model_retired_no_replacement', Exception\ModelRetiredException::class, 404, 'not_found_error', 'model_retired'],
            ['error_404_task', Exception\NotFoundException::class, 404, 'not_found_error', 'resource_not_found'],
            ['error_400', Exception\BadRequestException::class, 400, 'invalid_request_error', 'invalid_parameter'],
            ['error_400_library_full', Exception\BadRequestException::class, 400, 'invalid_request_error', 'invalid_parameter'],
            ['error_400_library_not_open', Exception\BadRequestException::class, 400, 'invalid_request_error', 'invalid_parameter'],
            ['error_400_library_not_eligible', Exception\BadRequestException::class, 400, 'invalid_request_error', 'invalid_parameter'],
            ['error_402_max_cost_estimate', Exception\MaxCostEstimateExceededException::class, 402, 'billing_error', 'max_cost_estimate_exceeded'],
            ['error_429', Exception\RateLimitException::class, 429, 'rate_limit_error', 'concurrency_limit_exceeded'],
            ['error_429_queue_full', Exception\QueueFullException::class, 429, 'rate_limit_error', 'queue_full'],
            ['error_409_not_cancellable', Exception\TaskNotCancellableException::class, 409, 'conflict_error', 'task_not_cancellable'],
            ['error_503', Exception\ServiceUnavailableException::class, 503, 'api_error', 'service_unavailable'],
            ['error_messages_404', Exception\NotFoundException::class, 404, 'not_found_error', 'model_not_found'],
        ];
    }

    #[DataProvider('recorded')]
    public function testRecordedErrors(string $name, string $class, int $status, string $type, string $code): void
    {
        $fx = Support::fixture($name);
        [$c] = Support::client(fn () => Support::respond($fx));
        try {
            $c->account->retrieve();
            $this->fail('no exception');
        } catch (Exception\ApiException $e) {
            $this->assertInstanceOf($class, $e);
            $this->assertInstanceOf(Exception\VberException::class, $e);
            $this->assertSame([$status, $type, $code], [$e->status, $e->type, $e->errorCode]);
            $this->assertSame($fx['response']['headers']['X-Request-Id'], $e->requestId);
        }
    }

    public function testEveryCatalogueCodeMaps(): void
    {
        $spec = json_decode((string) file_get_contents(__DIR__ . '/../../../spec/openapi.json'), true);
        $byStatus = [
            400 => Exception\BadRequestException::class, 401 => Exception\AuthenticationException::class,
            402 => Exception\BillingException::class, 403 => Exception\PermissionDeniedException::class,
            404 => Exception\NotFoundException::class, 409 => Exception\ConflictException::class,
            422 => Exception\UnprocessableEntityException::class, 429 => Exception\RateLimitException::class,
            500 => Exception\InternalServerException::class, 502 => Exception\GenerationFailedException::class,
            503 => Exception\ServiceUnavailableException::class, 504 => Exception\GatewayTimeoutException::class,
        ];
        $special = [
            'max_cost_estimate_exceeded' => Exception\MaxCostEstimateExceededException::class,
            'idempotency_key_reused' => Exception\IdempotencyKeyReusedException::class,
            'content_rejected' => Exception\ContentRejectedException::class,
            'input_unprocessable' => Exception\InputUnprocessableException::class,
            'task_not_cancellable' => Exception\TaskNotCancellableException::class,
            'queue_full' => Exception\QueueFullException::class,
            'model_retired' => Exception\ModelRetiredException::class,
        ];
        $n = 0;
        foreach ($spec['x-error-catalog'] as $row) {
            foreach ($row['codes'] as $code) {
                $body = ['error' => ['type' => $row['type'], 'code' => $code, 'message' => 'm', 'request_id' => 'req_x']];
                foreach ([Errors::make($row['status'], $body), Errors::make(null, $body)] as $e) {
                    $this->assertInstanceOf($byStatus[$row['status']], $e, $code);
                    if (isset($special[$code])) {
                        $this->assertInstanceOf($special[$code], $e, $code);
                    }
                }
                $n++;
            }
        }
        $this->assertSame(30, $n);
        $this->assertInstanceOf(Exception\BillingException::class, Errors::make(402, ['error' => ['code' => 'new', 'message' => 'x']]));
        $teapot = Errors::make(418, 'teapot');
        $this->assertSame(Exception\ApiException::class, $teapot::class);
        $this->assertSame('418: teapot', $teapot->getMessage());
    }

    /** @return list<array{string, ?string}> */
    public static function retired(): array
    {
        return [['error_404_model_retired', 'seedance-2-5'], ['error_404_model_retired_no_replacement', null]];
    }

    #[DataProvider('retired')]
    public function testModelRetiredNamesWhenAndWhatReplacesIt(string $name, ?string $replacement): void
    {
        [$c, $m] = Support::client(fn () => Support::respond(Support::fixture($name)), ['max_retries' => 2]);
        try {
            $c->tasks->create(['model' => 'seedance-1-0-pro-fast', 'input' => []]);
            $this->fail('no exception');
        } catch (Exception\NotFoundException $e) {
            $this->assertInstanceOf(Exception\ModelRetiredException::class, $e);
            $this->assertSame(1799625600, $e->retiredAt());
            $this->assertSame($replacement, $e->replacement());
            $this->assertSame(['retired_at' => 1799625600, 'replacement' => $replacement], $e->details);
            $this->assertStringContainsString('was retired on 2027-01-11', $e->getMessage());
        }
        $this->assertCount(1, $m->calls, 'a 404 is not retried');
    }

    public function testModelRetiredWithoutDetailsReadsAsNull(): void
    {
        $bare = Errors::make(404, ['error' => ['type' => 'not_found_error', 'code' => 'model_retired', 'message' => 'm']]);
        $this->assertInstanceOf(Exception\ModelRetiredException::class, $bare);
        $this->assertNull($bare->retiredAt());
        $this->assertNull($bare->replacement());
    }

    /** Every property of the schemas the SDK types is declared on its class (@property-read). */
    public function testObjectsDocumentSchemaProperties(): void
    {
        $spec = json_decode((string) file_get_contents(__DIR__ . '/../../../spec/openapi.json'), true)['schemas'];
        $map = [
            'Quote' => 'Quote', 'TaskError' => 'TaskError', 'Task' => 'Task', 'TaskList' => 'TaskList',
            'ChatCompletion' => 'ChatCompletion', 'ChatCompletionChunk' => 'ChatCompletionChunk',
            'EmbeddingsResponse' => 'EmbeddingsResponse', 'ImagesResponse' => 'ImagesResponse',
            'TranscriptionResponse' => 'TranscriptionResponse', 'Model' => 'Model', 'ModelList' => 'ModelList',
            'Account' => 'Account', 'ConcurrencyCategoryPool' => 'ConcurrencyPool', 'ConcurrencyModelPool' => 'ConcurrencyPool',
            'File' => 'FileObject', 'FileMedia' => 'FileMedia', 'FileList' => 'FileList', 'FileDeleted' => 'FileDeleted',
            'FileUsage' => 'FileUsage', 'Video' => 'Video', 'VideoList' => 'VideoList',
            'VideoDeleted' => 'VideoDeleted', 'TaskEvent' => 'WebhookEvent',
        ];
        foreach ($map as $schema => $class) {
            $doc = (string) (new \ReflectionClass('Vber\\Object\\' . $class))->getDocComment();
            foreach (array_keys($spec[$schema]['properties']) as $prop) {
                $this->assertMatchesRegularExpression('/@property-read \S+ \$' . preg_quote($prop, '/') . '\b/', $doc, "$class lacks $prop of $schema");
            }
        }
    }
}
