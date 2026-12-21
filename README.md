# vber.ai SDKs, CLI and agent skills

Official clients of the [vber.ai API](https://www.vber.ai/developers): one key for chat, images,
video, speech and embeddings, with a price quote before every paid call.

| | Install | Source |
|---|---|---|
| TypeScript / JavaScript | `npm install @vber.ai/sdk` | [`typescript/`](typescript) |
| Python | `pip install vber` | [`python/`](python) |
| Go | `go get go.vber.ai/sdk` | [`sdk/`](sdk) |
| PHP | `composer require vber/sdk` | [`php/`](php) |
| Java | `ai.vber:vber-sdk` | [`java/`](java) |
| Rust | `cargo add vber` | [`rust/`](rust) |
| Command line | binaries on the [releases page](../../releases), or `go install go.vber.ai/cli/cmd/vber@latest` | [`cli/`](cli) |
| Agent skills | copy a folder of [`skills/`](skills) into your agent's skills directory | [`skills/`](skills) |

Guides: <https://www.vber.ai/developers>. Every CLI binary is listed in the release's `SHA256SUMS`.

This repository is generated from vber.ai's own source at each release; commits made here are
replaced by the next one. Report problems to <support@vberai.com>.

Licensed under the Apache License 2.0 ([LICENSE](LICENSE)).
