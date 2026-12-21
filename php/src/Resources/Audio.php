<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Core\Transport;

final class Audio extends Resource
{
    public readonly Speech $speech;
    public readonly Transcriptions $transcriptions;

    public function __construct(Transport $t)
    {
        parent::__construct($t);
        $this->speech = new Speech($t);
        $this->transcriptions = new Transcriptions($t);
    }
}
