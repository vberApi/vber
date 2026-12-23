<?php

declare(strict_types=1);

namespace Vber;

/** Exact money helpers: USD decimal strings <-> integer nano-dollars. Never use floats for money. */
final class Money
{
    private const NANO = 1_000_000_000;
    private const STEP = 100_000; // $0.0001

    /** Money::toNanoUsd('1.3955') === 1_395_500_000 */
    public static function toNanoUsd(string $amount): int
    {
        if (preg_match('/^(-)?(\d+)(?:\.(\d{1,9}))?$/', trim($amount), $m) !== 1 || strlen($m[2]) > 10) {
            throw new \InvalidArgumentException("not a USD amount: $amount");
        }
        $value = (int) $m[2] * self::NANO + (int) str_pad($m[3] ?? '', 9, '0');
        if (!is_int($value)) { // past the range of an integer PHP turns it into a float
            throw new \InvalidArgumentException("USD amount out of range: $amount");
        }
        return ($m[1] ?? '') === '-' ? -$value : $value;
    }

    /** Formats like the platform: 4 decimals, rounded up to the next $0.0001 (towards +inf). */
    public static function formatUsd(int $nano): string
    {
        $units = intdiv($nano, self::STEP);
        if ($nano % self::STEP !== 0 && $nano > 0) {
            $units++;
        }
        $sign = $units < 0 ? '-' : '';
        $units = abs($units);
        return sprintf('%s%d.%04d', $sign, intdiv($units, 10_000), $units % 10_000);
    }
}
