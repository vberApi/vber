<?php

declare(strict_types=1);

namespace Vber\Resources;

final class Account extends Resource
{
    /**
     * Balance, available amount, every concurrency pool with what is in use and queued, and the
     * calling key's limits.
     *
     * @param array<string, mixed> $options
     */
    public function retrieve(array $options = []): \Vber\Object\Account
    {
        return $this->get('/v1/account', \Vber\Object\Account::class, [], $options);
    }
}
