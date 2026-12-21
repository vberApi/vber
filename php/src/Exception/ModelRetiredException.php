<?php

declare(strict_types=1);

namespace Vber\Exception;

/**
 * 404 model_retired: the model was on sale under this ID and was retired within the last 90 days
 * (after that the ID answers model_not_found). Nothing ran and nothing was charged. Never retried.
 */
class ModelRetiredException extends NotFoundException
{
    /** When the model was retired (Unix seconds). */
    public function retiredAt(): ?int
    {
        $value = $this->details['retired_at'] ?? null;
        return is_int($value) ? $value : null;
    }

    /** The model to use instead; null when none is named or it is no longer on sale. */
    public function replacement(): ?string
    {
        $value = $this->details['replacement'] ?? null;
        return is_string($value) ? $value : null;
    }
}
