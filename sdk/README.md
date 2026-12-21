# vber.ai Go SDK

The official Go client for the [vber.ai API](https://www.vber.ai/docs): chat, embeddings,
images, audio, video and long-running tasks behind one key.

- **Standard library only**, context-aware, safe for concurrent use.
- **Safe by default** — retries with backoff that honour `Retry-After`, an `Idempotency-Key` on every
  POST (reused by its retries, so a retry never charges twice), errors that match with `errors.Is`,
  and result downloads that never send your key to the CDN.
- **Tasks made simple** — `Tasks.Run` creates a task, waits with `Prefer: wait`, falls back to polling
  and returns the finished result.
- Range-over-func iterators for pagination (`for task, err := range client.Tasks.ListAll(...)`).

```sh
go get go.vber.ai/sdk
```

## Quickstart

```go
package main

import (
	"context"
	"fmt"
	"log"

	vber "go.vber.ai/sdk"
)

func main() {
	ctx := context.Background()
	client, err := vber.NewClient() // reads VBER_API_KEY
	if err != nil {
		log.Fatal(err)
	}

	reply, err := client.Chat.Completions.New(ctx, vber.ChatCompletionParams{
		Model:    "<chat-model-id>",
		Messages: []vber.ChatMessage{{Role: "user", Content: "Write a one-line tagline for a documentary about red foxes."}},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(reply.Choices[0].Message.Text(), reply.Usage.Cost)

	task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{
		Model: "<video-model-id>",
		Input: map[string]any{"prompt": "A red fox running through fresh snow", "duration": 5, "resolution": "720p"},
	}, vber.WaitOptions{})
	if err != nil {
		log.Fatal(err)
	}
	if _, err := client.Tasks.DownloadTo(ctx, task, "fox.mp4"); err != nil {
		log.Fatal(err)
	}
	fmt.Println(task.ID, *task.Cost)
}
```

`<chat-model-id>` and `<video-model-id>` stand for IDs from the model catalogue: `client.Models.List(ctx, vber.ModelListParams{})` lists them, with their prices.

Streaming, quotes, files, webhooks, errors and every option are in [DOCS.md](./DOCS.md).

Requires Go 1.23 or newer.

## License

Apache-2.0
