<?php

declare(strict_types=1);

namespace Vber\Exception;

/** 422 content_rejected: refused by content rules or the model safety policy. */
class ContentRejectedException extends UnprocessableEntityException
{
}
