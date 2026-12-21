<?php

declare(strict_types=1);

namespace Vber\Core;

use Vber\FileInput;

/**
 * multipart/form-data encoder.
 *
 * @internal
 */
final class Multipart
{
    /**
     * @param array<string, mixed> $fields text fields (arrays and objects as JSON, booleans as true/false)
     * @param array<string, list<FileInput>> $files
     * @return array{0: string, 1: string} body and content type
     */
    public static function encode(array $fields, array $files): array
    {
        $boundary = 'vber-' . bin2hex(random_bytes(12));
        $out = '';
        foreach ($fields as $name => $value) {
            if ($value === null) {
                continue;
            }
            $text = match (true) {
                is_bool($value) => $value ? 'true' : 'false',
                is_array($value), is_object($value) => json_encode($value, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES),
                default => (string) $value,
            };
            $out .= "--$boundary\r\nContent-Disposition: form-data; name=\"" . self::quote((string) $name) . "\"\r\n\r\n$text\r\n";
        }
        foreach ($files as $name => $list) {
            foreach ($list as $file) {
                $out .= "--$boundary\r\nContent-Disposition: form-data; name=\"" . self::quote((string) $name) . '"; filename="' . self::quote($file->filename) . "\"\r\n"
                    . 'Content-Type: ' . ($file->contentType ?? 'application/octet-stream') . "\r\n\r\n" . $file->contents . "\r\n";
            }
        }
        $out .= "--$boundary--\r\n";
        return [$out, "multipart/form-data; boundary=$boundary"];
    }

    private static function quote(string $s): string
    {
        return str_replace(['"', "\r", "\n"], ['', '', ''], $s);
    }
}
