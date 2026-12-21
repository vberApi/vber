<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Core\Transport;

final class Chat extends Resource
{
    public readonly ChatCompletions $completions;

    public function __construct(Transport $t)
    {
        parent::__construct($t);
        $this->completions = new ChatCompletions($t);
    }
}
