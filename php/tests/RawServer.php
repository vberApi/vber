<?php

declare(strict_types=1);

namespace Vber\Tests;

/** Real connections that are cut or stall while the body is read: what a mock client cannot show. */
final class RawServer
{
    public readonly string $url;
    /** @var resource */
    private $process;
    private readonly string $script;
    private readonly string $log;

    /** @param list<array{raw: string, stall: bool, delay?: float}> $replies the last one answers every further request */
    public function __construct(array $replies)
    {
        $this->script = (string) tempnam(sys_get_temp_dir(), 'raw');
        $this->log = (string) tempnam(sys_get_temp_dir(), 'raw');
        file_put_contents($this->script, json_encode(array_map(static fn ($r) => ['raw' => base64_encode($r['raw'])] + $r, $replies)));
        $this->process = proc_open([PHP_BINARY, __DIR__ . '/raw_server.php', $this->script, $this->log], [1 => ['pipe', 'w']], $pipes);
        $this->url = 'http://127.0.0.1:' . trim((string) fgets($pipes[1]));
    }

    public function __destruct()
    {
        proc_terminate($this->process, 9);
        proc_close($this->process);
        unlink($this->script);
        unlink($this->log);
    }

    /** @return list<string> the raw requests */
    public function requests(): array
    {
        return array_map(static fn ($l) => json_decode($l, true), file($this->log, FILE_IGNORE_NEW_LINES) ?: []);
    }

    /** @return array{raw: string, stall: bool} */
    public static function reply(string $body, string $type = 'application/json', int $status = 200, int $missing = 0, bool $stall = false): array
    {
        $length = strlen($body) + $missing;
        return ['raw' => "HTTP/1.1 $status X\r\nContent-Type: $type\r\nContent-Length: $length\r\nConnection: close\r\n\r\n$body", 'stall' => $stall];
    }
}
