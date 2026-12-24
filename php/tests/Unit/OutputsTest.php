<?php

declare(strict_types=1);

namespace Vber\Tests\Unit;

use Nyholm\Psr7\Response;
use PHPUnit\Framework\TestCase;
use Psr\Http\Message\RequestInterface;
use Vber\Exception;
use Vber\FileInput;
use Vber\Object\OutputFile;
use Vber\Object\SavedFile;
use Vber\Object\Task;
use Vber\Tests\Support;
use Vber\Webhooks;

/** Results of several files: what each file is, the names they are saved under, and saving them all. */
final class OutputsTest extends TestCase
{
    private string $dir;

    protected function setUp(): void
    {
        $this->dir = sys_get_temp_dir() . '/vber-outputs-' . bin2hex(random_bytes(6));
    }

    protected function tearDown(): void
    {
        foreach (glob($this->dir . '/*/*') ?: [] as $f) {
            unlink($f);
        }
        array_map('rmdir', glob($this->dir . '/*') ?: []);
        is_dir($this->dir) && rmdir($this->dir);
    }

    /** @return iterable<string, array{array<string, mixed>}> */
    public static function cases(): iterable
    {
        foreach (Support::fixture('output_files')['cases'] as $case) {
            yield $case['name'] => [$case];
        }
    }

    /** @param array<string, mixed> $fields */
    private static function task(mixed $output, array $fields = []): Task
    {
        return Task::from($fields + ['output' => $output] + Support::fixture('task_succeeded')['response']['body']);
    }

    /** @return array<string, mixed> */
    private static function objSet(string $query = ''): array
    {
        foreach (self::cases() as $name => [$case]) {
            if (str_starts_with($name, 'an OBJ')) {
                foreach ($case['output']['outputs'] as &$entry) {
                    $entry['url'] .= $query;
                }
                $case['output']['model_url'] .= $query;
                return $case;
            }
        }
        throw new \LogicException('no OBJ case');
    }

    /**
     * @dataProvider cases
     * @param array<string, mixed> $case
     */
    public function testEveryFileOnceWithASafeName(array $case): void
    {
        $task = self::task($case['output']);
        $this->assertSame($case['files'], array_map(static fn (OutputFile $f): array => get_object_vars($f), $task->outputFiles()));
        $this->assertSame(array_column($case['files'], 'url'), $task->outputUrls());
        $names = array_map(static fn (OutputFile $f): string => strtolower($f->filename), $task->outputFiles());
        $this->assertSame($names, array_values(array_unique($names)));
        $this->assertSame([], preg_grep('#[/\\\\]|^\.#', $names));
    }

    public function testAWebhookEventCarriesTheSameFiles(): void
    {
        $body = (string) json_encode(['id' => 'evt_1', 'object' => 'event', 'type' => 'task.succeeded', 'created_at' => 1, 'data' => self::task(self::objSet()['output'])]);
        $task = (new Webhooks('whsec_x'))->verify($body, Webhooks::sign($body, 'whsec_x'))->task();
        $this->assertSame(array_column(self::objSet()['files'], 'filename'), array_column($task->outputFiles(), 'filename'));
    }

    public function testASetOpensFromItsFolder(): void
    {
        $sets = array_filter(array_column(iterator_to_array(self::cases()), 0), static fn (array $c): bool => isset($c['references']));
        $this->assertCount(2, $sets);
        foreach ($sets as $case) {
            $types = array_column($case['output']['outputs'], 'content_type', 'url');
            [$c] = Support::client(fn (RequestInterface $r) => new Response(200, ['Content-Type' => $types[(string) $r->getUri()]], $case['bodies'][(string) $r->getUri()]));
            $task = self::task($case['output'], ['id' => 'task_' . count($case['files'])]);
            foreach ($c->tasks->downloadAll($task, $this->dir) as $saved) {
                $this->assertSame($saved->file->size, $saved->bytes);
            }
            foreach ($case['references'] as $ref) {
                $this->assertStringContainsString($ref['says'], (string) file_get_contents("$this->dir/$task->id/{$ref['in']}"));
                $this->assertFileExists("$this->dir/$task->id/{$ref['finds']}");
            }
        }
    }

