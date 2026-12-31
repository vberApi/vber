---
title: Go SDK
description: 官方 Go 用戶端：只用標準函式庫、支援 context、以迭代器處理分頁。
sdk: go
package: go.vber.ai/sdk
version: 0.4.0
install: go get go.vber.ai/sdk
order: 3
---

# Go SDK

`go.vber.ai/sdk` 只用標準函式庫包裝整個公開 API。每個呼叫都接受 `context.Context`；用戶端可以安全地
同時供多個 goroutine 使用。需要 Go 1.23+。English: [`DOCS.md`](DOCS.md)。

## 安裝

```sh
go get go.vber.ai/sdk
```

```go
import vber "go.vber.ai/sdk"
```

範例中的模型 ID 僅供參考，目前上架的模型請見[模型頁面](https://www.vber.ai/zh-TW/models)。

## 設定

```go
client, err := vber.NewClient(
	vber.WithTimeout(2*time.Minute),
	vber.WithMaxRetries(3),
)
```

| 選項 | 預設值 | 說明 |
|---|---|---|
| `WithAPIKey` | `VBER_API_KEY` | 你的金鑰（`sk-vb-…`）。`WithAnonymous()` 不帶金鑰讀取公開的模型目錄。 |
| `WithBaseURL` | `VBER_BASE_URL`，其次為 `https://api.vber.ai` | API 來源；結尾帶 `/v1` 亦可。 |
| `WithTimeout` | 10 分鐘 | 單次緩衝式嘗試的時間上限，包含讀取回應主體；串流與下載由 context 控制。 |
| `WithMaxRetries` | 2 | 連線錯誤、逾時、`429` 與 `503` 之後的重試次數；設為 `0` 時，也不會等待仍在執行的請求。 |
| `WithMaxRetryDelay` | 60 秒 | 自動等待的 `Retry-After` 上限；更長的會立即回傳錯誤。 |
| `WithHeader` | — | 附加在每個 API 請求上的標頭（下載結果時絕不送出）。 |
| `WithHTTPClient` | `&http.Client{}` | 你自己的用戶端（代理伺服器、transport、測試）。 |
| `WithWebhookSecret` | `VBER_WEBHOOK_SECRET` | `client.Webhooks` 使用的密鑰（可多組）。 |

單次呼叫的選項：`WithIdempotencyKey`、`WithRequestTimeout`、`WithRetries`、`WithRequestHeader`，以及
建立任務與影片時的 `WithWait`。

請求 struct 為文件記載的欄位提供有型別的欄位，其他內容則放進 `Extra`，例如模型 `input_schema` 中的
模型參數。選填的數值請用 `vber.Ptr(0.2)`。

## 對話

```go
out, err := client.Chat.Completions.New(ctx, vber.ChatCompletionParams{
	Model: "seed-2-1-turbo",
	Messages: []vber.ChatMessage{
		{Role: "system", Content: "You are a concise copywriter."},
		{Role: "user", Content: "Write a one-line tagline for a documentary about red foxes."},
	},
	Temperature: vber.Ptr(0.7),
})
fmt.Println(out.Choices[0].Message.Text())
fmt.Println(out.Usage.Cost) // "0.0001" — the final charge, 4 decimals
```

串流的讀法與 `bufio.Scanner` 相同，用完務必 `Close`。最後一個 chunk 帶有用量與扣費金額，
`FinalCompletion` 則把讀到的所有內容合併成一個完整的 completion：

```go
stream, err := client.Chat.Completions.NewStreaming(ctx, params)
if err != nil {
	return err
}
defer stream.Close()
for stream.Next() {
	chunk := stream.Current()
	if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != nil {
		fmt.Print(*chunk.Choices[0].Delta.Content)
	}
}
if err := stream.Err(); err != nil { // a typed *APIError when the stream ended with an error event
	return err
}
fmt.Println(stream.Usage.Cost)
```

`Close` 也能提早結束串流，可從任何 goroutine 呼叫：之後 `Next` 回傳 `false`，`Err` 維持 `nil`。
取消 context 同樣會取消請求，此時 `Err` 回傳包裝了 context 錯誤的 `*ConnectionError`。
無論哪一種，已產生的 token 照常扣費。

### 訊息中的檔案

模型詳細資料的 `ChatInputs` 列出模型能在訊息中讀取的檔案種類：`image`、`audio`、`video`、`document`。
沒有這個欄位的模型只讀文字。

```go
review, err := client.Chat.Completions.New(ctx, vber.ChatCompletionParams{
	Model: model,
	Messages: []vber.ChatMessage{{Role: "user", Content: []map[string]any{
		{"type": "file", "file": map[string]any{"file_id": file.ID}, "cache_control": map[string]any{"type": "ephemeral"}},
		{"type": "video_url", "video_url": map[string]any{"url": "https://example.com/demo.mp4"}},
		{"type": "text", "text": "Does the video follow the brief?"},
	}}},
})
```

`file` 部分可填[上傳檔案](#檔案)的 `file_id`，或在 `file_data` 填入 `data:` URI 或 HTTPS 網址。`messages` 以
`document` 區塊傳送文件，`responses` 則用 `input_file` 部分。一次請求能帶幾個檔案、檔案大小上限為何，見模型
`input_schema` 中 `messages` 的 `x-chat-files`；超出限制的檔案會以 `input_unprocessable` 失敗。`cache_control`
會快取到該部分為止的提示（含該部分），只對支援的模型有效，其他模型會忽略它。
`Usage.PromptTokensDetails` 列出分開計費的 token：`cached_tokens`、`cache_write_tokens`、`audio_tokens`
與 `cached_audio_tokens`。

## 報價

每個生成類服務都有 `Quote`：請求會經過驗證並計價（`dry_run`），但不會執行，也不會扣費。

```go
q, err := client.Tasks.Quote(ctx, vber.TaskCreateParams{Model: "seedance-2-5", Input: input})
fmt.Println(q.CostEstimate) // "1.4071": a conservative estimate, not a cap
fmt.Println(q.ChargeBasis)  // "actual_usage": the charge is the price of what the model actually used
```

`Chat.Completions`、`Embeddings`、`Images`、`Audio.Speech`、`Tasks`、`Videos`、`Messages` 與
`Responses` 都提供這個方法。報價並非上限：最終扣費依實際用量（token、圖片、輸出秒數……）計算，
通常低於報價，模型用量超過預估時則會高於報價——無論這次呼叫是否帶有 `max_cost_estimate`。

## 預估上限

每個計費的 params struct 都有 `MaxCostEstimate`，也就是這次呼叫的預估上限，單位為美元（字串，最多四位小數；
空字串代表不設上限）。預估高於它的請求會在任何工作開始之前以 `ErrMaxCostEstimateExceeded`（402，同時符合
`ErrBilling`）失敗；未帶 `max_tokens` 的聊天，其輸出長度限制會調低到它負擔得起的範圍（可能以 finish reason `length` 結束）。
它只檢查預估：扣費依實際用量計算，可能高於它。
由 Agent 或批次作業發出的每個呼叫都應設定它。

```go
task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{Model: "seedance-2-5", Input: input, MaxCostEstimate: "1.5000"}, vber.WaitOptions{})
if errors.Is(err, vber.ErrMaxCostEstimateExceeded) {
	// nothing ran, nothing was charged
}
```

帶有 `MaxCostEstimate` 的 `Quote` 會回傳帶著這個預估上限送出之請求的報價（`q.MaxCostEstimate`）；預估高於它時則回傳同一個錯誤。

## 影片與其他長時間任務

`Tasks.Run` 以 `Prefer: wait` 建立任務（一分鐘內完成的任務會在同一個呼叫中回傳），否則以逐漸拉長的
間隔輪詢，最後回傳成功的任務：

```go
task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{
	Model: "seedance-2-5",
	Input: map[string]any{"prompt": "A red fox running through snow", "duration": 5, "resolution": "720p"},
}, vber.WaitOptions{MaxWait: 10 * time.Minute})

var failed *vber.TaskFailedError
var late *vber.WaitTimeoutError
switch {
case errors.As(err, &failed):
	log.Printf("task %s %s: %s", failed.Task.ID, failed.Task.Status, failed.Code()) // Task.Cost is "0.0000" when refunded
case errors.As(err, &late):
	log.Printf("still %s", late.Task.Status)
case err != nil:
	return err
}
fmt.Println(task.OutputURLs()) // every result URL, main artefact first
```

單次輪詢失敗不會結束等待。連線中斷、輪詢逾時，或 API 回應 `408`、`429` 或任何 5xx 時，SDK 會繼續輪詢
（有 `Retry-After` 就先等待該時間，最多 30 秒），直到 `MaxWait`，或連續 5 分鐘沒有得到正常回應為止；
後者會回傳最後一次輪詢的錯誤。停滯的輪詢同樣會在這個時間點中斷，但至少會等 10 秒。其他回應（`401`、`404`……）以及上限為 `0` 的 `429` 會立即結束等待。

任務建立之後回傳的每個錯誤都會指出是哪個任務：訊息中與 `TaskID` 欄位都有它的 ID（`*APIError`、
`*ConnectionError`、`*WaitTimeoutError`、`*TaskFailedError`，以及 context 結束時的 `*WaitCanceledError`），
`Run` 也會一併回傳任務最後的狀態。任務仍會繼續，並依實際產出收費：請再次等待同一個任務，不要重新執行而
多付一次費用：

```go
task, err := client.Tasks.Run(ctx, params, vber.WaitOptions{})
if err != nil && task != nil && !task.Status.Terminal() {
	log.Print(err)                                                  // names the task
	task, err = client.Tasks.Wait(ctx, task.ID, vber.WaitOptions{}) // the same task, not a second one
}
```

各個步驟也可以單獨使用：

```go
created, err := client.Tasks.New(ctx, params, vber.WithWait(30*time.Second))
done, err := client.Tasks.Wait(ctx, created.ID, vber.WaitOptions{PollInterval: 2 * time.Second})
_, err = client.Tasks.Cancel(ctx, created.ID)
one, err := client.Tasks.Get(ctx, created.ID)
```

下載結果時不必把金鑰交給 CDN：

```go
n, err := client.Tasks.DownloadTo(ctx, task, "fox.mp4") // streams to disk
file, err := client.Tasks.Download(ctx, task, 1)        // any result: a *BinaryResponse; read file.Body, or Bytes()/WriteTo(); Close it
```

`Download`、`Videos.DownloadContent` 與 `Audio.Speech.New` 回傳的是 `*vber.BinaryResponse`，而不是
`io.Reader`。從 CDN 下載失敗時回傳依 HTTP 狀態分類的 `*APIError`，訊息為
`could not download the file: HTTP <status> from <host>`；儲存服務的錯誤內容不會保留。
下載或串流中途斷線時會得到 `*ConnectionError`，且不會重試。`DownloadTo` 會先寫入目標旁的暫存檔，完整
下載後才改名，因此中斷的下載不會留下不完整的檔案，也不會損壞既有的檔案。若目標所在的目錄不允許建立檔案，但目標本身可以寫入，則直接寫入目標，此時中斷的下載會留下不完整的內容。

結果檔案在 `task.ExpiresAt` 到期（預設為 7 天）。

### 包含多個檔案的結果

3D 模型、分層圖片，或附有最後一格畫面的影片，結果都不只一個檔案：除了結果本身，還有其他格式、貼圖、
材質與預覽圖。`OutputFiles` 會把每個檔案各列一次，結果本身排在最前面，並說明每個檔案是什麼；`DownloadAll`
則一次全部存檔：

```go
for _, f := range task.OutputFiles() {
	fmt.Println(f.Filename, f.Type, f.Role, f.Format, f.Name) // no Role: the result itself
}
saved, err := client.Tasks.DownloadAll(ctx, task, "out") // out/<task id>/<filename>
var missing *vber.DownloadError
if errors.As(err, &missing) {
	fmt.Println(len(missing.Saved), "saved,", len(missing.Failed), "missing: call it again")
}
```

- 請依 `role`、`format` 與 `name` 挑選檔案，不要依位置。這個版本不認得的 role 會原樣提供。
- 以檔名互相參照的檔案（OBJ、它的 MTL 與貼圖；glTF 與它的 `.bin`）會保留 API 給的檔名，包括空格與非英文字母，並放在同一個目錄，因此仍能找到彼此。
  其他檔案依 role、名稱與順序命名，例如 `texture-base-color-1.png`。檔名不會重複。
- `Size` 以位元組計，`ContentType` 說明內容的實際類型：貼圖即使是 JPEG，也會保留 `wood.png` 這樣的檔名。
- 目錄中已有的檔案會保留。部分檔案失敗時，其餘檔案仍會存好，`DownloadAll` 會回傳 `*DownloadError`，並附上兩份清單；
  再呼叫一次只會下載缺少的檔案。
- 連結過期時，會重新讀取任務以取得新連結。`OutputExpired` 為 true 時，檔案已不存在。
- 影片結果會先列出影片，最後一格畫面等靜態圖排在最後；`OutputURLs` 的順序相同。

## 排隊與取消

你的帳戶在每個模型類別（`text`、`image`、`video`、`audio`、`3d`、`embedding`）各有一個並行上限，部分模型另
有自己的上限；每個對模型的請求都只計入一個名額池。超過名額池上限的任務不會被拒絕：它會以 `queued` 狀
態被接受並帶有排隊位置 `QueuePosition`（1 表示下一個開始），名額空出時依建立順序開始。任務的價格在建
立時即已固定、金額即已預授權；排隊期間不佔用名額。`OnUpdate` 會收到 SDK 輪詢到的每個狀態：

```go
task, err := client.Tasks.Run(ctx, params, vber.WaitOptions{
	MaxWait: 30 * time.Minute,
	OnUpdate: func(t *vber.Task) {
		if t.Status == vber.TaskQueued && t.QueuePosition != nil {
			log.Printf("queued, position %d", *t.QueuePosition)
		} else {
			log.Print(t.Status)
		}
	},
})
```

只有仍在 `queued` 的任務可以取消：取消免費，預授權的金額全額釋放。任務一旦開始（`processing`），
取消會回傳符合 `ErrTaskNotCancellable` 的錯誤（409 `task_not_cancellable`），
任務不受影響，只依實際產出收費。執行中的任務可能退回 `queued`（保留原本的位置），
此時可再免費取消。已取消的任務帶有其 `cost`：排隊中取消的不收費；開始後由客服停止的可能有費用：

```go
if created.Status.Cancellable() {
	_, err := client.Tasks.Cancel(ctx, created.ID) // status "canceled", cost "0.0000"
	if err != nil && !errors.Is(err, vber.ErrTaskNotCancellable) {
		return err
	} // ErrTaskNotCancellable: it started in the meantime
}
```

- `QueuePosition` 是你自己佇列中的位置，不是預估時間；`QueuedAt` 與 `StartedAt` 分別說明任務何時開始
  排隊、何時開始執行。
- 佇列已滿時，建立任務會以 `ErrQueueFull`（429 `queue_full`）拒絕：不會建立任務、不會扣費，`Details`
  （`Category`、`Model`、`Queued`、`QueueLimit`）會指出是哪個名額池。排隊超過最長排隊時間的任務會以
  `queue_timeout` 失敗，且不收費。
- `MaxWait` 只限制你等待的時間：超過後 `*WaitTimeoutError` 會帶著最後一次取得的狀態，而任務仍會繼續
  排隊或執行。
- 同步請求從不排隊：超過上限時會以 `ErrRateLimit`（`concurrency_limit_exceeded`）拒絕。其回應會在
  `Meta().Concurrency` 中回報名額池：`Limit` 為名額池的上限，`Remaining` 為此刻還能再發起的請求數——即
  名額池的剩餘名額；若你的 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額。因金鑰自身的上限而被
  拒時不指明名額池（`Details` 只有金鑰的 `Limit` 與 `InUse`，沒有 `Category`），也不帶
  `X-Concurrency-*` 標頭。同步請求與你的任務共用名額池，因此大量的同步請求會延後同一名額池中排隊任務的
  開始時間。
- `Account.Get` 會列出每個名額池的上限，以及使用中與排隊中的數量。列在 `Concurrency.Models` 中的模型
  有自己的名額池；其他模型都計入其類別的名額池。

## 列表與分頁

```go
page, err := client.Tasks.List(ctx, vber.TaskListParams{Status: vber.TaskSucceeded, Limit: 50})

for task, err := range client.Tasks.ListAll(ctx, vber.TaskListParams{Limit: 100}) {
	if err != nil {
		return err
	}
	fmt.Println(task.ID, task.Status)
}
```

## 圖片、向量與音訊

```go
images, err := client.Images.Generate(ctx, vber.ImageGenerateParams{Model: "seedream-5-5", Prompt: "A red fox in fresh snow", Size: "1024x1024"})
fmt.Println(images.Data[0].URL)

f, _ := os.Open("fox.png")
edited, err := client.Images.Edit(ctx, vber.ImageEditParams{
	Model: model, Prompt: "Snowy pine forest background",
	ImageFiles: []vber.FileData{{Filename: "fox.png", ContentType: "image/png", Reader: f}}, // or Image: URLs
})

vectors, err := client.Embeddings.New(ctx, vber.EmbeddingParams{Model: model, Input: []string{"red fox", "arctic fox"}})
v, err := vectors.Vector(0)

speech, err := client.Audio.Speech.New(ctx, vber.SpeechParams{Model: model, Input: "Red foxes hunt by sound.", Voice: voice})
fmt.Println(speech.Meta().Cost) // charge from X-Cost
_, err = speech.WriteTo(out)

text, err := client.Audio.Transcriptions.New(ctx, vber.TranscriptionParams{Model: model, File: vber.FileData{Filename: "clip.mp3", Reader: clip}})
```

回傳不只一個結果的模型會說明每個檔案的身分：分層圖片的底圖與圖層，每張圖都帶有 `role`（`base`、`layer`）、`index`（圖層在堆疊中的層次，`0` 為最底層）、`name`、`description` 與 `box`（在底圖上的位置，像素，`[left, top, right, bottom]`）；任務則在 `output.outputs` 以同樣的欄位列出它產生的每個檔案。請依 `role` 挑選檔案，不要依位置；這些欄位都是選填。[文件](https://www.vber.ai/zh-TW/docs)的「圖片」一章有範例。

## 檔案

圖片、音訊、影片、3D 或文件檔案只需上傳一次，再把回傳的網址傳給任何網址參數即可。SDK 會以檔案的 SHA-256
登記它、把位元組上傳到預先簽署的網址（不附帶你的金鑰），並等到檔案狀態為 `ready`：

```go
data, _ := os.ReadFile("first-frame.png")
file, err := client.Files.Upload(ctx, "first-frame.png", "image/png", data)
task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{Model: "seedance-2-5", Input: map[string]any{"prompt": prompt, "image_url": *file.URL}}, vber.WaitOptions{})
```

網址參數也接受你自行存放的檔案網址。檔案會在請求執行時讀取，因此網址必須能公開存取、不需登入，並維持到
請求結束；任務可能先在佇列中等候。檔案無法讀取，或不被模型接受時，會以 `ErrInputUnprocessable` 失敗，
原因寫在訊息中；若任務已建立，則任務會以代碼 `input_unprocessable` 失敗。先上傳檔案可避免這兩種情況：檔案在
到期之前都能讀取，類型與大小也會在使用前先行檢查。參數接受的類型與大小，見模型 `input_schema` 中該參數的
`x-file`。大小上限見[文件](https://www.vber.ai/zh-TW/docs)的「檔案」一章。

## 資源庫

以 `Purpose: vber.FilePurposeLibrary`（`Files.UploadWith`）上傳的檔案會保留在帳戶的資源庫中，直到你刪除為止
（一次性的輸入檔會在一天後過期）。資源庫以 SHA-256 去除重複：上傳資源庫已有的內容時，會直接回傳既有的檔案，
不會再次傳送。凡是接受 URL 的輸入參數，都可以直接填入資源庫檔案的 id（`file_…`）。`Files.List` / `Files.ListAll`
可依資料夾、類型、標籤與檔名篩選；`Files.Update` 可重新命名、搬移與更換標籤；`Files.Delete` 會釋出空間；
`Files.DownloadContent` 會下載內容；`Files.Usage` 會回報配額（`BytesUsed` 與 `BytesLimit`）以及各資料夾的用量。
在 `FileListParams` 與 `FileUpdateParams` 中，`Folder: vber.Ptr("")` 代表最上層，`Folder` 為 nil 則代表
「所有資料夾」／「不變更」。

**資源庫需要先開通一次。** 帳戶開通資源庫之前，無法加入任何檔案：到控制台的「資源庫」頁面開通，或呼叫
`client.Files.Enable(ctx)`。開通免費，每個帳戶只需一次；平台可能要求帳戶的累計儲值金額先達到門檻（`MinPaid`；
`"0.0000"` 代表沒有條件）。`Files.Usage` 會告訴你帳戶目前的狀態：`Enabled`，以及尚未開通時的 `MinPaid`、`Paid`
與 `Eligible`（現在開通是否會成功）。門檻未達到時，開通會以 `vber.ErrBadRequest` 類的錯誤（`invalid_parameter`）失敗，訊息中會寫明這兩個金額；
上傳到尚未開通的資源庫則會收到 `purpose` 上的 `invalid_parameter`。`Files.Upload` 與 `Files.UploadWith` 不會替你開通資源庫。

```go
library, err := client.Files.Usage(ctx)
if err != nil {
	return err
}
if !library.Enabled {
	if !library.Eligible {
		return fmt.Errorf("the library opens at %s paid in total; %s so far", library.MinPaid, library.Paid)
	}
	if _, err := client.Files.Enable(ctx); err != nil { // once per account, free
		return err
	}
}
```

```go
data, _ := os.ReadFile("fox.png")
file, err := client.Files.UploadWith(ctx, vber.FileUploadParams{
	Filename: "fox.png", ContentType: "image/png", Data: data,
	Purpose: vber.FilePurposeLibrary, Folder: "characters/fox", Tags: []string{"reference"},
})
task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{Model: "seedance-2-5", Input: map[string]any{"prompt": prompt, "image_url": file.ID}}, vber.WaitOptions{})

for f, err := range client.Files.ListAll(ctx, vber.FileListParams{Folder: vber.Ptr("characters/fox")}) {
	if err != nil {
		return err
	}
	fmt.Println(f.ID, f.Filename, f.Tags)
}

usage, err := client.Files.Usage(ctx)
fmt.Println(usage.BytesUsed, "of", usage.BytesLimit)
```

## 帳戶與模型

```go
acct, err := client.Account.Get(ctx)
fmt.Println(acct.Available)              // what can be authorized right now
fmt.Println(acct.Concurrency.Categories) // per category: Limit (nil: unlimited), InUse, Queued, NextTier
fmt.Println(acct.Concurrency.Models)     // models with a pool of their own

models, err := client.Models.List(ctx, vber.ModelListParams{Modality: "video"})
detail, err := client.Models.Get(ctx, "seedance-2-5", "") // InputSchema, OutputSchema, Pricing
```

即將下架的模型，`Status` 為 `"deprecated"`，仍可正常呼叫。`RetiresAt`（Unix 秒；未設定結束時間時為 `0`）
是它停止服務的時間：屆時模型會從清單移除，呼叫它在 90 天內會得到 `model_retired`，之後則是 `model_not_found`。`Replacement` 是建議改用的模型 ID，
有指定時才會出現。

`Status` 為 `"preview"` 的模型是你的帳戶可在上架前呼叫的模型：它不會出現在列表中，只有詳情會是這個狀態，
參數與價格仍可能調整。對不能呼叫它的帳戶而言，這個名稱不存在（`model_not_found`）。

## 相容介面

也提供 OpenAI Videos、Anthropic Messages 與 OpenAI Responses，方便沿用既有的程式碼：

```go
video, err := client.Videos.New(ctx, vber.VideoCreateParams{Model: "seedance-2-5", Prompt: prompt, Seconds: "5", Size: "1280x720"}, vber.WithWait(30*time.Second))
mp4, err := client.Videos.DownloadContent(ctx, video.ID, "") // or "thumbnail"

msg, err := client.Messages.New(ctx, vber.MessageParams{Model: model, MaxTokens: 1024, Messages: messages})
events, err := client.Messages.NewStreaming(ctx, params) // Stream[StreamEvent]: Type + Raw JSON

resp, err := client.Responses.New(ctx, vber.ResponseParams{Model: model, Input: "Write a tagline."})
fmt.Println(resp.OutputText())
```

## 錯誤

API 錯誤是 `*vber.APIError`（`Status`、`Type`、`Code`、`Message`、`Param`、`RequestID`、
`RetryAfter`、`Details`）。以 `errors.Is` 比對錯誤類別：

| Sentinel | HTTP | 錯誤碼 |
|---|---|---|
| `ErrBadRequest` | 400 | `invalid_parameter`、`missing_parameter`、`unsupported_parameter`、`invalid_json` |
| `ErrAuthentication` | 401 | `invalid_api_key`、`revoked_api_key` |
| `ErrBilling` | 402 | `insufficient_balance`、`spend_limit_exceeded`、`account_restricted` |
| `ErrMaxCostEstimateExceeded` | 402 | `max_cost_estimate_exceeded` |
| `ErrPermissionDenied` | 403 | `account_suspended`、`ip_not_allowed`、`scope_not_allowed` |
| `ErrNotFound` | 404 | `model_not_found`、`resource_not_found` |
| `ErrModelRetired` | 404 | `model_retired` |
| `ErrConflict` | 409 | `request_in_progress` |
| `ErrTaskNotCancellable` | 409 | `task_not_cancellable` |
| `ErrIdempotencyKeyReused` | 422 | `idempotency_key_reused` |
| `ErrContentRejected` | 422 | `content_rejected` |
| `ErrInputUnprocessable` | 422 | `input_unprocessable` |
| `ErrRateLimit` | 429 | `concurrency_limit_exceeded`、`rate_limit_exceeded`、`rejection_rate_exceeded` |
| `ErrQueueFull` | 429 | `queue_full` |
| `ErrInternal` | 500 | `internal_error` |
| `ErrGenerationFailed` | 502 | `generation_failed` |
| `ErrServiceUnavailable` | 503 | `service_unavailable` |
| `ErrGatewayTimeout` | 504 | `timeout` |

部分類別同時符合較廣的類別：

- `ErrMaxCostEstimateExceeded` 符合 `ErrBilling`。
- `ErrTaskNotCancellable` 符合 `ErrConflict`，`ErrQueueFull` 符合 `ErrRateLimit`。
- 三個 422 類別（`ErrIdempotencyKeyReused`、`ErrContentRejected`、`ErrInputUnprocessable`）
  符合 `ErrUnprocessable`。
- 四個 5xx 類別符合 `ErrServer`。

傳輸層的失敗是 `*ConnectionError`，符合 `ErrConnection`（逾時則另外符合 `ErrTimeout`）。
呼叫本身從不回傳 `queue_timeout`：它是排隊超過最長排隊時間的任務（不收費）其 `*TaskFailedError` 的 `Code()`。

```go
var apiErr *vber.APIError
switch {
case errors.Is(err, vber.ErrQueueFull) && errors.As(err, &apiErr):
	log.Printf("%d tasks already queued; retry in %s or cancel some", apiErr.Details.Queued, apiErr.RetryAfter)
case errors.Is(err, vber.ErrBilling):
	// top up
case errors.As(err, &apiErr):
	log.Printf("%s: %s (request %s)", apiErr.Code, apiErr.Message, apiErr.RequestID) // quote the request id to support
}
```

曾經上架、在最近 90 天內下架的模型，會回 `model_retired` 而不是 `model_not_found`。`ErrModelRetired` 同時符合 `ErrNotFound`，
原本處理模型不存在的程式碼仍會接到它；它不會重試，也不收費。`Details.RetiredAt` 是模型下架的時間（Unix 秒），`Details.Replacement`
是替代模型的 ID；沒有指定替代模型或替代模型已不再販售時為 `""`。超過 90 天後，這個 ID 會和任何不存在的名稱一樣回
`model_not_found`。替代模型接受的輸入與價格可能不同：改用之前先讀取它的模型詳情。

```go
var apiErr *vber.APIError
if errors.Is(err, vber.ErrModelRetired) && errors.As(err, &apiErr) && apiErr.Details != nil {
	// RetiredAt is Unix seconds; Replacement is "" when no model is named
	retired := time.Unix(apiErr.Details.RetiredAt, 0).UTC().Format(time.DateOnly)
	log.Printf("retired on %s; switch to %q", retired, apiErr.Details.Replacement)
}
```

`Message` 可能是來自模型後端、經過清理的說明文字：請視為不可信任的文字。

## 重試、逾時與冪等

- 連線錯誤與逾時（包含讀取回應主體期間）、`429` 與 `503` 會以指數退避
  重試（0.5 秒、1 秒、2 秒…… 並加上隨機抖動）；API 送出 `Retry-After` 時則恰好等待該時間。長於 `WithMaxRetryDelay` 的 `Retry-After`
  會立即回傳錯誤。不會重試的有：`409 task_not_cancellable`，以及 `Details.Limit` 為 `0` 的
  `429 concurrency_limit_exceeded`（該模型不對你的帳戶開放，或你的 API 金鑰自身的並行上限為 0）。
- 每個 POST 都帶有 `Idempotency-Key`（`sdk-<uuid>`），每次重試都相同：API 會重送第一次的結果，而不會
  執行並扣費兩次。`WithIdempotencyKey` 能讓請求跨行程安全地重複送出（鍵保留 24 小時）。
- `409 request_in_progress` 表示同一次呼叫先前的嘗試仍在執行。它不計入重試次數：呼叫會以相同的鍵重複
  送出，最長 10 分鐘（`WithMaxRetries` 設為 0 時關閉），讓你取得第一次的結果而不是錯誤。每個 POST 的
  錯誤都會在 `IdempotencyKey` 中帶有送出時使用的鍵：要再試一次，請以該鍵重複相同的呼叫，換用新的鍵可
  能會執行並扣費兩次。
  收到 `200` 之後的錯誤也一樣：失敗或中斷的串流，以及無法讀取的回應，都會帶有這個鍵。
  context 本身的錯誤不帶鍵：若可能重複已取消的呼叫，請自行設定
  `WithIdempotencyKey`。
- `WithWait` 與 `Tasks.Run` 會在逾時較短時，把該次嘗試的逾時提高到等待時間加 15 秒，你自己的
  `http.Client` 所設的逾時也一樣。你的 transport 所設的 `ResponseHeaderTimeout` 無法提高：等待時間會改為比它
  短 15 秒，因此要等滿 60 秒，請設為 75 秒以上。若你自己的 `RoundTripper` 不是 `*http.Transport`（包裝器、
  監測工具），它可能有 SDK 看不到的逾時：透過它送出的等待最多 20 秒。
- context 限制一切；取消它會立即停止重試、等待與輪詢。
- context 被取消或逾期時，回傳 context 本身的錯誤（`context.Canceled` 或 `context.DeadlineExceeded`，
  即 `ctx.Err()` 的值），它既不符合 `ErrConnection` 也不符合 `ErrTimeout`。SDK 自身的逾時符合
  `ErrTimeout` 與 `context.DeadlineExceeded`，絕不符合 `context.Canceled`。等待任務期間，context 的錯誤會
  包裝在帶有 `TaskID` 的 `*WaitCanceledError` 中。若正在讀取串流，串流會以
  包裝該錯誤的 `*ConnectionError` 結束：`errors.Is(stream.Err(), context.Canceled)` 成立。

## Webhook

信任每次投遞之前，先以**原始**請求主體驗證它：

```go
http.HandleFunc("/hooks/vber", func(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	event, err := client.Webhooks.VerifyRequest(body, r.Header, vber.VerifyOptions{})
	if err != nil { // errors.Is(err, vber.ErrWebhookVerification)
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}
	if event.Type == "task.succeeded" {
		task, _ := event.Task() // the full task snapshot
		deliver(task)
	}
	w.WriteHeader(http.StatusNoContent)
})
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`；輪替密鑰期間，標頭會為
  每一組有效的密鑰各帶一個 `v1`，也可以設定多組密鑰。
- 超過 `Tolerance`（預設 5 分鐘）的舊簽章一律拒絕，以防重送攻擊。
- 投遞至少一次且不保證順序：請以 `event.ID`（`X-Event-Id` 標頭）去除重複。
- `vber.SignWebhook(body, secret, time.Now())` 會產生一個標頭，方便測試你自己的處理程式。

## 金額

金額是美元十進位字串，絕不使用浮點數。金額欄位（`cost`、`cost_estimate`、`balance`、`available`、
`min_charge`、各項限額）恰有四位小數（`"1.3955"`）；目錄的單位價格（`PriceItem.Price`）有 4 到 9 位
小數（`"0.2790924"`），且從不逐項取整：一次扣費是各項「數量 × 單位價格」的總和，最後只無條件進位一次
到 $0.0001。以下輔助函式可精確解析這兩種格式：

```go
var total int64
for _, t := range page.Data {
	if t.Cost != nil {
		n, _ := vber.ToNanoUSD(*t.Cost)
		total += n
	}
}
fmt.Println(vber.FormatUSD(total)) // "12.4310"

perSecond, _ := vber.ToNanoUSD("0.2790924")
fmt.Println(vber.FormatUSD(30 * perSecond)) // "8.3728": 30 s, rounded up once
```

帶有 `Increment` 的價格項目依「已開始的單位」計費：數量先向上取整至它的倍數，再套用單價（`output_second` 上的 `"1"`：
每個已開始的秒）。帶有 `output.` 條件的項目按回傳的檔案逐一計費，每個檔案各自取整。這些計算交給 `Quote` 即可。

## 回應中繼資料與原始 JSON

每個回應都有 `Meta()`（`RequestID`、來自 `X-Cost` 的 `Cost`、`RateLimit`、`Concurrency`——來自同步生成
回應的 `X-Concurrency-*`：`Limit` 為該請求所屬名額池的上限，`Remaining` 為此刻還能再發起的請求數（名額
池的剩餘名額；若 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額）；名額池不設上限時為 nil——
`IdempotencyKey`、`Header`）與 `RawJSON()`，也就是與收到時完全相同的回應主體——包括在這個 SDK 版本之後
才加入 API 的欄位。
