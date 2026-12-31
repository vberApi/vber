---
title: Java SDK
description: 官方 Java 用戶端：支援 Java 11+，以 java.net.http 實作，透過 Maven 發布。
sdk: java
package: ai.vber:vber-sdk
version: 0.4.0
install: Maven dependency ai.vber:vber-sdk:0.4.0
order: 5
---

# Java SDK

`vber-sdk` 以 `java.net.http` 為 Java 11+ 包裝整個公開 API，唯一的相依套件是 Jackson。用戶端是
不可變且執行緒安全的：建立一個，到處共用即可。所有錯誤都是 unchecked 的 `VberException`。
English: [`DOCS.md`](DOCS.md)。

## 安裝

```xml
<dependency>
  <groupId>ai.vber</groupId>
  <artifactId>vber-sdk</artifactId>
  <version>0.4.0</version>
</dependency>
```

Gradle：`implementation("ai.vber:vber-sdk:0.4.0")`。

範例中的模型 ID 僅供參考，目前上架的模型請見[模型頁面](https://www.vber.ai/zh-TW/models)。

## 設定

```java
VberClient client = VberClient.builder()
        .timeout(Duration.ofMinutes(2))
        .maxRetries(3)
        .build();
```

所有類別分屬五個套件；`WaitOptions` 是 `Resources` 的巢狀類別：

```java
import ai.vber.sdk.*;                               // VberClient, RequestOptions, FileInput, Stream, BinaryResponse, Page, Webhooks, Money
import ai.vber.sdk.errors.*;                        // VberException, ApiException and its subclasses
import ai.vber.sdk.models.*;                        // ChatCompletion, Task, Quote, Message, Video, WebhookEvent, …
import ai.vber.sdk.params.*;                        // ChatCompletionParams, TaskCreateParams, ModelListParams, …
import ai.vber.sdk.resources.Resources.WaitOptions; // polling options of tasks().run() and tasks().await()
```

`ai.vber.sdk.Stream` 與 `java.util.stream.Stream` 同名：同一個檔案兩者都用時，請以完整套件名稱寫出其中一個。

| Builder 方法 | 預設值 | 說明 |
|---|---|---|
| `apiKey` | `VBER_API_KEY` | 你的金鑰（`sk-vb-…`）。`anonymous()` 不帶金鑰讀取公開的模型目錄。 |
| `baseUrl` | `VBER_BASE_URL`，其次為 `https://api.vber.ai` | API 來源；結尾帶 `/v1` 亦可。 |
| `timeout` | 10 分鐘 | 單次嘗試，包含讀取回應主體的時間；串流與下載則限制到收到標頭為止。送出 `Prefer: wait` 的嘗試，逾時至少會比該等待時間多 15 秒。 |
| `maxRetries` | 2 | 連線錯誤、逾時、`429` 與 `503` 之後的重試次數；設為 `0` 時，也不會等待仍在執行的請求。 |
| `maxRetryDelay` | 60 秒 | 自動等待的 `Retry-After` 上限；更長的會立即拋出。 |
| `header` | — | 附加在每個 API 請求上的標頭（下載結果時絕不送出）。 |
| `httpClient` | 不跟隨重新導向 | 你自己的 `java.net.http.HttpClient`（請維持 `Redirect.NEVER`）。 |
| `webhookSecret` | `VBER_WEBHOOK_SECRET` | `client.webhooks()` 使用的密鑰（可多組）。 |

單次呼叫的 `RequestOptions`：`idempotencyKey`、`timeout`、`maxRetries`、`header`，以及建立任務與影片時的
`wait`。每個呼叫都以它作為最後一個引數；不帶它的多載會送出 `RequestOptions.NONE`：

```java
Message reply = client.messages().create(MessageParams.of(model, 1024).message("user", "Hello"),
        RequestOptions.builder().idempotencyKey("order-42").timeout(Duration.ofSeconds(30)).build());
```

下載結果或把檔案上傳到儲存空間時，只會套用其中的 `timeout` 與 `maxRetries`：金鑰與標頭都不會送往 API 以外
的主機。參數 builder 為文件記載的欄位提供有型別的 setter，其他內容則用 `put(name, value)`，例如模型
`input_schema` 中的模型參數。

## 對話

```java
ChatCompletion completion = client.chat().completions().create(ChatCompletionParams.of("seed-2-1-turbo")
        .message("system", "You are a concise copywriter.")
        .message("user", "Write a one-line tagline for a documentary about red foxes.")
        .temperature(0.7));
completion.text();
completion.usage().cost(); // "0.0001" — the final charge, 4 decimals
```

串流同時是 `Iterable` 與 `AutoCloseable`；最後一個 chunk 帶有用量與扣費金額，`finalCompletion()` 會把
所有內容合併成一個完整的 completion：

```java
try (ChatCompletionStream stream = client.chat().completions().stream(params)) {
    for (ChatCompletionChunk chunk : stream) {
        if (!chunk.choices().isEmpty() && chunk.choices().get(0).delta().content() != null) {
            System.out.print(chunk.choices().get(0).delta().content());
        }
    }
    System.out.println(stream.usage().cost());
}
```

關閉串流會取消請求，已產生的 token 照常扣費。在結束前關閉的串流讀不到最後一個 chunk，因此其 `usage()` 維持
`null`，看不到這筆扣費。輸出開始之後才發生的錯誤，會以有型別的例外從迴圈中拋出。

### 訊息中的檔案

模型詳細資料的 `chatInputs()` 列出模型能在訊息中讀取的檔案種類：`image`、`audio`、`video`、`document`。
沒有這個欄位的模型只讀文字。

```java
ChatCompletion review = client.chat().completions().create(ChatCompletionParams.of(model)
        .messages(List.of(Map.of("role", "user", "content", List.of(
                Map.of("type", "file", "file", Map.of("file_id", file.id()), "cache_control", Map.of("type", "ephemeral")),
                Map.of("type", "video_url", "video_url", Map.of("url", "https://example.com/demo.mp4")),
                Map.of("type", "text", "text", "Does the video follow the brief?"))))));
```

`file` 部分可填[上傳檔案](#檔案)的 `file_id`，或在 `file_data` 填入 `data:` URI 或 HTTPS 網址。`messages` 以
`document` 區塊傳送文件，`responses` 則用 `input_file` 部分。一次請求能帶幾個檔案、檔案大小上限為何，見模型
`input_schema` 中 `messages` 的 `x-chat-files`；超出限制的檔案會以 `input_unprocessable` 失敗。`cache_control`
會快取到該部分為止的提示（含該部分），只對支援的模型有效，其他模型會忽略它。
`usage().promptTokensDetails()` 列出分開計費的 token：`cached_tokens`、`cache_write_tokens`、`audio_tokens`
與 `cached_audio_tokens`。

## 報價

每個生成類資源都有 `quote()`：請求會經過驗證並計價（`dry_run`），但不會執行，也不會扣費。

```java
Quote quote = client.tasks().quote(TaskCreateParams.of("seedance-2-5", Map.of("prompt", prompt, "duration", 5)));
quote.costEstimate(); // "1.4071": a conservative estimate, not a cap
quote.chargeBasis();  // "actual_usage": the charge is the price of what the model actually used
```

報價並非上限：最終扣費依實際用量（token、圖片、輸出秒數……）計算，通常低於報價，模型用量超過預估時則會高於報價——無論這次呼叫是否帶有 `max_cost_estimate`。

## 預估上限

每個計費的參數 builder 都有 `maxCostEstimate(String)`，也就是這次呼叫的預估上限，單位為美元（最多四位小數）。
預估高於它的請求會在任何工作開始之前拋出 `MaxCostEstimateExceededException`（402）；未帶 `max_tokens` 的聊天，其輸出長度限制會調低到它負擔得起的範圍（可能以 finish reason `length` 結束）。
它只檢查預估：扣費依實際用量計算，可能高於它。由 Agent 或批次作業發出的每個呼叫都應設定它。

```java
try {
    Task task = client.tasks().run(TaskCreateParams.of("seedance-2-5", Map.of("prompt", prompt, "duration", 10)).maxCostEstimate("3.0000"), null);
} catch (MaxCostEstimateExceededException e) {
    System.out.println(e.getMessage()); // nothing ran, nothing was charged
}
```

帶有 `maxCostEstimate` 的 `quote()` 會回傳帶著這個預估上限送出之請求的報價（`quote.maxCostEstimate()`）；預估高於它時則拋出同一個例外。

## 影片與其他長時間任務

`tasks().run()` 以 `Prefer: wait` 建立任務（一分鐘內完成的任務會在同一個呼叫中回傳），否則以逐漸拉長的
間隔輪詢，最後回傳成功的任務：

```java
try {
    Task task = client.tasks().run(
            TaskCreateParams.of("seedance-2-5", Map.of("prompt", "A red fox running through snow", "duration", 5)),
            WaitOptions.defaults().maxWait(Duration.ofMinutes(10)));
    task.outputUrls(); // every result URL, main artefact first
} catch (TaskFailedException e) {
    System.out.println(e.code() + " " + e.task().cost()); // "0.0000" when refunded
} catch (WaitTimeoutException e) {
    System.out.println(e.task().status());
}
```

各個步驟：

```java
Task created = client.tasks().create(params.webhookUrl(url), RequestOptions.builder().wait(Duration.ofSeconds(30)).build());
Task done = client.tasks().await(created.id(), WaitOptions.defaults().pollInterval(Duration.ofSeconds(2)));
client.tasks().cancel(created.id());
client.tasks().retrieve(created.id());
```

`run` 與 `await` 同樣以 `RequestOptions` 作為最後一個引數：`timeout`、`maxRetries` 與標頭會套用到每次輪詢，
冪等鍵則只用於建立任務。

輪詢因暫時性的原因失敗時（連線、逾時、`408`、`429`、任何 `5xx`），`run()` 與 `await()` 不會就此結束，而是
繼續輪詢；有 `Retry-After` 時會照著等待，最長 30 秒。直到達到 `maxWait`，或連續 5 分鐘沒有收到正常回應，
才會停止；後者會拋出最後一次輪詢的例外。停滯的輪詢同樣會在這個時間點中斷，但至少會等 10 秒。其他錯誤會立即結束等待。任務建立之後拋出的每個例外，都會在 `taskId()`
（其他例外為 `null`）與訊息中帶有任務 ID。任務仍會繼續執行，而且只收費一次，所以請重新等待它，不要再建立一個：

```java
Task task;
try {
    task = client.tasks().run(params, null);
} catch (VberException e) {
    if (e.taskId() == null || e instanceof TaskFailedException) {
        throw e; // no task is known to exist, or it has ended
    }
    task = client.tasks().await(e.taskId(), null); // the same task, not a second one
}
```

下載結果時不必把金鑰交給 CDN：

```java
client.tasks().downloadTo(task, Path.of("fox.mp4"));   // streams to disk
byte[] still = client.tasks().download(task, 1).bytes(); // any result
```

下載失敗時，會拋出對應其 HTTP 狀態的例外類別（404 為 `NotFoundException`，403 為
`PermissionDeniedException`），訊息為 `could not download the file: HTTP <status> from <host>`：檔案主機的
回應主體可能含有儲存空間的 bucket 與 key 名稱，因此不會納入。
下載途中斷線時，會拋出 `ConnectionException`，且不會重試。`downloadTo()` 與 `saveTo()` 會先寫入目標旁的暫存檔，
完成後才重新命名，因此下載失敗時不會留下不完整的檔案，既有的檔案也不受影響（若是連結，則是它指向的檔案；檔案權限
保持不變）。裝置或管道（`/dev/stdout`）則直接寫入。若目標所在的目錄不允許建立檔案，但目標本身可以寫入，則直接寫入目標，此時中斷的下載會留下不完整的內容。

### 包含多個檔案的結果

3D 模型、分層圖片，或附有最後一格畫面的影片，結果都不只一個檔案：除了結果本身，還有其他格式、貼圖、
材質與預覽圖。`outputFiles()` 會把每個檔案各列一次，結果本身排在最前面，並說明每個檔案是什麼；`downloadAll`
則一次全部存檔：

```java
for (OutputFile f : task.outputFiles()) {
    System.out.println(f.filename() + " " + f.type() + " " + f.role() + " " + f.format()); // role null: the result itself
}
try {
    List<SavedFile> saved = client.tasks().downloadAll(task, Path.of("out")); // out/<task id>/<filename>
} catch (DownloadException e) {
    System.out.println(e.saved().size() + " saved, " + e.failed().size() + " missing: call it again");
}
```

- 請依 `role`、`format` 與 `name` 挑選檔案，不要依位置。這個版本不認得的 role 會原樣提供。
- 以檔名互相參照的檔案（OBJ、它的 MTL 與貼圖；glTF 與它的 `.bin`）會保留 API 給的檔名，包括空格與非英文字母，並放在同一個目錄，因此仍能找到彼此。
  其他檔案依 role、名稱與順序命名，例如 `texture-base-color-1.png`。檔名不會重複。
- `size()` 以位元組計，`contentType()` 說明內容的實際類型：貼圖即使是 JPEG，也會保留 `wood.png` 這樣的檔名。
- 目錄中已有的檔案會保留。部分檔案失敗時，其餘檔案仍會存好，`downloadAll` 會拋出 `DownloadException`，並附上兩份清單；
  再呼叫一次只會下載缺少的檔案。
- 連結過期時，會重新讀取任務以取得新連結。`outputExpired()` 為 true 時，檔案已不存在。
- 影片結果會先列出影片，最後一格畫面等靜態圖排在最後；`outputUrls()` 的順序相同。

## 排隊與取消

你的帳戶在每個模型類別（`text`、`image`、`video`、`audio`、`3d`、`embedding`）各有一個並行上限，部分模型另
有自己的上限；每個對模型的請求都只計入一個名額池。超過名額池上限的任務不會被拒絕：它會以 `queued` 狀
態被接受並帶有排隊位置 `queuePosition()`（1 表示下一個開始），名額空出時依建立順序開始。任務的價格在
建立時即已固定、金額即已預授權；排隊期間不佔用名額。`onUpdate` 會收到 SDK 輪詢到的每個狀態：

```java
Task task = client.tasks().run(params, WaitOptions.defaults()
        .maxWait(Duration.ofMinutes(30))
        .onUpdate(t -> System.out.println("queued".equals(t.status()) ? "queued, position " + t.queuePosition() : t.status())));
```

只有仍在 `queued` 的任務可以取消：取消免費，預授權的金額全額釋放。任務一旦開始（`processing`），
取消會拋出 `TaskNotCancellableException`（409 `task_not_cancellable`），
任務不受影響，只依實際產出收費。執行中的任務可能退回 `queued`（保留原本的位置），
此時可再免費取消。已取消的任務帶有其 `cost`：排隊中取消的不收費；開始後由客服停止的可能有費用：

```java
if (created.isCancellable()) {
    try {
        client.tasks().cancel(created.id()); // status "canceled", cost "0.0000"
    } catch (TaskNotCancellableException e) {
        // it started in the meantime
    }
}
```

- `queuePosition()` 是你自己佇列中的位置，不是預估時間；`queuedAt()` 與 `startedAt()` 分別說明任務何
  時開始排隊、何時開始執行。
- 佇列已滿時，建立任務會以 `QueueFullException`（429 `queue_full`）拒絕：不會建立任務、不會扣費，
  `details()`（`category`、`model`、`queued`、`queue_limit`）會指出是哪個名額池。排隊超過最長排隊時
  間的任務會以 `queue_timeout` 失敗，且不收費。
- `maxWait` 只限制你等待的時間：超過後 `WaitTimeoutException` 會帶著最後一次取得的狀態，而任務仍會繼
  續排隊或執行。
- 同步請求從不排隊：超過上限時會以 `RateLimitException`（`concurrency_limit_exceeded`）拒絕。其回應會
  回報名額池：`meta().concurrencyLimit()` 為名額池的上限，`concurrencyRemaining()` 為此刻還能再發起的
  請求數——即名額池的剩餘名額；若你的 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額。因金鑰自身
  的上限而被拒時不指明名額池（`details()` 只有金鑰的 `limit` 與 `in_use`，沒有 `category`），也不帶
  `X-Concurrency-*` 標頭。同步請求與你的任務共用名額池，因此大量的同步請求會延後同一名額池中排隊任務的
  開始時間。
- `account().retrieve()` 會列出每個名額池的上限，以及使用中與排隊中的數量。列在
  `concurrency().models()` 中的模型有自己的名額池；其他模型都計入其類別的名額池。

## 列表與分頁

```java
Page<Task> page = client.tasks().list(new TaskListParams().status("succeeded").limit(50));
page.data(); // this page; hasNextPage(), nextPage()
for (Task t : page) {
    // every task, fetching the next pages lazily
}
```

## 圖片、向量與音訊

```java
ImagesResponse images = client.images().generate(ImageGenerateParams.of("seedream-5-5", "A red fox in fresh snow").size("1024x1024"));
images.data().get(0).url();

client.images().edit(ImageEditParams.of(model, "Snowy pine forest background").image(FileInput.of(Path.of("fox.png"))));
client.images().edit(ImageEditParams.of(model, "Snowy pine forest background").image(FileInput.of(pngBytes, "fox.png", "image/png")));
// image / mask: URL strings go as JSON, FileInput values as multipart

EmbeddingsResponse vectors = client.embeddings().create(EmbeddingParams.of(model, List.of("red fox", "arctic fox")));

try (BinaryResponse speech = client.audio().speech().create(SpeechParams.of(model, "Red foxes hunt by sound.", voice))) {
    speech.meta().cost(); // charge from X-Cost
    speech.saveTo(Path.of("fox.mp3"));
}

TranscriptionResponse text = client.audio().transcriptions().create(TranscriptionParams.of(model, FileInput.of(Path.of("clip.mp3"))));
```

`FileInput.of(path)` 讀取本機檔案，並依副檔名推測內容類型。`FileInput.of(bytes, filename, contentType)`
接受已在記憶體中的位元組，例如你自己的伺服器收到的上傳檔案；內容類型為 `null` 時依檔名推測。

回傳不只一個結果的模型會說明每個檔案的身分：分層圖片的底圖與圖層，每張圖都帶有 `role`（`base`、`layer`）、`index`（圖層在堆疊中的層次，`0` 為最底層）、`name`、`description` 與 `box`（在底圖上的位置，像素，`[left, top, right, bottom]`）；任務則在 `output.outputs` 以同樣的欄位列出它產生的每個檔案。請依 `role` 挑選檔案，不要依位置；這些欄位都是選填。[文件](https://www.vber.ai/zh-TW/docs)的「圖片」一章有範例。

## 檔案

```java
FileObject file = client.files().upload(FileInput.of(Path.of("first-frame.png")));
client.tasks().run(TaskCreateParams.of("seedance-2-5", Map.of("prompt", prompt, "image_url", file.url())), null);
```

SDK 會以檔案的 SHA-256 登記它、把位元組上傳到預先簽署的網址（不附帶你的金鑰），並等到檔案狀態為
`ready`。記憶體中的位元組以 `FileInput.of(bytes, filename, contentType)` 同樣上傳；上傳必須有內容類型。

網址參數也接受你自行存放的檔案網址。檔案會在請求執行時讀取，因此網址必須能公開存取、不需登入，並維持到
請求結束；任務可能先在佇列中等候。檔案無法讀取，或不被模型接受時，會以 `InputUnprocessableException` 失敗，
原因寫在訊息中；若任務已建立，則任務會以代碼 `input_unprocessable` 失敗。先上傳檔案可避免這兩種情況：檔案在
到期之前都能讀取，類型與大小也會在使用前先行檢查。參數接受的類型與大小，見模型 `input_schema` 中該參數的
`x-file`。大小上限見[文件](https://www.vber.ai/zh-TW/docs)的「檔案」一章。

## 資源庫

以 `FileUploadParams.library()`（`purpose: "library"`）上傳的檔案會保留在帳戶的資源庫中，直到你刪除為止
（一次性的輸入檔會在一天後過期）。資源庫以 SHA-256 去除重複：上傳資源庫已有的內容時，會直接回傳既有的檔案，
不會再次傳送。凡是接受 URL 的輸入參數，都可以直接填入資源庫檔案的 id（`file_…`）。`list` 可依資料夾、類型、
標籤與檔名篩選；`update` 可重新命名、搬移與更換標籤；`delete` 會釋出空間；`downloadContent` 會下載內容；
`usage` 會回報配額（`bytesUsed()` 與 `bytesLimit()`）以及各資料夾的用量。

**資源庫需要先開通一次。** 帳戶開通資源庫之前，無法加入任何檔案：到控制台的「資源庫」頁面開通，或呼叫
`client.files().enable()`。開通免費，每個帳戶只需一次；平台可能要求帳戶的累計儲值金額先達到門檻（`minPaid()`；
`"0.0000"` 代表沒有條件）。`usage` 會告訴你帳戶目前的狀態：`enabled()`，以及尚未開通時的 `minPaid()`、`paid()`
與 `eligible()`（現在開通是否會成功）。門檻未達到時，開通會以 `BadRequestException`（`invalid_parameter`）失敗，訊息中會寫明這兩個金額；
上傳到尚未開通的資源庫則會收到 `purpose` 上的 `invalid_parameter`。`upload` 不會替你開通資源庫。

```java
FileUsage library = client.files().usage();
if (!library.enabled()) {
    if (library.eligible()) {
        client.files().enable(); // once per account, free
    } else {
        System.out.println("opens at " + library.minPaid() + " paid in total; " + library.paid() + " so far");
    }
}
```

```java
FileObject ref = client.files().upload(FileInput.of(Path.of("fox.png")),
        FileUploadParams.library().folder("characters/fox").tags(List.of("reference")));
client.tasks().run(TaskCreateParams.of("seedance-2-5", Map.of("prompt", prompt, "image_url", ref.id())), null);

for (FileObject f : client.files().list(new FileListParams().folder("characters/fox"))) {
    System.out.println(f.filename() + " " + f.size());
}
FileUsage usage = client.files().usage();
System.out.println(usage.bytesUsed() + " / " + usage.bytesLimit());
```

資源庫檔案的 `expiresAt()` 為 `null`。

## 帳戶與模型

```java
Account account = client.account().retrieve();
account.available();
account.concurrency().categories(); // per category: limit() (null: unlimited), inUse(), queued()
account.concurrency().models();     // models with a pool of their own

ModelList models = client.models().list(new ModelListParams().modality("video"));
ModelDetail detail = client.models().retrieve("seedance-2-5"); // inputSchema(), outputSchema(), pricing()
```

即將下架的模型，`status()` 為 `"deprecated"`，仍可正常呼叫。`retiresAt()`（Unix 秒；未設定結束時間時為 `null`）
是它停止服務的時間：屆時模型會從清單移除，呼叫它在 90 天內會得到 `model_retired`，之後則是 `model_not_found`。`replacement()` 是建議改用的模型 ID，
有指定時才會出現。

`status()` 為 `"preview"` 的模型是你的帳戶可在上架前呼叫的模型：它不會出現在列表中，只有詳情會是這個狀態，
參數與價格仍可能調整。對不能呼叫它的帳戶而言，這個名稱不存在（`model_not_found`）。

## 相容介面

也提供 OpenAI Videos、Anthropic Messages 與 OpenAI Responses，方便沿用既有的程式碼：

```java
Video video = client.videos().create(VideoCreateParams.of("seedance-2-5").prompt(prompt).seconds("5"),
        RequestOptions.builder().wait(Duration.ofSeconds(30)).build());
byte[] mp4 = client.videos().downloadContent(video.id(), null).bytes(); // or "thumbnail"

Message message = client.messages().create(MessageParams.of(model, 1024).message("user", "Hello"));
try (Stream<StreamEvent> events = client.messages().stream(MessageParams.of(model, 1024).message("user", "Hello"))) {
    for (StreamEvent e : events) {
        System.out.println(e.type());
    }
}

Response response = client.responses().create(ResponseParams.of(model, "Write a tagline."));
response.outputText();
```

## 錯誤

API 錯誤是 `ApiException`（`status()`、`type()`、`code()`、`param()`、`requestId()`、`retryAfter()`、
`details()`），其類別依錯誤碼而定：

| 類別 | HTTP | 錯誤碼 |
|---|---|---|
| `BadRequestException` | 400 | `invalid_parameter`、`missing_parameter`、`unsupported_parameter`、`invalid_json` |
| `AuthenticationException` | 401 | `invalid_api_key`、`revoked_api_key` |
| `BillingException` | 402 | `insufficient_balance`、`spend_limit_exceeded`、`account_restricted` |
| `MaxCostEstimateExceededException` | 402 | `max_cost_estimate_exceeded` |
| `PermissionDeniedException` | 403 | `account_suspended`、`ip_not_allowed`、`scope_not_allowed` |
| `NotFoundException` | 404 | `model_not_found`、`resource_not_found` |
| `ModelRetiredException` | 404 | `model_retired` |
| `ConflictException` | 409 | `request_in_progress` |
| `TaskNotCancellableException` | 409 | `task_not_cancellable` |
| `IdempotencyKeyReusedException` | 422 | `idempotency_key_reused` |
| `ContentRejectedException` | 422 | `content_rejected` |
| `InputUnprocessableException` | 422 | `input_unprocessable` |
| `RateLimitException` | 429 | `concurrency_limit_exceeded`、`rate_limit_exceeded`、`rejection_rate_exceeded` |
| `QueueFullException` | 429 | `queue_full` |
| `InternalServerException` | 500 | `internal_error` |
| `GenerationFailedException` | 502 | `generation_failed` |
| `ServiceUnavailableException` | 503 | `service_unavailable` |
| `GatewayTimeoutException` | 504 | `timeout` |

`MaxCostEstimateExceededException` 繼承 `BillingException`，422 類別繼承 `UnprocessableEntityException`，5xx
類別繼承 `ServerException`。傳輸層的失敗是 `ConnectionException` 與繼承它的 `ApiTimeoutException`，讀取回應主體
或串流途中斷線時也一樣；以上全部都繼承 `VberException`。

`TaskNotCancellableException` 繼承 `ConflictException`，`QueueFullException` 繼承
`RateLimitException`。呼叫本身從不拋出 `queue_timeout`：它是排隊超過最長排隊時間的任務（不收費）其
`TaskFailedException` 的 `code()`。

```java
try {
    client.tasks().create(params);
} catch (QueueFullException e) {
    System.out.println(e.details().get("queued") + " tasks already queued; retry after " + e.retryAfter());
} catch (ApiException e) {
    log.warn("{} {} ({})", e.code(), e.getMessage(), e.requestId()); // quote the request id to support
}
```

曾經上架、在最近 90 天內下架的模型，會回 `model_retired` 而不是 `model_not_found`。`ModelRetiredException` 繼承 `NotFoundException`，
原本處理模型不存在的程式碼仍會接到它；它不會重試，也不收費。`retiredAt()` 是模型下架的時間（Unix 秒），`replacement()`
是替代模型的 ID；沒有指定替代模型或替代模型已不再販售時為 `null`。超過 90 天後，這個 ID 會和任何不存在的名稱一樣回
`model_not_found`。替代模型接受的輸入與價格可能不同：改用之前先讀取它的模型詳情。

```java
try {
    client.tasks().create(params);
} catch (ModelRetiredException e) {
    // retiredAt() is Unix seconds; replacement() is null when no model is named
    System.out.println("retired at " + e.retiredAt() + "; switch to " + e.replacement());
}
```

## 重試與冪等

連線錯誤、逾時、`429` 與 `503` 會以指數退避重試；API 送出 `Retry-After` 時
則恰好等待該時間（長於 `maxRetryDelay` 的會立即拋出）。不會重試的有：`409 task_not_cancellable`，以及
`details().get("limit")` 為 `0` 的 `429 concurrency_limit_exceeded`（該模型不對你的帳戶開放，或你的
API 金鑰自身的並行上限為 0）。每個 POST 都帶有 `Idempotency-Key`（`sdk-<uuid>`），每次重試都相同；設定
`idempotencyKey`，就能讓請求跨行程安全地重複送出（鍵保留 24 小時）。讀取 JSON 回應途中斷線，也會以同樣方式
重試；已經開始的串流或下載則不會。

`409 request_in_progress` 表示同一次呼叫先前的嘗試仍在執行。它不計入重試次數：呼叫會以相同的鍵重複送
出，最長 10 分鐘（`maxRetries` 設為 0 時關閉），讓你取得第一次的結果而不是錯誤。每個 POST 的錯誤都會
在 `idempotencyKey()` 中帶有送出時使用的鍵：要再試一次，請以該鍵重複相同的呼叫，換用新的鍵可能會執行
並扣費兩次。
收到 `200` 之後的錯誤也一樣：失敗或中斷的串流，以及無法讀取的回應，都會帶有這個鍵。

## Webhook

信任每次投遞之前，先以**原始**請求主體驗證它：

```java
WebhookEvent event;
try {
    event = client.webhooks().verify(rawBody, headers); // rawBody: byte[] or String; headers: Map<String, String or List<String>>
} catch (WebhookVerificationException e) {
    return 400;
}
if ("task.succeeded".equals(event.type())) {
    deliver(Webhooks.task(event)); // the full task snapshot
}
```

- `rawBody` 是收到時原封不動的主體，型別為 `byte[]` 或 `String`（以 UTF-8 編碼後檢查簽章）；絕不能是框架
  解析後再序列化的 JSON。`headers` 是請求的標頭，名稱大小寫不拘，每個值為 `String` 或 `List<String>`。
- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`；輪替密鑰期間，標頭會為
  每一組有效的密鑰各帶一個 `v1`，也可以設定多組密鑰。
- 超過五分鐘的舊簽章一律拒絕，以防重送攻擊（`Webhooks.verify(body, header, secrets, tolerance, now)`
  可設定其他容許時間）。
- 投遞至少一次且不保證順序：請以 `event.id()`（`X-Event-Id` 標頭）去除重複。
- `Webhooks.sign(body, secret, Instant.now())` 會產生一個標頭，方便測試你自己的處理程式；`body` 可以是
  `byte[]` 或 `String`。

## 金額

金額是美元十進位字串，絕不使用浮點數。金額欄位（`cost`、`cost_estimate`、`balance`、`available`、
`min_charge`、各項限額）恰有四位小數（`"1.3955"`）；目錄的單位價格（`PriceItem.price()`）有 4 到 9 位
小數（`"0.2790924"`），且從不逐項取整：一次扣費是各項「數量 × 單位價格」的總和，最後只無條件進位一次
到 $0.0001。以下輔助函式可精確解析這兩種格式：

```java
long total = 0;
for (Task t : page.data()) {
    total += Money.toNanoUsd(t.cost() == null ? "0" : t.cost());
}
Money.formatUsd(total); // "12.4310"
Money.formatUsd(30 * Money.toNanoUsd("0.2790924")); // "8.3728": 30 s, rounded up once
```

帶有 `increment()` 的價格項目依「已開始的單位」計費：數量先向上取整至它的倍數，再套用單價（`output_second` 上的 `"1"`：
每個已開始的秒）。帶有 `output.` 條件的項目按回傳的檔案逐一計費，每個檔案各自取整。這些計算交給 `quote()` 即可。

## 回應中繼資料與未知欄位

每個回應都有 `meta()`（`requestId()`、來自 `X-Cost` 的 `cost()`、速率限制數值、`concurrencyLimit()` 與
`concurrencyRemaining()`——來自同步生成回應的 `X-Concurrency-*`：前者為該請求所屬名額池的上限，後者為此
刻還能再發起的請求數（名額池的剩餘名額；若 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額）；名
額池不設上限時為 null——`idempotencyKey()`、`headers()`）。在這個 SDK 版本之後才加入 API 的欄位，可以透
過 `extra()` 與 `get(name)` 讀取。