    public function testDownloadAllKeepsTheNamesOfASetAndSkipsWhatIsThere(): void
    {
        [$c, $m] = Support::client(fn (RequestInterface $r) => new Response(200, [], $r->getUri()->getPath()), ['default_headers' => ['X-Secret' => 's']]);
        $task = self::task(self::objSet()['output']);
        $folder = "$this->dir/$task->id";
        $saved = $c->tasks->downloadAll($task, $this->dir);
        $this->assertSame(array_map(static fn (string $n): string => "$folder/$n", array_column(self::objSet()['files'], 'filename')), array_column($saved, 'path'));
        $this->assertSame('/r7d/d2/model.mtl', file_get_contents("$folder/model.mtl"));
        $this->assertSame(17, $saved[1]->bytes);
        foreach ($m->calls as $call) {
            $this->assertFalse($call->hasHeader('Authorization') || $call->hasHeader('X-Secret'));
        }
        $again = $c->tasks->downloadAll($task, "$this->dir/");
        $this->assertSame([true], array_values(array_unique(array_column($again, 'skipped'))));
        $this->assertCount(5, $m->calls);
    }

    public function testOneFailedFileLeavesTheOthersAndTheNextCallFetchesOnlyIt(): void
    {
        $task = self::task(self::objSet()['output']);
        $broken = true;
        [$c, $m] = Support::client(function (RequestInterface $r) use (&$broken, $task) {
            $path = $r->getUri()->getPath();
            return match (true) {
                str_starts_with($path, '/v1/tasks/') => Support::json(200, $task->toArray()),
                $broken && preg_match('/model\.mtl$|normal\.png$/', $path) === 1 => new Response(404),
                default => new Response(200, [], 'x'),
            };
        });
        try {
            $c->tasks->downloadAll($task, $this->dir);
            $this->fail('no exception');
        } catch (Exception\DownloadException $e) {
            $this->assertSame(['model.mtl', 'model_normal.png'], array_map(static fn (array $f): string => $f['file']->filename, $e->failed));
            $this->assertInstanceOf(Exception\NotFoundException::class, $e->failed[0]['error']);
            $this->assertCount(3, $e->saved);
            $this->assertSame($task->id, $e->taskId);
            $this->assertStringContainsString('2 of 5 files', $e->getMessage());
            $this->assertStringContainsString('model.mtl: 404: could not download the file', $e->getMessage());
        }
        $this->assertCount(6, $m->calls, 'the links did not change: the task is read again once');
        $broken = false;
        $saved = $c->tasks->downloadAll($task, $this->dir);
        $this->assertSame([true, false, true, false, true], array_column($saved, 'skipped'));
        $this->assertCount(8, $m->calls);
    }

    public function testAnExpiredLinkIsRenewed(): void
    {
        [$c, $m] = Support::client(fn (RequestInterface $r) => match (true) {
            str_starts_with($r->getUri()->getPath(), '/v1/tasks/') => Support::json(200, self::task(self::objSet('?sig=new')['output'])->toArray()),
            default => new Response($r->getUri()->getQuery() === 'sig=new' ? 200 : 403, [], 'x'),
        });
        $saved = $c->tasks->downloadAll(self::task(self::objSet('?sig=old')['output']), $this->dir);
        $this->assertCount(5, $saved);
        $this->assertSame([], array_filter($saved, static fn (SavedFile $s): bool => !str_ends_with($s->file->url, 'sig=new')));
        $this->assertCount(1 + 1 + 5, $m->calls);
    }

    public function testAFileWithoutAnExtensionGetsThatOfItsType(): void
    {
        [$c] = Support::client(fn () => new Response(200, ['Content-Type' => 'model/gltf-binary; x=1'], 'glTF'));
        $task = self::task(['model_url' => 'https://cdn.vber.ai/r7d/a/output']);
        $this->assertSame('model.glb', basename($c->tasks->downloadAll($task, $this->dir)[0]->path));
        $this->assertTrue($c->tasks->downloadAll($task, $this->dir)[0]->skipped);
    }

    public function testNothingToDownloadIsSaid(): void
    {
        [$c, $m] = Support::client(fn () => new Response(500));
        $output = self::objSet()['output'];
        foreach ([
            'they have expired' => self::task(null, ['output_expired' => true]),
            'no result files' => self::task(['text' => '{}']),
            'only succeeded' => self::task($output, ['status' => 'failed']),
            'not a task id' => self::task($output, ['id' => '../../up']),
        ] as $message => $task) {
            try {
                $c->tasks->downloadAll($task, $this->dir);
                $this->fail('no exception');
            } catch (Exception\VberException $e) {
                $this->assertStringContainsString($message, $e->getMessage());
            }
        }
        $this->assertCount(0, $m->calls);
        $this->assertDirectoryDoesNotExist($this->dir);
    }

    public function testUploadsDeclareTheTypesTheApiKnows(): void
    {
        $this->assertSame(
            ['model/gltf-binary', 'model/obj', 'application/pdf', 'text/markdown'],
            array_map(FileInput::guess(...), ['a.GLB', 'a.obj', 'a.pdf', 'a.md']),
        );
    }
}
