<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * The OpenAI image shape plus the charge (cost).
 *
 * @property-read int $created
 * @property-read ApiObject[] $data
 * @property-read ApiObject|null $usage
 * @property-read string $cost
 * @property-read string $currency
 */
final class ImagesResponse extends ApiObject
{
}
