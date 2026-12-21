<?php

declare(strict_types=1);

namespace Vber\Core;

use Psr\Http\Message\StreamInterface;

/**
 * Incremental server-sent-event parser (WHATWG rules: CRLF/LF/CR, multi-line data, comments).
 *
 * @internal
 */
final class Sse
{
    private string $buffer = '';
    private ?string $event = null;
    private ?string $id = null;
    /** @var list<string> */
    private array $data = [];

    /** @return \Generator<int, array{event: ?string, data: string, id: ?string}> */
    public static function events(StreamInterface $stream): \Generator
    {
        $parser = new self();
        while (!$stream->eof()) {
            $chunk = $stream->read(8192);
            if ($chunk === '') {
                continue;
            }
            yield from $parser->feed($chunk);
        }
        yield from $parser->close();
    }

    /** @return list<array{event: ?string, data: string, id: ?string}> */
    public function feed(string $chunk): array
    {
        $this->buffer .= $chunk;
        return $this->lines(false);
    }

    /** @return list<array{event: ?string, data: string, id: ?string}> */
    public function close(): array
    {
        $out = $this->lines(true);
        if ($this->buffer !== '') {
            $this->field($this->buffer);
            $this->buffer = '';
        }
        $ev = $this->flush();
        if ($ev !== null) {
            $out[] = $ev;
        }
        return $out;
    }

    /** @return list<array{event: ?string, data: string, id: ?string}> */
    private function lines(bool $final): array
    {
        $out = [];
        while (preg_match('/\r\n|\r|\n/', $this->buffer, $m, PREG_OFFSET_CAPTURE) === 1) {
            $pos = $m[0][1];
            $sep = $m[0][0];
            if ($sep === "\r" && $pos === strlen($this->buffer) - 1 && !$final) {
                break; // may be the first half of CRLF
            }
            $line = substr($this->buffer, 0, $pos);
            $this->buffer = (string) substr($this->buffer, $pos + strlen($sep));
            if ($line === '') {
                $ev = $this->flush();
                if ($ev !== null) {
                    $out[] = $ev;
                }
            } else {
                $this->field($line);
            }
        }
        return $out;
    }

    private function field(string $line): void
    {
        if ($line[0] === ':') {
            return;
        }
        $parts = explode(':', $line, 2);
        $value = $parts[1] ?? '';
        if (str_starts_with($value, ' ')) {
            $value = substr($value, 1);
        }
        match ($parts[0]) {
            'data' => $this->data[] = $value,
            'event' => $this->event = $value,
            'id' => $this->id = $value,
            default => null,
        };
    }

    /** @return array{event: ?string, data: string, id: ?string}|null */
    private function flush(): ?array
    {
        if ($this->data === [] && $this->event === null) {
            return null;
        }
        $ev = ['event' => $this->event, 'data' => implode("\n", $this->data), 'id' => $this->id];
        $this->event = null;
        $this->data = [];
        return $ev;
    }
}
