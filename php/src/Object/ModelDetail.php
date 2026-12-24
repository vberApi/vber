<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A model with its input/output JSON Schemas and examples.
 *
 * @property-read string $id
 * @property-read string $object
 * @property-read string $display_name
 * @property-read string $modality
 * @property-read string $mode
 * @property-read string $endpoint
 * @property-read string $status
 * @property-read int|null $retires_at Unix time (seconds) a deprecated model stops working; null when no end time is set
 * @property-read string|null $replacement ID of the model to move to; null when none is named
 * @property-read ApiObject $pricing
 * @property-read list<string>|null $chat_inputs the kinds of file a chat model reads in its messages beside text: image, audio, video, document; null for any other model
 * @property-read ApiObject $input_schema
 * @property-read ApiObject $output_schema
 * @property-read ApiObject[] $examples
 */
final class ModelDetail extends ApiObject
{
}
