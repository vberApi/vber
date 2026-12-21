<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A JSON transcription and its charge.
 *
 * @property-read string $text
 * @property-read string|null $language
 * @property-read float|null $duration
 * @property-read ApiObject[]|null $segments
 * @property-read ApiObject|null $usage
 * @property-read string $cost
 * @property-read string $currency
 */
final class TranscriptionResponse extends ApiObject
{
}
