<?php

declare(strict_types=1);

namespace Vber\Resources;

use Vber\Core\Multipart;
use Vber\FileInput;
use Vber\Object\ImagesResponse;
use Vber\Object\Quote;

final class Images extends Resource
{
    /**
     * Generates images synchronously; URLs point to the platform CDN.
     *
     * @param array<string, mixed> $params model, prompt, n, size, response_format, max_cost_estimate, … (model parameters pass through)
     * @param array<string, mixed> $options
     */
    public function generate(array $params, array $options = []): ImagesResponse
    {
        return $this->post('/v1/images/generations', ImagesResponse::class, $params, $options);
    }

    /**
     * @param array<string, mixed> $params
     * @param array<string, mixed> $options
     */
    public function quote(array $params, array $options = []): Quote
    {
        return $this->quoteAt('/v1/images/generations', $params, $options);
    }

    /**
     * Edits images. `image` / `mask` as URL strings go as JSON; FileInput values go as multipart.
     *
     * @param array<string, mixed> $params model, prompt, image, mask, n, size, response_format, max_cost_estimate
     * @param array<string, mixed> $options
     */
    public function edit(array $params, array $options = []): ImagesResponse
    {
        $images = is_array($params['image'] ?? null) ? $params['image'] : [$params['image'] ?? null];
        $mask = $params['mask'] ?? null;
        $binary = $mask instanceof FileInput;
        foreach ($images as $img) {
            $binary = $binary || $img instanceof FileInput;
        }
        if (!$binary) {
            return $this->post('/v1/images/edits', ImagesResponse::class, $params, $options);
        }
        $files = ['image' => array_values(array_filter($images, static fn ($i) => $i instanceof FileInput))];
        if ($mask instanceof FileInput) {
            $files['mask'] = [$mask];
        }
        unset($params['image'], $params['mask']);
        [$body, $type] = Multipart::encode($params, $files);
        return $this->t->object(ImagesResponse::class, ['method' => 'POST', 'path' => '/v1/images/edits', 'rawBody' => $body, 'contentType' => $type, 'options' => $options]);
    }
}
