<?php

declare(strict_types=1);

namespace Vber;

use Psr\Http\Message\StreamInterface;
use Vber\Object\ResponseMeta;

/** A binary body (speech audio, a downloaded result file), streamed. */
final class BinaryResponse
{
    public function __construct(
        public readonly StreamInterface $body,
        public readonly ?string $contentType,
        public readonly ResponseMeta $meta,
    ) {
    }

    /** The request id, X-Cost and rate-limit facts of the response. */
    public function meta(): ResponseMeta
    {
        return $this->meta;
    }

    /** The whole body as a string. */
    public function contents(): string
    {
        return (string) $this->body;
    }

    /**
     * Streams the body to a file; returns the bytes written. The file appears (or replaces the one
     * there) only when it is complete: until then the bytes are in a temporary file beside it.
     */
    public function saveTo(string $path): int
    {
        try {
            // A stream (php://output) or a device cannot be replaced by a rename.
            if (str_contains($path, '://') || (file_exists($path) && !is_file($path))) {
                return $this->copyTo($path, $path);
            }
            $target = is_link($path) ? (realpath($path) ?: $path) : $path;
            $part = $target . '.' . bin2hex(random_bytes(6)) . '.part';
            try {
                $n = $this->copyTo($part, $path);
                if (is_file($target)) {
                    @chmod($part, (int) fileperms($target) & 0777);
                }
                if (!@rename($part, $target)) {
                    throw new Exception\VberException("cannot write $path");
                }
                return $n;
            } finally {
                if (is_file($part)) {
                    @unlink($part);
                }
            }
        } finally {
            $this->body->close();
        }
    }

    private function copyTo(string $file, string $shown): int
    {
        $fh = @fopen($file, 'wb');
        if ($fh === false) {
            throw new Exception\VberException("cannot write $shown");
        }
        $n = 0;
        try {
            while (!$this->body->eof()) {
                $chunk = $this->body->read(65536);
                if (@fwrite($fh, $chunk) !== strlen($chunk)) {
                    throw new Exception\VberException("cannot write $shown");
                }
                $n += strlen($chunk);
            }
        } finally {
            fclose($fh);
        }
        return $n;
    }
}
