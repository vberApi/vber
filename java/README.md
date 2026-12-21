# vber.ai Java SDK

The official Java client for the [vber.ai API](https://www.vber.ai/docs): chat, embeddings,
images, audio, video and long-running tasks behind one key.

- **Java 11+**, built on `java.net.http`; one dependency (Jackson).
- **Safe by default** — retries with backoff that honour `Retry-After`, an `Idempotency-Key` on every
  POST (reused by its retries, so a retry never charges twice), typed unchecked exceptions, and result
  downloads that never send your key to the CDN.
- **Tasks made simple** — `tasks().run()` creates a task, waits with `Prefer: wait`, falls back to
  polling and returns the finished result.

```xml
<dependency>
  <groupId>ai.vber</groupId>
  <artifactId>vber-sdk</artifactId>
  <version>0.1.1</version>
</dependency>
```

## Quickstart

```java
import ai.vber.sdk.VberClient;
import ai.vber.sdk.models.ChatCompletion;
import ai.vber.sdk.models.Task;
import ai.vber.sdk.params.ChatCompletionParams;
import ai.vber.sdk.params.TaskCreateParams;
import java.nio.file.Path;
import java.util.Map;

VberClient client = VberClient.builder().build(); // reads VBER_API_KEY

ChatCompletion reply = client.chat().completions().create(
        ChatCompletionParams.of("<chat-model-id>").message("user", "Write a one-line tagline for a documentary about red foxes."));
System.out.println(reply.text() + " " + reply.usage().cost());

Task task = client.tasks().run(
        TaskCreateParams.of("<video-model-id>", Map.of("prompt", "A red fox running through fresh snow", "duration", 5, "resolution", "720p")),
        null);
client.tasks().downloadTo(task, Path.of("fox.mp4"));
System.out.println(task.id() + " " + task.cost());
```

`<chat-model-id>` and `<video-model-id>` stand for IDs from the model catalogue: `client.models().list(new ModelListParams(), RequestOptions.NONE)` lists them, with their prices.

Streaming, quotes, files, webhooks, errors and every option are in [DOCS.md](./DOCS.md).

## License

Apache-2.0
