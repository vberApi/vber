<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Object\ModelDetail;
use Vber\Object\ModelList;

/** The model catalogue (public prices anonymously, your account's prices with a key). */
final class Models extends Resource
{
    /**
     * @param array{modality?: string, task_type?: string, locale?: string} $params
     * @param array<string, mixed> $options
     */
    public function list(array $params = [], array $options = []): ModelList
    {
        return $this->get('/v1/models', ModelList::class, $params, $options);
    }

    /**
     * @param array{locale?: string} $params
     * @param array<string, mixed> $options
     */
    public function retrieve(string $id, array $params = [], array $options = []): ModelDetail
    {
        return $this->get('/v1/models/' . self::id($id), ModelDetail::class, $params, $options);
    }
}
