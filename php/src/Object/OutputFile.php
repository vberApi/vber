<?php

declare(strict_types=1);

namespace Vber\Object;

use Vber\FileInput;

/** One result file of a task ($task->outputFiles()). */
final class OutputFile
{
    private const MAIN = ['model_url', 'model_urls', 'video_url', 'video_urls'];
    private const STILL = '/thumbnail|last_frame|preview|cover/';
    private const KINDS = ['image' => '/thumbnail|frame|preview|cover|image/', 'video' => '/video/', 'audio' => '/audio/', '3d' => '/model/'];

    public function __construct(
        public readonly string $url,
        /** image, video, audio or 3d; null when nothing says. */
        public readonly ?string $type,
        /**
         * What the file is beside the result (texture, material, layer, preview …); null for the
         * result itself. New roles can appear.
         */
        public readonly ?string $role,
        /** The file extension without the dot (glb, png …); null when nothing says. */
        public readonly ?string $format,
        /** Which one: of a texture base_color, of an animation its name. */
        public readonly ?string $name,
        /** Its place among files of its kind, from 0. */
        public readonly ?int $index,
        /**
         * The MIME type of its bytes. It can differ from the extension: a texture keeps the name its
         * model refers to, whatever kind of image it holds.
         */
        public readonly ?string $content_type,
        /** Its size in bytes. */
        public readonly ?int $size,
        /**
         * The name to save it under, unique within the task and safe on every system. Files that
         * refer to each other by name (an OBJ, its MTL, the textures) keep the names the API gives them.
         */
        public readonly string $filename,
    ) {
    }

    /**
     * @internal use $task->outputFiles()
     * @return list<self>
     */
    public static function of(mixed $output): array
    {
        $root = is_array($output) ? $output : [];
        $listed = [];
        foreach (is_array($root['outputs'] ?? null) ? $root['outputs'] : [] as $entry) {
            if (is_array($entry) && self::isUrl($entry['url'] ?? null)) {
                $listed[$entry['url']] ??= $entry;
            }
        }
        $formats = [];
        foreach (is_array($root['model_urls'] ?? null) ? $root['model_urls'] : [] as $format => $url) {
            if (is_string($url)) {
                $formats[$url] = (string) $format;
            }
        }

        $found = [];
        $walk = static function (mixed $v, string $member) use (&$walk, &$found, $listed, $formats): void {
            if (self::isUrl($v)) {
                $info = $listed[$v] ?? self::fromMember($member);
                $info['format'] = self::extension($info['format'] ?? null) ?? self::extension($formats[$v] ?? null) ?? self::urlExtension($v);
                $found[$v] ??= $info;
            } elseif (is_array($v) && array_is_list($v)) {
                foreach ($v as $x) {
                    $walk($x, $member);
                }
            } elseif (is_array($v)) {
                $keys = array_diff(array_map('strval', array_keys($v)), ['text', 'description']);
                usort($keys, static fn (string $a, string $b): int => self::rank($a) <=> self::rank($b) ?: strcmp($a, $b));
                foreach ($keys as $k) {
                    $walk($v[$k], $member === '' ? $k : $member);
                }
            }
        };
        $walk($root, '');

        $taken = [];
        $names = [];
        // The names the API gives come first: the files that use them refer to each other.
        foreach ($found as $url => $info) {
            $given = is_string($info['filename'] ?? null) ? self::safe($info['filename']) : '';
            if ($given !== '') {
                $names[$url] = self::unique($given, $taken);
            }
        }
        $files = [];
        foreach ($found as $url => $info) {
            [$type, $role, $name, $contentType] = array_map(static fn (string $k) => is_string($info[$k] ?? null) && $info[$k] !== '' ? $info[$k] : null, ['type', 'role', 'name', 'content_type']);
            [$index, $size] = array_map(static fn (string $k) => is_int($info[$k] ?? null) && $info[$k] >= 0 ? $info[$k] : null, ['index', 'size']);
            $format = $info['format'] ?? (substr(self::extensionOfType($contentType), 1) ?: null);
            if (!isset($names[$url])) {
                $stem = self::slug($role ?? ($type === '3d' ? 'model' : $type) ?? '') ?: 'file';
                $parts = array_filter([$stem, self::slug($name ?? ''), $index === null ? '' : (string) ($index + 1)], static fn (string $p): bool => $p !== '');
                $names[$url] = self::unique(implode('-', $parts) . ($format === null ? '' : ".$format"), $taken);
            }
            $files[] = new self((string) $url, $type, $role, $format, $name, $index, $contentType, $size, $names[$url]);
        }
        return $files;
    }

    /** The extension of a content type, with its dot; '' for a type that names no format. */
    public static function extensionOfType(?string $contentType): string
    {
        $ext = array_search(strtolower(trim(explode(';', $contentType ?? '')[0])), FileInput::TYPES, true);
        return $ext === false ? '' : ".$ext";
    }

    private static function isUrl(mixed $v): bool
    {
        return is_string($v) && preg_match('#^https?://#i', $v) === 1;
    }

    /** @return array<string, string> what the name of a member says of its files */
    private static function fromMember(string $member): array
    {
        $info = [];
        foreach (self::KINDS as $type => $pattern) {
            if (preg_match($pattern, $member) === 1) {
                $info['type'] = (string) $type;
                break;
            }
        }
        if (preg_match('/last_frame|thumbnail/', $member, $m) === 1) {
            $info['role'] = $m[0];
        }
        return $info;
    }

    /** The main artefact first, then the list of every file, the stills last. */
    private static function rank(string $member): int
    {
        $main = array_search($member, self::MAIN, true);
        return match (true) {
            $main !== false => $main,
            $member === 'outputs' => 20,
            preg_match(self::STILL, $member) === 1 => 30,
            default => 10,
        };
    }

    private static function extension(mixed $v): ?string
    {
        return is_string($v) && preg_match('/^[a-z0-9]{1,10}$/iD', $v) === 1 ? strtolower($v) : null;
    }

    private static function urlExtension(string $url): ?string
    {
        $last = basename((string) preg_replace('/[?#].*$/s', '', $url));
        $dot = strrpos($last, '.');
        return $dot === false ? null : self::extension(substr($last, $dot + 1));
    }

    /**
     * A name the server gave, as one harmless file name: no folder, no hidden file, no device name.
     * Everything else stays: other files of the result refer to this one by exactly this name.
     */
    private static function safe(string $name): string
    {
        $s = (string) preg_replace(['#^.*[/\\\\]#su', '/[\p{Cc}\p{Cf}\x{FFFD}<>:"|?*]/u', '/^.+(?=.{240}$)/su'], ['', '_', ''], $name);
        $s = rtrim(ltrim($s, '.- '), '. ');
        return preg_match('/^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)/i', $s) === 1 ? "_$s" : $s;
    }

    private static function slug(string $v): string
    {
        return trim(substr((string) preg_replace('/[^A-Za-z0-9]+/', '-', $v), 0, 60), '-');
    }

    /** @param array<string, true> $taken names in lower case: a file system may ignore case */
    private static function unique(string $name, array &$taken): string
    {
        $lower = function_exists('mb_strtolower') ? 'mb_strtolower' : 'strtolower';
        $dot = strrpos($name, '.') ?: strlen($name);
        $out = $name;
        for ($n = 2; isset($taken[$lower($out)]); $n++) {
            $out = substr($name, 0, $dot) . "-$n" . substr($name, $dot);
        }
        $taken[$lower($out)] = true;
        return $out;
    }
}
