<?php

declare(strict_types=1);

namespace Vber\Object;

/**
 * A JSON object of the API. Read fields as properties (`$task->status`) or array keys
 * (`$task['status']`); nested objects are ApiObjects too. Unknown fields stay reachable, so a newer
 * API never breaks an older SDK. `meta()` returns the request id, X-Cost and rate-limit facts.
 *
 * @implements \ArrayAccess<string, mixed>
 */
class ApiObject implements \ArrayAccess, \JsonSerializable
{
    /** @var array<string, class-string<ApiObject>|array{0: class-string<ApiObject>}> typed nested fields */
    protected const NESTED = [];

    /** @var array<string, mixed> */
    private array $cache = [];

    /** @param array<string, mixed> $data */
    final public function __construct(private readonly array $data, private readonly ?ResponseMeta $meta = null)
    {
    }

    /** @param array<string, mixed> $data */
    public static function from(array $data, ?ResponseMeta $meta = null): static
    {
        return new static($data, $meta);
    }

    public function meta(): ?ResponseMeta
    {
        return $this->meta;
    }

    /** @return array<string, mixed> the JSON object exactly as the API returned it */
    public function toArray(): array
    {
        return $this->data;
    }

    public function jsonSerialize(): mixed
    {
        return $this->data;
    }

    public function __get(string $name): mixed
    {
        if (array_key_exists($name, $this->cache)) {
            return $this->cache[$name];
        }
        $value = $this->data[$name] ?? null;
        $type = static::NESTED[$name] ?? null;
        if (is_array($value)) {
            if (is_array($type) && array_is_list($value)) {
                $cls = $type[0];
                $value = array_map(static fn ($v) => is_array($v) ? $cls::from($v) : $v, $value);
            } elseif (is_string($type) && !array_is_list($value)) {
                $value = $type::from($value);
            } elseif ($type === null && $value !== [] && !array_is_list($value)) {
                $value = new ApiObject($value);
            } elseif ($type === null && array_is_list($value)) {
                $value = array_map(static fn ($v) => is_array($v) && $v !== [] && !array_is_list($v) ? new ApiObject($v) : $v, $value);
            }
        }
        return $this->cache[$name] = $value;
    }

    public function __isset(string $name): bool
    {
        return isset($this->data[$name]);
    }

    public function offsetExists(mixed $offset): bool
    {
        return isset($this->data[$offset]);
    }

    public function offsetGet(mixed $offset): mixed
    {
        return $this->__get((string) $offset);
    }

    public function offsetSet(mixed $offset, mixed $value): void
    {
        throw new \LogicException('API objects are read-only');
    }

    public function offsetUnset(mixed $offset): void
    {
        throw new \LogicException('API objects are read-only');
    }
}
