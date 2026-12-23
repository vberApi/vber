<?php

declare(strict_types=1);

namespace Vber\Core;

use Psr\Http\Message\StreamInterface;
use Vber\Exception\ConnectionException;
use Vber\Exception\TimeoutException;
use Vber\Exception\VberException;

/**
 * A response body whose failed reads are the SDK's connection errors: PSR-18 clients that hand the
 * body over unread report a connection lost or stalled after the headers as a plain RuntimeException.
 *
 * @internal
 */
final class ResponseBody implements StreamInterface
{
    private bool $closed = false;

    public function __construct(private readonly StreamInterface $inner, private readonly string $host, private readonly ?string $key = null)
    {
    }

    public function read(int $length): string
    {
        $this->assertOpen();
        try {
            return $this->inner->read($length);
        } catch (\RuntimeException $e) {
            // The client's own message can name the whole (pre-signed) URL: it stays on the previous exception.
            $lost = Transport::isTimeout($e)
                ? new TimeoutException("no data from {$this->host} within the timeout while reading the response", 0, $e)
                : new ConnectionException("the connection to {$this->host} was lost while reading the response", 0, $e);
            throw $lost->forKey($this->key);
        }
    }

    public function getContents(): string
    {
        $this->assertOpen();
        $out = '';
        while (!$this->inner->eof()) {
            $out .= $this->read(65536);
        }
        return $out;
    }

    public function __toString(): string
    {
        if ($this->inner->isSeekable()) {
            $this->inner->rewind();
        }
        return $this->getContents();
    }

    public function close(): void
    {
        $this->closed = true;
        $this->inner->close();
    }

    /** @return resource|null */
    public function detach()
    {
        $this->closed = true;
        return $this->inner->detach();
    }

    public function getSize(): ?int
    {
        return $this->inner->getSize();
    }

    public function tell(): int
    {
        return $this->inner->tell();
    }

    public function eof(): bool
    {
        return $this->inner->eof();
    }

    public function isSeekable(): bool
    {
        return $this->inner->isSeekable();
    }

    public function seek(int $offset, int $whence = SEEK_SET): void
    {
        $this->inner->seek($offset, $whence);
    }

    public function rewind(): void
    {
        $this->inner->rewind();
    }

    public function isWritable(): bool
    {
        return $this->inner->isWritable();
    }

    public function write(string $string): int
    {
        return $this->inner->write($string);
    }

    public function isReadable(): bool
    {
        return $this->inner->isReadable();
    }

    public function getMetadata(?string $key = null)
    {
        return $this->inner->getMetadata($key);
    }

    private function assertOpen(): void
    {
        if ($this->closed) {
            throw new VberException('the response body is already closed');
        }
    }
}
