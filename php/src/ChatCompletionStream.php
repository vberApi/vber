<?php

declare(strict_types=1);

namespace Vber;

use Vber\Exception\ApiException;
use Vber\Object\ApiObject;
use Vber\Object\ChatCompletion;
use Vber\Object\ChatCompletionChunk;

/**
 * A chat completion stream; `usage` (tokens and cost) is set once it has ended.
 *
 * @extends Stream<ChatCompletionChunk>
 */
final class ChatCompletionStream extends Stream
{
    /** @var array<string, mixed>|null */
    public ?array $usage = null;
    /** @var array<string, mixed>|null */
    private ?array $head = null;
    /** @var array<int, array{content: string, reasoning: string, refusal: string, finish: ?string, tools: array<int, array{id: string, type: string, function: array{name: string, arguments: string}}>}> */
    private array $choices = [];

    protected function onItem(ApiObject $item): void
    {
        $c = $item->toArray();
        $this->head ??= $c;
        if (isset($c['usage']) && is_array($c['usage'])) {
            $this->usage = $c['usage'];
        }
        foreach ($c['choices'] ?? [] as $ch) {
            $i = (int) $ch['index'];
            $acc = $this->choices[$i] ?? ['content' => '', 'reasoning' => '', 'refusal' => '', 'finish' => null, 'tools' => []];
            $d = $ch['delta'] ?? [];
            $acc['content'] .= (string) ($d['content'] ?? '');
            $acc['reasoning'] .= (string) ($d['reasoning_content'] ?? '');
            $acc['refusal'] .= (string) ($d['refusal'] ?? '');
            if (!empty($ch['finish_reason'])) {
                $acc['finish'] = $ch['finish_reason'];
            }
            foreach ($d['tool_calls'] ?? [] as $t) {
                $k = (int) $t['index'];
                $prev = $acc['tools'][$k] ?? ['id' => '', 'type' => 'function', 'function' => ['name' => '', 'arguments' => '']];
                $prev['id'] = $t['id'] ?? $prev['id'];
                $prev['function']['name'] .= (string) ($t['function']['name'] ?? '');
                $prev['function']['arguments'] .= (string) ($t['function']['arguments'] ?? '');
                $acc['tools'][$k] = $prev;
            }
            $this->choices[$i] = $acc;
        }
    }

    /** Reads the rest of the stream and joins it into one ChatCompletion. */
    public function finalCompletion(): ChatCompletion
    {
        foreach ($this as $_) {
        }
        if ($this->head === null || $this->usage === null) {
            throw (new ApiException('the stream ended before its final usage chunk'))->forKey($this->meta->idempotencyKey, unreadable: true);
        }
        ksort($this->choices);
        $choices = [];
        foreach ($this->choices as $i => $a) {
            $msg = ['role' => 'assistant', 'content' => $a['content'] !== '' || $a['tools'] === [] ? $a['content'] : null];
            if ($a['reasoning'] !== '') {
                $msg['reasoning_content'] = $a['reasoning'];
            }
            if ($a['refusal'] !== '') {
                $msg['refusal'] = $a['refusal'];
            }
            if ($a['tools'] !== []) {
                ksort($a['tools']);
                $msg['tool_calls'] = array_values($a['tools']);
            }
            $choices[] = ['index' => $i, 'message' => $msg, 'finish_reason' => $a['finish'] ?? 'stop'];
        }
        return ChatCompletion::from([
            'id' => $this->head['id'],
            'object' => 'chat.completion',
            'created' => $this->head['created'],
            'model' => $this->head['model'],
            'choices' => $choices,
            'usage' => $this->usage,
        ], $this->meta);
    }

    /** @return \Generator<int, string> the text deltas of the first choice */
    public function text(): \Generator
    {
        foreach ($this as $chunk) {
            $content = $chunk->toArray()['choices'][0]['delta']['content'] ?? null;
            if (is_string($content) && $content !== '') {
                yield $content;
            }
        }
    }
}
