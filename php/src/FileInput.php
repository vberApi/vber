<?php

declare(strict_types=1);

namespace Vber;

/** Binary input for multipart parameters and uploads. */
final class FileInput
{
    public function __construct(
        public readonly string $contents,
        public readonly string $filename = 'file',
        public readonly ?string $contentType = null,
    ) {
    }

    /** Reads a local file; the MIME type is guessed from the extension when not given. */
    public static function fromPath(string $path, ?string $contentType = null): self
    {
        $data = @file_get_contents($path);
        if ($data === false) {
            throw new Exception\VberException("cannot read $path");
        }
        return new self($data, basename($path), $contentType ?? self::guess($path));
    }

    public static function guess(string $name): ?string
    {
        return [
            'png' => 'image/png', 'jpg' => 'image/jpeg', 'jpeg' => 'image/jpeg', 'webp' => 'image/webp', 'gif' => 'image/gif',
            'mp4' => 'video/mp4', 'mov' => 'video/quicktime', 'webm' => 'video/webm',
            'mp3' => 'audio/mpeg', 'wav' => 'audio/wav', 'm4a' => 'audio/mp4', 'ogg' => 'audio/ogg', 'flac' => 'audio/flac',
        ][strtolower(pathinfo($name, PATHINFO_EXTENSION))] ?? null;
    }
}
