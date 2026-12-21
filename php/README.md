# vber.ai PHP SDK

The official PHP client for the [vber.ai API](https://www.vber.ai/docs): chat, embeddings,
images, audio, video and long-running tasks behind one key.

- **Any PSR-18 HTTP client** — Symfony HttpClient or Guzzle are picked up automatically, or pass your
  own. PHP 8.1+.
- **Safe by default** — retries with backoff that honour `Retry-After`, an `Idempotency-Key` on every
  POST (reused by its retries, so a retry never charges twice), typed exceptions, and result
  downloads that never send your key to the CDN.
- **Tasks made simple** — `tasks->run()` creates a task, waits with `Prefer: wait`, falls back to
  polling and returns the finished result.

```sh
composer require vber/sdk symfony/http-client nyholm/psr7
```

## Quickstart

```php
<?php
require 'vendor/autoload.php';

$client = new Vber\Client(); // reads VBER_API_KEY

$reply = $client->chat->completions->create([
    'model' => '<chat-model-id>',
    'messages' => [['role' => 'user', 'content' => 'Write a one-line tagline for a documentary about red foxes.']],
]);
echo $reply->text(), ' ', $reply->usage->cost, PHP_EOL;

$task = $client->tasks->run([
    'model' => '<video-model-id>',
    'input' => ['prompt' => 'A red fox running through fresh snow', 'duration' => 5, 'resolution' => '720p'],
]);
$client->tasks->downloadTo($task, 'fox.mp4');
echo $task->id, ' ', $task->cost, PHP_EOL;
```

`<chat-model-id>` and `<video-model-id>` stand for IDs from the model catalogue: `$client->models->list()` lists them, with their prices.

Streaming, quotes, files, webhooks, errors and every option are in [DOCS.md](./DOCS.md).

## License

Apache-2.0
