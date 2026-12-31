<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Core\Multipart;
use Vber\FileInput;
use Vber\Object\TranscriptionResponse;

final class Transcriptions extends Resource
{
    /**
     * Transcribes audio. `file` is a FileInput; text, srt and vtt formats return the plain text.
     *
     * @param array<string, mixed> $params file, model, language, prompt, response_format, temperature, max_cost_estimate
     * @param array<string, mixed> $options
     */
    public function create(array $params, array $options = []): TranscriptionResponse|string
    {
        $file = $params['file'] ?? null;
        if (!$file instanceof FileInput) {
            throw new \InvalidArgumentException('file must be a Vber\FileInput');
        }
        unset($params['file']);
        [$body, $type] = Multipart::encode($params, ['file' => [$file]]);
        if (in_array($params['response_format'] ?? null, ['text', 'srt', 'vtt'], true)) {
            [$response] = $this->t->send('POST', '/v1/audio/transcriptions', rawBody: $body, contentType: $type, options: $options);
            return (string) $response->getBody();
        }
        return $this->t->object(TranscriptionResponse::class, ['method' => 'POST', 'path' => '/v1/audio/transcriptions', 'rawBody' => $body, 'contentType' => $type, 'options' => $options]);
    }
}
