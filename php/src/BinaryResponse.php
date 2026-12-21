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

    /** Streams the body to a file; returns the bytes written. */
    public function saveTo(string $path): int
    {
        $fh = fopen($path, 'wb');
        if ($fh === false) {
            throw new Exception\VberException("cannot write $path");
        }
        $n = 0;
        try {
            while (!$this->body->eof()) {
                $chunk = $this->body->read(65536);
                $n += (int) fwrite($fh, $chunk);
            }
        } finally {
            fclose($fh);
            $this->body->close();
        }
        return $n;
    }
}
