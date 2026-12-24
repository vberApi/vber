<?php

declare(strict_types=1);

namespace Vber;

/** Binary input for multipart parameters and uploads. */
final class FileInput
{
    /** The MIME type of each file extension the API takes or returns. */
    public const TYPES = [
        'png' => 'image/png', 'jpg' => 'image/jpeg', 'jpeg' => 'image/jpeg', 'webp' => 'image/webp', 'gif' => 'image/gif',
        'avif' => 'image/avif', 'svg' => 'image/svg+xml',
        'mp4' => 'video/mp4', 'mov' => 'video/quicktime', 'webm' => 'video/webm',
        'mp3' => 'audio/mpeg', 'wav' => 'audio/wav', 'm4a' => 'audio/mp4', 'ogg' => 'audio/ogg', 'flac' => 'audio/flac', 'aac' => 'audio/aac',
        'glb' => 'model/gltf-binary', 'gltf' => 'model/gltf+json', 'fbx' => 'model/fbx', 'obj' => 'model/obj', 'mtl' => 'model/mtl',
        'stl' => 'model/stl', 'usdz' => 'model/vnd.usdz+zip', '3mf' => 'model/3mf', 'ply' => 'model/ply', 'splat' => 'model/splat',
        'blend' => 'application/x-blender', 'zip' => 'application/zip', 'json' => 'application/json',
        'pdf' => 'application/pdf', 'txt' => 'text/plain', 'md' => 'text/markdown', 'csv' => 'text/csv',
        'docx' => 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
        'pptx' => 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
        'xlsx' => 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
    ];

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
        return self::TYPES[strtolower(pathinfo($name, PATHINFO_EXTENSION))] ?? null;
    }
}
