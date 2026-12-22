<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Core\Transport;
use Vber\Object\ApiObject;
use Vber\Object\Quote;
use Vber\Stream;

/** @internal */
abstract class Resource
{
    public function __construct(protected readonly Transport $t)
    {
    }

    protected static function id(string $id): string
    {
        if ($id === '') {
            throw new \InvalidArgumentException('an id is required');
        }
        return rawurlencode($id);
    }

    /**
     * @template T of ApiObject
     * @param class-string<T> $class
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     * @return T
     */
    protected function post(string $path, string $class, array $params, array $options = []): object
    {
        return $this->t->object($class, ['method' => 'POST', 'path' => $path, 'json' => self::body($params), 'options' => $options, 'headers' => self::prefer($options)]);
    }

    /**
     * The JSON body: object-typed members given as empty PHP arrays are sent as {} (not []).
     *
     * @param array<string, mixed> $params
     */
    protected static function body(array $params): object
    {
        foreach (['input', 'metadata', 'input_schema'] as $k) {
            if (isset($params[$k]) && $params[$k] === []) {
                $params[$k] = new \stdClass();
            }
        }
        return (object) $params;
    }

    /**
     * @template T of ApiObject
     * @param class-string<T> $class
     * @param array<string, scalar|null> $query
     * @param array<string, mixed> $options
     * @return T
     */
    protected function get(string $path, string $class, array $query = [], array $options = []): object
    {
        return $this->t->object($class, ['method' => 'GET', 'path' => $path, 'query' => $query, 'options' => $options]);
    }

    /**
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    protected function quoteAt(string $path, array $params, array $options): Quote
    {
        unset($params['stream']);
        return $this->post($path, Quote::class, ['dry_run' => true] + $params, $options);
    }

    /**
     * @template T of ApiObject
     * @param class-string<T> $class
     * @param class-string<Stream<T>> $streamClass
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     * @return Stream<T>
     */
    protected function streamAt(string $path, string $class, string $streamClass, array $params, array $options): Stream
    {
        [$response, $meta] = $this->t->send('POST', $path, json: self::body(['stream' => true] + $params), headers: ['Accept' => 'text/event-stream'], options: $options, stream: true);
        return new $streamClass($response, $class, $meta);
    }

    /**
     * Prefer: wait=N (1–60 s) from the `wait` option.
     *
     * @param array<string, mixed> $options
     * @return array<string, string>
     */
    protected static function prefer(array $options): array
    {
        if (!isset($options['wait']) || $options['wait'] <= 0) {
            return [];
        }
        return ['Prefer' => 'wait=' . max(1, min(60, (int) round((float) $options['wait'])))];
    }
}
