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
 * @property-read ApiObject $pricing
 * @property-read ApiObject $input_schema
 * @property-read ApiObject $output_schema
 * @property-read ApiObject[] $examples
 */
final class ModelDetail extends ApiObject
{
}
