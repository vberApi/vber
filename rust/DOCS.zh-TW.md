---
title: Rust SDK
description: 官方 Rust 用戶端：以 tokio 非同步執行、有型別的請求與回應，預設使用 rustls。
sdk: rust
package: vber
version: 0.4.0
install: cargo add vber
order: 6
---

# Rust SDK

`vber` crate 以 tokio 非同步地包裝整個公開 API。一個 `Client` 複製成本很低，可以安全地在多個 task 之間
共用：所有複本共用同一個連線池。需要 Rust 1.85+。English: [`DOCS.md`](DOCS.md)。

## 安裝

```sh
cargo add vber
cargo add tokio --features macros,rt-multi-thread
cargo add serde_json  # the json! macro for model inputs
```

預設使用 rustls 處理 TLS；`vber = { version = "0.4", default-features = false, features = ["native-tls"] }`
則改用作業系統的 TLS。

使用 Rust 1.85 至 1.87 且專案為 edition 2021 時，請先在 `Cargo.toml` 的 `[package]`（或 `[workspace]`）加上
`resolver = "3"`，再執行 `cargo add`：Cargo 會改選你的編譯器能建置的相依套件版本。edition 2024 預設即如此。

範例中的模型 ID 僅供參考，目前上架的模型請見[模型頁面](https://www.vber.ai/zh-TW/models)。

## 設定

```rust
use std::time::Duration;
use vber::Client;

let client = Client::builder()
    .timeout(Duration::from_secs(120))
    .max_retries(3)
    .build()?;
```

| Builder 方法 | 預設值 | 說明 |
|---|---|---|
| `api_key` | `VBER_API_KEY` | 你的金鑰（`sk-vb-…`）。`anonymous()` 不帶金鑰讀取公開的模型目錄。 |
| `base_url` | `VBER_BASE_URL`，其次為 `https://api.vber.ai` | API 來源；結尾帶 `/v1` 亦可。 |
| `timeout` | 10 分鐘 | 單次緩衝式嘗試的時間上限，包含讀取回應主體；串流與下載會持續到你 drop 它們為止。 |
| `max_retries` | 2 | 連線錯誤、逾時、`429` 與 `503` 之後的重試次數；設為 `0` 時，也不會等待仍在執行的請求。 |
| `max_retry_delay` | 60 秒 | 自動等待的 `Retry-After` 上限；更長的會立即回傳錯誤。 |
| `header` | — | 附加在每個 API 請求上的標頭（下載結果時絕不送出）。 |
| `http_client` | `vber::reqwest::ClientBuilder::new()` | 你自己的 reqwest 設定（代理伺服器、TLS 根憑證、連線池）。重新導向由 SDK 自行處理。 |
| `webhook_secret(s)` | `VBER_WEBHOOK_SECRET` | `client.webhooks()` 使用的密鑰（可多組）。 |

`vber::reqwest` 就是 SDK 所使用的 reqwest：`http_client` 與 `webhooks().verify_headers` 接受的都是它的型別，
因此你不需要自行加入 `reqwest` 依賴。

```rust
let client = Client::builder()
    .http_client(vber::reqwest::Client::builder().connect_timeout(Duration::from_secs(5)))
    .build()?;
```

`Client::new()` 等同 `Client::builder().build()`。單次呼叫的選項透過任何資源的 `with_options` 設定：
`RequestOptions::new()` 提供 `idempotency_key`、`timeout`、`max_retries`、`header`，以及建立任務與影片時的
`wait`。

```rust
let tasks = client.tasks().with_options(RequestOptions::new().wait(Duration::from_secs(30)));
```

請求 struct 為每個文件記載的欄位提供有型別的欄位，其他內容則放進 `extra`（例如模型 `input_schema` 中的
模型參數）；其餘欄位以 `..Default::default()` 補齊。回應 struct 標記為 `#[non_exhaustive]`：讀取它們的
欄位即可，API 新增欄位時不會造成破壞性變更。

## 對話

```rust
use vber::{ChatCompletionParams, ChatMessage};

let out = client
    .chat()
    .completions()
    .create(ChatCompletionParams {
        model: "seed-2-1-turbo".into(),
        messages: vec![
            ChatMessage::system("You are a concise copywriter."),
            ChatMessage::user("Write a one-line tagline for a documentary about red foxes."),
        ],
        temperature: Some(0.7),
        ..Default::default()
    })
    .await?;
out.choices[0].message.text();
out.usage.cost; // "0.0001" — the final charge, 4 decimals
```

串流以 `next().await` 逐一取得 chunk。最後一個 chunk 帶有用量與扣費金額，`final_completion()` 則把讀到
的所有內容合併成一個完整的 completion：

```rust
let mut stream = client.chat().completions().create_stream(params).await?;
while let Some(chunk) = stream.next().await {
    let chunk = chunk?; // an ApiError when the stream ended with an error event
    if let Some(text) = chunk.choices.first().and_then(|c| c.delta.content.as_deref()) {
        print!("{text}");
    }
}
if let Some(usage) = stream.usage() {
    println!("{}", usage.cost);
}
```

drop 串流會關閉連線並取消請求，已產生的 token 照常扣費。

### 工具

在 `tools` 中傳入函式定義。模型呼叫它們時，`message.tool_calls` 帶有每次呼叫的 `id`、`function.name` 與
`function.arguments`（JSON 文字）。把助理訊息原樣送回（以 `.into()` 轉成 `ChatMessage`），再為每次呼叫
附上一則帶有你的結果的 `ChatMessage::tool`，然後再次提問：

```rust
use serde_json::json;
use vber::{ChatCompletionParams, ChatMessage};

let tools = vec![json!({
    "type": "function",
    "function": {
        "name": "get_weather",
        "description": "The current weather of a city",
        "parameters": {
            "type": "object",
            "properties": {"city": {"type": "string"}},
            "required": ["city"]
        }
    }
})];
let mut messages = vec![ChatMessage::user("What is the weather in Oslo?")];
loop {
    let out = client
        .chat()
        .completions()
        .create(ChatCompletionParams {
            model: "seed-2-1-turbo".into(),
            messages: messages.clone(),
            tools: tools.clone(),
            ..Default::default()
        })
        .await?;
    let reply = out.choices[0].message.clone();
    if reply.tool_calls.is_empty() {
        println!("{}", reply.text());
        break;
    }
    let calls = reply.tool_calls.clone();
    messages.push(reply.into()); // the assistant turn, its tool calls included
    for call in calls {
        let result = run_tool(&call.function.name, &call.function.arguments); // your code
        messages.push(ChatMessage::tool(call.id, result));
    }
}
```

`tool_choice` 與 `parallel_tool_calls` 可引導工具呼叫。在串流中，工具呼叫會分段出現在
`delta.tool_calls`；`final_completion()` 會把它們合併進 `message.tool_calls`。

### 訊息中的檔案

模型詳細資料的 `chat_inputs` 列出模型能在訊息中讀取的檔案種類：`image`、`audio`、`video`、`document`。
沒有這個欄位的模型只讀文字。

```rust
let review = client
    .chat()
    .completions()
    .create(ChatCompletionParams {
        model: model.into(),
        messages: vec![ChatMessage::user(json!([
            {"type": "file", "file": {"file_id": file.id}, "cache_control": {"type": "ephemeral"}},
            {"type": "video_url", "video_url": {"url": "https://example.com/demo.mp4"}},
            {"type": "text", "text": "Does the video follow the brief?"},
        ]))],
        ..Default::default()
    })
    .await?;
```

`file` 部分可填[上傳檔案](#檔案)的 `file_id`，或在 `file_data` 填入 `data:` URI 或 HTTPS 網址。`messages` 以
`document` 區塊傳送文件，`responses` 則用 `input_file` 部分。一次請求能帶幾個檔案、檔案大小上限為何，見模型
`input_schema` 中 `messages` 的 `x-chat-files`；超出限制的檔案會以 `input_unprocessable` 失敗。`cache_control`
會快取到該部分為止的提示（含該部分），只對支援的模型有效，其他模型會忽略它。
`usage.prompt_tokens_details` 列出分開計費的 token：`cached_tokens`、`cache_write_tokens`、`audio_tokens`
與 `cached_audio_tokens`。

## 報價

每個生成類資源都有 `quote`：請求會經過驗證並計價（`dry_run`），但不會執行，也不會扣費。

```rust
let q = client
    .tasks()
    .quote(TaskCreateParams { model: "seedance-2-5".into(), input: input.clone(), ..Default::default() })
    .await?;
q.cost_estimate; // "1.4071": a conservative estimate, not a cap
q.charge_basis;  // "actual_usage": the charge is the price of what the model actually used
```

`chat().completions()`、`embeddings()`、`images()`、`audio().speech()`、`tasks()`、`videos()`、
`messages()` 與 `responses()` 都提供這個方法。報價並非上限：最終扣費依實際用量（token、圖片、輸出秒數……）
計算，通常低於報價，模型用量超過預估時則會高於報價——無論這次呼叫是否帶有 `max_cost_estimate`。

## 預估上限

每個計費的 params struct 都有 `max_cost_estimate`，也就是這次呼叫的預估上限，單位為美元（字串，最多四位小數；
`None` 代表不設上限）。預估高於它的請求會在任何工作開始之前以 `ErrorKind::MaxCostEstimateExceeded`（402，同時符合
`ErrorKind::Billing`）失敗；未帶 `max_tokens` 的聊天，其輸出長度限制會調低到它負擔得起的範圍（可能以 finish reason `length` 結束）。
它只檢查預估：扣費依實際用量計算，可能高於它。
由 Agent 或批次作業發出的每個呼叫都應設定它。

```rust
let params = TaskCreateParams {
    model: "seedance-2-5".into(),
    input: input.clone(),
    max_cost_estimate: Some("1.5000".into()),
    ..Default::default()
};
match client.tasks().run(params, WaitOptions::new()).await {
    Ok(task) => println!("{} {:?}", task.id, task.cost),
    Err(err) if err.is(ErrorKind::MaxCostEstimateExceeded) => {} // nothing ran, nothing was charged
    Err(err) => return Err(err),
}
```

帶有 `max_cost_estimate` 的 `quote` 會回傳帶著這個預估上限送出之請求的報價（`q.max_cost_estimate`）；預估高於它時則回傳同一個錯誤。

## 影片與其他長時間任務

`tasks().run` 以 `Prefer: wait` 建立任務（一分鐘內完成的任務會在同一個呼叫中回傳），否則以逐漸拉長的
間隔輪詢，最後回傳成功的任務：

```rust
use serde_json::json;
use vber::{Error, TaskCreateParams, WaitOptions};

let params = TaskCreateParams {
    model: "seedance-2-5".into(),
    input: json!({"prompt": "A red fox running through snow", "duration": 5, "resolution": "720p"}),
    ..Default::default()
};
match client.tasks().run(params, WaitOptions::new().max_wait(Duration::from_secs(600))).await {
    Ok(task) => println!("{:?}", task.output_urls()), // every result URL, main artefact first
    Err(Error::TaskFailed(task)) => {
        // task.cost is "0.0000" when refunded
        let code = task.error.as_ref().map(|e| e.code.as_str()).unwrap_or_default();
        eprintln!("task {} {}: {code}", task.id, task.status);
    }
    Err(Error::WaitTimeout(task)) => eprintln!("still {}", task.status),
    Err(err) => return Err(err),
}
```

單次輪詢失敗不會結束等待。連線中斷、輪詢逾時，或 API 回應 `408`、`429` 或任何 5xx 時，SDK 會繼續輪詢
（有 `Retry-After` 就先等待該時間，最多 30 秒），直到 `max_wait`，或連續 5 分鐘沒有得到正常回應為止；
後者會回傳最後一次輪詢的錯誤。停滯的輪詢同樣會在這個時間點中斷，但至少會等 10 秒。其他回應（`401`、`404`……）以及上限為 `0` 的 `429` 會立即結束等待。

任務建立之後回傳的每個錯誤都會指出是哪個任務：訊息與 `err.task_id()` 都有它的 ID（其他錯誤則為 `None`）。
任務仍會繼續，並依實際產出收費：請再次等待同一個任務，不要重新執行而多付一次費用：

```rust
match client.tasks().run(params, WaitOptions::new()).await {
    Ok(task) => println!("{:?}", task.output_urls()),
    Err(Error::TaskFailed(task)) => eprintln!("task {} {}", task.id, task.status),
    Err(err) => {
        let Some(id) = err.task_id() else { return Err(err) };
        eprintln!("{err}"); // names the task
        client.tasks().wait(id, WaitOptions::new()).await?; // the same task, not a second one
    }
}
```

各個步驟也可以單獨使用：

```rust
let created = client
    .tasks()
    .with_options(RequestOptions::new().wait(Duration::from_secs(30)))
    .create(params.clone())
    .await?;
let done = client.tasks().wait(&created.id, WaitOptions::new().poll_interval(Duration::from_secs(2))).await?;
client.tasks().cancel(&created.id).await?;
let one = client.tasks().get(&created.id).await?;
```

下載結果時不必把金鑰交給 CDN：

```rust
let n = client.tasks().download_to(&task, "fox.mp4").await?; // streams to disk
let mut file = client.tasks().download(&task, 1).await?;    // any result, chunk by chunk
while let Some(bytes) = file.chunk().await? {
    sink.extend_from_slice(&bytes);
}
```

結果檔案在 `task.expires_at` 到期（預設為 7 天）。

下載失敗時回傳 `Error::Api`，並依 HTTP 狀態分類（`ErrorKind::NotFound`、`ErrorKind::PermissionDenied`
……）。錯誤訊息只寫出主機名稱，絕不包含儲存服務的回應內容：
`could not download the file: HTTP 403 from <host>`。下載或串流中途斷線時會得到 `Error::Connection`，
且不會重試。`download_to` 與 `save` 會先寫入目標旁的暫存檔，完整下載後才改名，因此中斷的下載不會留下
不完整的檔案，也不會損壞既有的檔案。若目標所在的目錄不允許建立檔案，但目標本身可以寫入，則直接寫入目標，此時中斷的下載會留下不完整的內容。

### 包含多個檔案的結果

3D 模型、分層圖片，或附有最後一格畫面的影片，結果都不只一個檔案：除了結果本身，還有其他格式、貼圖、
材質與預覽圖。`output_files()` 會把每個檔案各列一次，結果本身排在最前面，並說明每個檔案是什麼；`download_all`
則一次全部存檔：

```rust
for f in task.output_files() {
    println!("{} {:?} {:?} {:?}", f.filename, f.r#type, f.role, f.format); // role None: the result itself
}
match client.tasks().download_all(&task, "out").await {
    Ok(saved) => println!("{} files in out/{}", saved.len(), task.id),
    Err(vber::Error::Download(e)) => println!("{} saved, {} missing: call it again", e.saved.len(), e.failed.len()),
    Err(e) => return Err(e.into()),
}
```

- 請依 `role`、`format` 與 `name` 挑選檔案，不要依位置。這個版本不認得的 role 會原樣提供。
- 以檔名互相參照的檔案（OBJ、它的 MTL 與貼圖；glTF 與它的 `.bin`）會保留 API 給的檔名，包括空格與非英文字母，並放在同一個目錄，因此仍能找到彼此。
  其他檔案依 role、名稱與順序命名，例如 `texture-base-color-1.png`。檔名不會重複。
- `size` 以位元組計，`content_type` 說明內容的實際類型：貼圖即使是 JPEG，也會保留 `wood.png` 這樣的檔名。
- 目錄中已有的檔案會保留。部分檔案失敗時，其餘檔案仍會存好，`download_all` 會回傳 `Error::Download`，並附上兩份清單；
  再呼叫一次只會下載缺少的檔案。
- 連結過期時，會重新讀取任務以取得新連結。`output_expired` 為 true 時，檔案已不存在。
- 影片結果會先列出影片，最後一格畫面等靜態圖排在最後；`output_urls()` 的順序相同。

## 排隊與取消

你的帳戶在每個模型類別（`text`、`image`、`video`、`audio`、`3d`、`embedding`）各有一個並行上限，部分模型另
有自己的上限；每個對模型的請求都只計入一個名額池。超過名額池上限的任務不會被拒絕：它會以 `queued` 狀
態被接受並帶有排隊位置 `queue_position`（1 表示下一個開始），名額空出時依建立順序開始。任務的價格在建
立時即已固定、金額即已預授權；排隊期間不佔用名額。`on_update` 會收到 SDK 輪詢到的每個狀態：

```rust
let waits = WaitOptions::new().max_wait(Duration::from_secs(1800)).on_update(|t: &Task| {
    match (&t.status, t.queue_position) {
        (TaskStatus::Queued, Some(position)) => println!("queued, position {position}"),
        (status, _) => println!("{status}"),
    }
});
let task = client.tasks().run(params, waits).await?;
```

只有仍在 `queued` 的任務可以取消：取消免費，預授權的金額全額釋放。任務一旦開始（`processing`），
取消會以 `ErrorKind::TaskNotCancellable`（409 `task_not_cancellable`）失敗，任務不受影響，只依實際產出
收費。執行中的任務可能退回 `queued`（保留原本的位置），此時可再免費取消。已取消的任務帶有其 `cost`：
排隊中取消的不收費；開始後由客服停止的可能有費用：

```rust
if created.status.is_cancellable() {
    match client.tasks().cancel(&created.id).await {
        Ok(canceled) => println!("{} {:?}", canceled.status, canceled.cost), // canceled Some("0.0000")
        Err(err) if err.is(ErrorKind::TaskNotCancellable) => {}            // it started in the meantime
        Err(err) => return Err(err),
    }
}
```

- `queue_position` 是你自己佇列中的位置，不是預估時間；`queued_at` 與 `started_at` 分別說明任務何時開始
  排隊、何時開始執行。
- 佇列已滿時，建立任務會以 `ErrorKind::QueueFull`（429 `queue_full`）拒絕：不會建立任務、不會扣費，
  `details`（`category`、`model`、`queued`、`queue_limit`）會指出是哪個名額池。排隊超過最長排隊時間的
  任務會以 `queue_timeout` 失敗，且不收費。
- `max_wait` 只限制你等待的時間：超過後 `Error::WaitTimeout` 會帶著最後一次取得的狀態，而任務仍會繼續
  排隊或執行。
- 同步請求從不排隊：超過上限時會以 `ErrorKind::RateLimit`（`concurrency_limit_exceeded`）拒絕。其回應會
  在 `meta().concurrency` 中回報名額池：`limit` 為名額池的上限，`remaining` 為此刻還能再發起的請求數——即
  名額池的剩餘名額；若你的 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額。因金鑰自身的上限而被
  拒時不指明名額池（`details` 只有金鑰的 `limit` 與 `in_use`，沒有 `category`），也不帶
  `X-Concurrency-*` 標頭。同步請求與你的任務共用名額池，因此大量的同步請求會延後同一名額池中排隊任務的
  開始時間。
- `account().get()` 會列出每個名額池的上限，以及使用中與排隊中的數量。列在 `concurrency.models` 中的
  模型有自己的名額池；其他模型都計入其類別的名額池。

## 列表與分頁

```rust
let page = client
    .tasks()
    .list(&TaskListParams { status: Some(TaskStatus::Succeeded), limit: Some(50), ..Default::default() })
    .await?;

let mut all = client.tasks().list_all(TaskListParams { limit: Some(100), ..Default::default() });
while let Some(task) = all.next().await {
    let task = task?;
    println!("{} {}", task.id, task.status);
}
```

`videos().list_all` 與 `files().list_all` 的分頁方式相同。

## 圖片、向量與音訊

```rust
let images = client
    .images()
    .generate(ImageGenerateParams {
        model: "seedream-5-5".into(),
        prompt: "A red fox in fresh snow".into(),
        size: Some("1024x1024".into()),
        ..Default::default()
    })
    .await?;
images.data[0].url.as_deref();

let edited = client
    .images()
    .edit(ImageEditParams {
        model: model.into(),
        prompt: "Snowy pine forest background".into(),
        image_files: vec![FileData::from_path("fox.png").await?], // or image: URLs
        ..Default::default()
    })
    .await?;

let vectors = client
    .embeddings()
    .create(EmbeddingParams { model: model.into(), input: json!(["red fox", "arctic fox"]), ..Default::default() })
    .await?;
let v: Vec<f64> = vectors.vector(0)?;

let speech = client
    .audio()
    .speech()
    .create(SpeechParams { model: model.into(), input: "Red foxes hunt by sound.".into(), voice: voice.into(), ..Default::default() })
    .await?;
speech.meta().cost.as_deref(); // charge from X-Cost
speech.save("fox.mp3").await?;

let text = client
    .audio()
    .transcriptions()
    .create(TranscriptionParams { model: model.into(), file: FileData::from_path("clip.mp3").await?, ..Default::default() })
    .await?;
```

回傳不只一個結果的模型會說明每個檔案的身分：分層圖片的底圖與圖層，每張圖都帶有 `role`（`base`、`layer`）、`index`（圖層在堆疊中的層次，`0` 為最底層）、`name`、`description` 與 `box`（在底圖上的位置，像素，`[left, top, right, bottom]`）；任務則在 `output.outputs` 以同樣的欄位列出它產生的每個檔案。請依 `role` 挑選檔案，不要依位置；這些欄位都是選填。[文件](https://www.vber.ai/zh-TW/docs)的「圖片」一章有範例。

## 檔案

圖片、音訊、影片、3D 或文件檔案只需上傳一次，再把回傳的網址傳給任何網址參數即可。SDK 會以檔案的 SHA-256
登記它、把位元組上傳到預先簽署的網址（不附帶你的金鑰），並等到檔案狀態為 `ready`：

```rust
let data = std::fs::read("first-frame.png")?;
let file = client.files().upload("first-frame.png", "image/png", data).await?;
let task = client
    .tasks()
    .run(
        TaskCreateParams {
            model: "seedance-2-5".into(),
            input: json!({"prompt": prompt, "image_url": file.url}),
            ..Default::default()
        },
        WaitOptions::new(),
    )
    .await?;
```

上傳到儲存服務失敗時同樣依 HTTP 狀態分類，錯誤訊息只寫出主機名稱：
`could not upload the file: HTTP 403 to <host>`。

網址參數也接受你自行存放的檔案網址。檔案會在請求執行時讀取，因此網址必須能公開存取、不需登入，並維持到
請求結束；任務可能先在佇列中等候。檔案無法讀取，或不被模型接受時，會以 `InputUnprocessable` 失敗，
原因寫在訊息中；若任務已建立，則任務會以代碼 `input_unprocessable` 失敗。先上傳檔案可避免這兩種情況：檔案在
到期之前都能讀取，類型與大小也會在使用前先行檢查。參數接受的類型與大小，見模型 `input_schema` 中該參數的
`x-file`。大小上限見[文件](https://www.vber.ai/zh-TW/docs)的「檔案」一章。

## 資源庫

以 `purpose: "library"`（`files().upload_with` 搭配 `FileUploadOptions::library()`）上傳的檔案會保留在帳戶的
資源庫中，直到你刪除為止（一次性的輸入檔會在一天後過期）。資源庫以 SHA-256 去除重複：上傳資源庫已有的內容時，
會直接回傳既有的檔案，不會再次傳送。凡是接受 URL 的輸入參數，都可以直接填入資源庫檔案的 id（`file_…`）。
`list` 與 `list_all` 可依資料夾、類型、標籤與檔名篩選；`update` 可重新命名、搬移與更換標籤；`delete` 會釋出空間；
`download_content` 會下載內容；`usage` 會回報配額（`bytes_used` 與 `bytes_limit`）以及各資料夾的用量。

**資源庫需要先開通一次。** 帳戶開通資源庫之前，無法加入任何檔案：到控制台的「資源庫」頁面開通，或呼叫
`client.files().enable().await?`。開通免費，每個帳戶只需一次；平台可能要求帳戶的累計儲值金額先達到門檻（`min_paid`；
`"0.0000"` 代表沒有條件）。`usage` 會告訴你帳戶目前的狀態：`enabled`，以及尚未開通時的 `min_paid`、`paid`
與 `eligible`（現在開通是否會成功）。門檻未達到時，開通會以 `ErrorKind::BadRequest` 類的錯誤（`invalid_parameter`）失敗，訊息中會寫明這兩個金額；
上傳到尚未開通的資源庫則會收到 `purpose` 上的 `invalid_parameter`。`upload` 與 `upload_with` 不會替你開通資源庫。

```rust
let library = client.files().usage().await?;
if !library.enabled {
    if library.eligible {
        client.files().enable().await?; // once per account, free
    } else {
        println!("opens at {} paid in total; {} so far", library.min_paid, library.paid);
    }
}
```

```rust
let data = std::fs::read("fox.png")?;
let options = FileUploadOptions::library().folder("characters/fox").tags(["reference"]);
let file = client.files().upload_with("fox.png", "image/png", data, options).await?;

let task = client
    .tasks()
    .run(
        TaskCreateParams {
            model: "seedance-2-5".into(),
            input: json!({"prompt": prompt, "image_url": file.id}),
            ..Default::default()
        },
        WaitOptions::new(),
    )
    .await?;

let mut files = client
    .files()
    .list_all(FileListParams { folder: Some("characters/fox".into()), ..Default::default() });
while let Some(file) = files.next().await {
    let file = file?;
    println!("{} {} {:?}", file.id, file.filename, file.tags);
}

let usage = client.files().usage().await?;
println!("{} of {} bytes in {} files", usage.bytes_used, usage.bytes_limit, usage.files);
```

資源庫檔案的 `expires_at` 為 `None`。在 `FileListParams` 中，`folder: Some("".into())` 代表最上層，
`None` 代表所有資料夾。

## 帳戶與模型

```rust
let acct = client.account().get().await?;
acct.available;              // what can be authorized right now
acct.concurrency.categories; // per category: limit (None: unlimited), in_use, queued, next_tier
acct.concurrency.models;     // models with a pool of their own

let models = client.models().list(ModelListParams { modality: Some("video".into()), ..Default::default() }).await?;
let detail = client.models().get("seedance-2-5", None).await?; // input_schema, output_schema, pricing
```

即將下架的模型，`status` 為 `"deprecated"`，仍可正常呼叫。`retires_at`（Unix 秒；未設定結束時間時為 `None`）
是它停止服務的時間：屆時模型會從清單移除，呼叫它在 90 天內會得到 `model_retired`，之後則是 `model_not_found`。`replacement` 是建議改用的模型 ID，
有指定時才會出現。

`status` 為 `"preview"` 的模型是你的帳戶可在上架前呼叫的模型：它不會出現在列表中，只有詳情會是這個狀態，
參數與價格仍可能調整。對不能呼叫它的帳戶而言，這個名稱不存在（`model_not_found`）。

## 相容介面

也提供 OpenAI Videos、Anthropic Messages 與 OpenAI Responses，方便沿用既有的程式碼：

```rust
let video = client
    .videos()
    .with_options(RequestOptions::new().wait(Duration::from_secs(30)))
    .create(VideoCreateParams {
        model: "seedance-2-5".into(),
        prompt: Some(prompt.into()),
        seconds: Some("5".into()),
        size: Some("1280x720".into()),
        ..Default::default()
    })
    .await?;
let mp4 = client.videos().download_content(&video.id, None).await?; // or Some("thumbnail")

let msg = client
    .messages()
    .create(MessageParams { model: model.into(), max_tokens: 1024, messages: messages.clone(), ..Default::default() })
    .await?;
msg.text();
let mut events = client.messages().create_stream(message_params).await?; // StreamEvent: r#type + data JSON

let resp = client
    .responses()
    .create(ResponseParams { model: model.into(), input: json!("Write a tagline."), ..Default::default() })
    .await?;
resp.output_text();
```

## 錯誤

每個呼叫都回傳 `vber::Result<T>`。API 錯誤是帶有 `ApiError` 的 `Error::Api`（`status`、`error_type`、
`code`、`message`、`param`、`request_id`、`retry_after`、`details`、`headers`）；以
`err.is(ErrorKind::…)` 比對錯誤類別：

| `ErrorKind` | HTTP | 錯誤碼 |
|---|---|---|
| `BadRequest` | 400 | `invalid_parameter`、`missing_parameter`、`unsupported_parameter`、`invalid_json` |
| `Authentication` | 401 | `invalid_api_key`、`revoked_api_key` |
| `Billing` | 402 | `insufficient_balance`、`spend_limit_exceeded`、`account_restricted` |
| `MaxCostEstimateExceeded` | 402 | `max_cost_estimate_exceeded` |
| `PermissionDenied` | 403 | `account_suspended`、`ip_not_allowed`、`scope_not_allowed` |
| `NotFound` | 404 | `model_not_found`、`resource_not_found` |
| `ModelRetired` | 404 | `model_retired` |
| `Conflict` | 409 | `request_in_progress` |
| `TaskNotCancellable` | 409 | `task_not_cancellable` |
| `IdempotencyKeyReused` | 422 | `idempotency_key_reused` |
| `ContentRejected` | 422 | `content_rejected` |
| `InputUnprocessable` | 422 | `input_unprocessable` |
| `RateLimit` | 429 | `concurrency_limit_exceeded`、`rate_limit_exceeded`、`rejection_rate_exceeded` |
| `QueueFull` | 429 | `queue_full` |
| `Internal` | 500 | `internal_error` |
| `GenerationFailed` | 502 | `generation_failed` |
| `ServiceUnavailable` | 503 | `service_unavailable` |
| `GatewayTimeout` | 504 | `timeout` |

`MaxCostEstimateExceeded` 同時符合 `Billing`，422 類別符合 `Unprocessable`，5xx 類別符合 `Server`。傳輸層的失敗
是 `Error::Connection`（`err.is_connection()`；逾時則另外符合 `err.is_timeout()`）。

`TaskNotCancellable` 同時符合 `Conflict`，`QueueFull` 同時符合 `RateLimit`。呼叫本身從不回傳
`queue_timeout`：它是排隊超過最長排隊時間的任務（不收費）在 `Error::TaskFailed` 中所帶任務的 `error.code`。

```rust
match client.tasks().create(params).await {
    Ok(task) => println!("{}", task.id),
    Err(err) => match err.api() {
        Some(e) if e.is(ErrorKind::QueueFull) => {
            let queued = e.details.as_ref().and_then(|d| d.queued).unwrap_or_default();
            eprintln!("{queued} tasks already queued; retry in {:?} or cancel some", e.retry_after);
        }
        Some(e) if e.is(ErrorKind::Billing) => {} // top up
        Some(e) => eprintln!("{} {} {:?}", e.code, e.message, e.request_id), // quote the request id to support
        None => return Err(err),
    },
}
```

曾經上架、在最近 90 天內下架的模型，會回 `model_retired` 而不是 `model_not_found`。`ModelRetired` 同時符合 `NotFound`，
原本處理模型不存在的程式碼仍會接到它；它不會重試，也不收費。`details.retired_at` 是模型下架的時間（Unix 秒），`details.replacement`
是替代模型的 ID；沒有指定替代模型或替代模型已不再販售時為 `None`。超過 90 天後，這個 ID 會和任何不存在的名稱一樣回
`model_not_found`。替代模型接受的輸入與價格可能不同：改用之前先讀取它的模型詳情。

```rust
if let Err(err) = client.tasks().create(params).await {
    match err.api() {
        Some(e) if e.is(ErrorKind::ModelRetired) => {
            // retired_at is Unix seconds; replacement is None when no model is named
            let d = e.details.clone().unwrap_or_default();
            eprintln!("retired at {:?}; switch to {:?}", d.retired_at, d.replacement);
        }
        _ => return Err(err),
    }
}
```

`message` 可能是模型後端經過清理的說明：請把它當成不可信任的文字。

## 重試、逾時與冪等

- 連線錯誤與逾時（包含讀取回應主體期間）、`429` 與 `503` 會以指數退避
  重試（0.5 秒、1 秒、2 秒…… 並加上隨機抖動）；API 送出 `Retry-After` 時則恰好等待該時間。長於 `max_retry_delay` 的 `Retry-After`
  會立即回傳錯誤。不會重試的有：`409 task_not_cancellable`，以及 `details.limit` 為 `0` 的
  `429 concurrency_limit_exceeded`（該模型不對你的帳戶開放，或你的 API 金鑰自身的並行上限為 0）。
- 每個 POST 都帶有 `Idempotency-Key`（`sdk-<uuid>`），每次重試都相同：API 會重送第一次的結果，而不會
  執行並扣費兩次。`RequestOptions::idempotency_key` 能讓請求跨行程安全地重複送出（鍵保留 24 小時）。
- `409 request_in_progress` 表示同一次呼叫先前的嘗試仍在執行。它不計入重試次數：呼叫會以相同的鍵重複
  送出，最長 10 分鐘（`max_retries` 設為 0 時關閉），讓你取得第一次的結果而不是錯誤。每個 POST 的錯
  誤都會在 `idempotency_key()` 中帶有送出時使用的鍵：要再試一次，請以該鍵重複相同的呼叫，換用新的鍵
  可能會執行並扣費兩次。
  收到 `200` 之後的錯誤也一樣：失敗或中斷的串流，以及無法讀取的回應，都會帶有這個鍵。
- `RequestOptions::wait` 與 `tasks().run` 會在逾時較短時，把該次嘗試的逾時提高到等待時間加 15 秒，
  你自己的 `http_client` 設定中的 `timeout` 也一樣。其中的 `read_timeout` 無法提高：請設為 75 秒以上，這是帶 `Prefer: wait` 的呼叫最長所需的時間。
- drop 一個呼叫的 future 會立即取消它，連同重試、等待與輪詢；以 `tokio::time::timeout` 限制整個呼叫的
  時間。

## Webhook

信任每次投遞之前，先以**原始**請求主體驗證它。以 axum 為例：

```rust
use axum::{body::Bytes, extract::State, http::StatusCode};
use vber::reqwest::header::HeaderMap; // the http crate's HeaderMap, the one axum uses

async fn hook(State(client): State<vber::Client>, headers: HeaderMap, body: Bytes) -> StatusCode {
    let Ok(event) = client.webhooks().verify_headers(&body, &headers, Default::default()) else {
        return StatusCode::BAD_REQUEST; // Error::WebhookVerification
    };
    if event.r#type == "task.succeeded" {
        if let Ok(task) = event.task() { // the full task snapshot
            deliver(task);
        }
    }
    StatusCode::NO_CONTENT
}
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`；輪替密鑰期間，標頭會為
  每一組有效的密鑰各帶一個 `v1`，也可以設定多組密鑰。
- 超過 `VerifyOptions::tolerance`（預設 5 分鐘）的舊簽章一律拒絕，以防重送攻擊。
- 投遞至少一次且不保證順序：請以 `event.id`（`X-Event-Id` 標頭）去除重複。
- `vber::sign_webhook(body, secret, unix_seconds)` 會產生一個標頭，方便測試你自己的處理程式。

## 金額

金額是美元十進位字串，絕不使用浮點數。金額欄位（`cost`、`cost_estimate`、`balance`、`available`、
`min_charge`、各項限額）恰有四位小數（`"1.3955"`）；目錄的單位價格（`PriceItem::price`）有 4 到 9 位
小數（`"0.2790924"`），且從不逐項取整：一次扣費是各項「數量 × 單位價格」的總和，最後只無條件進位一次
到 $0.0001。以下輔助函式可精確解析這兩種格式：

```rust
use vber::{format_usd, to_nano_usd};

let mut total: i64 = 0;
for task in &page.data {
    if let Some(cost) = &task.cost {
        total += to_nano_usd(cost)?;
    }
}
format_usd(total); // "12.4310"

let per_second = to_nano_usd("0.2790924")?;
format_usd(30 * per_second); // "8.3728": 30 s, rounded up once
```

帶有 `increment` 的價格項目依「已開始的單位」計費：數量先向上取整至它的倍數，再套用單價（`output_second` 上的 `"1"`：
每個已開始的秒）。帶有 `output.` 條件的項目按回傳的檔案逐一計費，每個檔案各自取整。這些計算交給 `quote()` 即可。

## 回應中繼資料與原始 JSON

每個回應都有 `meta()`（`request_id`、來自 `X-Cost` 的 `cost`、`rate_limit`、`concurrency`——來自同步生成
回應的 `X-Concurrency-*`：`limit` 為該請求所屬名額池的上限，`remaining` 為此刻還能再發起的請求數（名額
池的剩餘名額；若 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額）；名額池不設上限時為 `None`——
`idempotency_key`、`headers`）與 `raw_json()`，也就是與收到時完全相同的回應主體——包括在這個 SDK 版本之後
才加入 API 的欄位。
