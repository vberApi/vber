<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A task of a video model in the OpenAI Videos shape.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read string $model
 * @property-read string $status
 * @property-read int $progress
 * @property-read int $created_at
 * @property-read int|null $completed_at
 * @property-read int $expires_at
 * @property-read string|null $prompt
 * @property-read string|null $seconds
 * @property-read string|null $size
 * @property-read TaskError|null $error
 * @property-read string|null $cost
 * @property-read string|null $cost_estimate
 * @property-read string $currency
 */
final class Video extends ApiObject
{
    protected const NESTED = ['error' => TaskError::class];
}
