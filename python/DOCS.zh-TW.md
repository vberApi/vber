---
title: Python SDK
description: 官方 Python 用戶端：同步與 asyncio 兩種介面、完整型別標註，以 httpx 為基礎。
sdk: python
package: vber
version: 0.2.4
install: pip install vber
order: 2
---

# Python SDK

`vber` 以一個有型別的用戶端包裝整個公開 API，支援 Python 3.10+。`Vber` 是同步版本，
`AsyncVber` 是方法完全相同的 asyncio 版本；兩者都以 `httpx` 為基礎，並附帶 `py.typed`。
English: [`DOCS.md`](DOCS.md)。

## 安裝

```sh
pip install vber        # or: uv add vber / poetry add vber
```

範例中的模型 ID 僅供參考，目前上架的模型請見[模型頁面](https://www.vber.ai/zh-TW/models)。

## 設定

```python
from vber import Vber, AsyncVber

client = Vber(timeout=120, max_retries=3)   # api_key defaults to VBER_API_KEY
async_client = AsyncVber()
```

| 參數 | 預設值 | 說明 |
|---|---|---|
| `api_key` | `VBER_API_KEY` | 你的金鑰（`sk-vb-…`）。傳入 `None` 可匿名讀取公開的模型目錄。 |
| `base_url` | `VBER_BASE_URL`，其次為 `https://api.vber.ai` | API 來源；結尾帶 `/v1` 亦可。 |
| `timeout` | `600` | 單次嘗試中，建立連線或等待下一段回應資料的秒數上限。 |
| `max_retries` | `2` | 連線錯誤、逾時、`429` 與 `503` 之後的重試次數；設為 `0` 時，也不會等待仍在執行的請求。 |
| `max_retry_delay` | `60` | 自動等待的 `Retry-After` 上限；更長的會立即引發例外。 |
| `default_headers` | — | 附加在每個 API 請求上的標頭（下載結果時絕不送出）。 |
| `webhook_secret` | `VBER_WEBHOOK_SECRET` | `client.webhooks.verify()` 使用的密鑰（可多組）。 |
| `http_client` | — | 你自己的 `httpx.Client` / `httpx.AsyncClient`（代理伺服器、transport、測試）。 |

每個方法也接受單次呼叫的選項作為關鍵字引數：`idempotency_key`、`timeout`、`max_retries`、
`extra_headers` 與 `extra_body`（額外的頂層欄位，例如模型 `input_schema` 中的模型參數）。以 context
manager（`with`）使用用戶端，結束時便會關閉連線。

## 對話

```python
completion = client.chat.completions.create(
    model="seed-2-1-turbo",
    messages=[
        {"role": "system", "content": "You are a concise copywriter."},
        {"role": "user", "content": "Write a one-line tagline for a documentary about red foxes."},
    ],
)
completion.choices[0].message.content
completion.usage.cost  # "0.0001" — the final charge, 4 decimals
```

以 `stream()` 取得串流。最後一個 chunk 帶有用量與扣費金額；`final_completion()` 會把所有內容合併成
一個完整的 completion，`text()` 則只產出文字。

```python
stream = client.chat.completions.stream(model="seed-2-1-turbo", messages=messages)
for chunk in stream:
    if chunk.choices:
        print(chunk.choices[0].delta.content or "", end="", flush=True)
if stream.usage:
    print(stream.usage.cost)

completion = client.chat.completions.stream(model=model, messages=messages).final_completion()
```

`stream.close()`（或 `with` 區塊結束）會取消請求，已產生的 token 照常扣費。輸出開始之後才發生的錯誤，
會以有型別的例外從迴圈中引發；中途斷線則是 `APIConnectionError`，且串流不會重試。

asyncio 的用法相同，改用 `await` 與 `async for`，`text()`、`final_completion()` 與 `async with` 也一樣：

```python
async with AsyncVber() as client:
    stream = await client.chat.completions.stream(model=model, messages=messages)
    async for chunk in stream:
        ...

    async with await client.chat.completions.stream(model=model, messages=messages) as stream:
        async for text in stream.text():
            print(text, end="", flush=True)
    if stream.usage:
        print(stream.usage.cost)
```

## 報價

每個生成類資源都有 `quote()`：請求會經過驗證並計價（`dry_run`），但不會執行，也不會扣費。

```python
quote = client.tasks.quote(model="seedance-2-5", input={"prompt": prompt, "duration": 5})
quote.cost_estimate  # "1.4071": a conservative estimate, not a cap
quote.charge_basis   # "actual_usage": the charge is the price of what the model actually used
```

`chat.completions`、`embeddings`、`images`、`audio.speech`、`tasks`、`videos`、`messages` 與
`responses` 都提供這個方法。報價並非上限：最終扣費依實際用量（token、圖片、輸出秒數……）計算，
通常低於報價，只有在模型用量超過預估時才會高於報價——除非這次呼叫帶有 `max_cost`，扣費絕不超過它。

## 費用上限

每個計費呼叫都接受 `max_cost`，也就是這次呼叫最多可以扣多少美元（字串，最多四位小數）。預估高於它的
請求會在任何工作開始之前引發 `MaxCostExceededError`（402）；串流會在下一段輸出將超過它時停止
（finish reason 為 `length`）；扣費絕不超過它。由 Agent 或批次作業發出的每個呼叫都應設定它。

```python
try:
    task = client.tasks.run(model="seedance-2-5", input={"prompt": prompt, "duration": 10}, max_cost="3.0000")
except vber.MaxCostExceededError as e:
    print(e.message)  # nothing ran, nothing was charged
```

帶有 `max_cost` 的 `quote()` 會回傳設了上限之請求的報價（`quote.max_cost`）；預估高於上限時則引發同一個例外。

## 影片與其他長時間任務

`tasks.run()` 以 `Prefer: wait` 建立任務（一分鐘內完成的任務會在同一個呼叫中回傳），否則以逐漸拉長的
間隔輪詢，最後回傳成功的任務：

```python
task = client.tasks.run(
    model="seedance-2-5",
    input={"prompt": "A red fox running through snow", "duration": 5, "resolution": "720p"},
    max_wait=600,
)
task.output       # {"video_url": "https://cdn…/out.mp4", …}
task.cost         # "1.4071"
task.output_urls()  # every result URL, main artefact first
```

任務失敗或被取消時，它會引發 `TaskFailedError`（帶有 `code` 與該任務；已退款時任務的 `cost` 為
`"0.0000"`）；超過 `max_wait` 秒時則引發 `WaitTimeoutError`（帶有最後一次取得的狀態）。

各個步驟也可以單獨使用：

```python
created = client.tasks.create(model=model, input=inputs, webhook_url=url, metadata={"order_id": "42"}, wait=30)
done = client.tasks.wait(created.id, max_wait=300, poll_interval=2)
client.tasks.cancel(created.id)
client.tasks.retrieve(created.id)
```

`wait()` 會回傳任何終止狀態的任務（`succeeded`、`failed` 或 `canceled`），只會引發
`WaitTimeoutError` 或輪詢本身的錯誤：請自行檢查 `status`。只有 `run()` 會引發 `TaskFailedError`。

輪詢若因暫時性原因失敗（連線中斷、逾時、`408`、`429` 或 5xx），等待不會因此結束：SDK 會繼續輪詢，
直到超過 `max_wait`（引發 `WaitTimeoutError`）；只有連續 5 分鐘沒有任何一次輪詢得到回應時，才會引發最後一次的
錯誤。停滯的輪詢同樣會在這個時間點中斷，但至少會等 10 秒。任務一旦建立，`run()`
與 `wait()` 引發的每個錯誤都會在 `task_id` 與訊息中帶有任務的 ID。任務可能仍在執行：請用這個 ID
再次等待，因為再呼叫一次 `run()` 會建立第二個任務並另外收費。

下載結果時不必把金鑰交給 CDN：

```python
client.tasks.download_to(task, "fox.mp4")      # streams to disk, returns the bytes written
data = client.tasks.download(task).content     # or in memory; index= picks another result
```

下載失敗時，會引發該 HTTP 狀態碼對應的錯誤類別（例如 403 為 `PermissionDeniedError`）。錯誤訊息只列出
狀態碼與主機，例如 `could not download the file: HTTP 403 from cdn.vber.ai`；儲存服務自身的回應內容不
會保留。下載途中斷線會引發 `APIConnectionError`，且不會重試。`download_to`（以及 `write_to`）會先寫入
目標旁的暫存檔，完成後再改名，因此中斷的下載不會留下不完整的檔案，也不會損壞既有的檔案。若目標所在的目錄不允許建立檔案，但目標本身可以寫入，則直接寫入目標，此時中斷的下載會留下不完整的內容。

結果檔案在 `task.expires_at` 到期（預設為 7 天）。

## 排隊與取消

你的帳戶在每個模型類別（`text`、`image`、`video`、`audio`、`embedding`）各有一個並行上限，部分模型另
有自己的上限；每個對模型的請求都只計入一個名額池。超過名額池上限的任務不會被拒絕：它會以 `queued` 狀
態被接受並帶有排隊位置 `queue_position`（1 表示下一個開始），名額空出時依建立順序開始。任務的價格在
建立時即已固定、金額即已預授權；排隊期間不佔用名額。`on_update` 會收到 SDK 輪詢到的每個狀態：

```python
def show(t: vber.Task) -> None:
    print(f"queued, position {t.queue_position}" if t.status == "queued" else t.status)

task = client.tasks.run(
    model="seedance-2-5",
    input={"prompt": "A red fox running through snow"},
    max_wait=1800,
    on_update=show,
)
```

只有仍在 `queued` 的任務可以取消：取消免費，預授權的金額全額釋放。任務一旦開始（`processing`），
取消會引發 `TaskNotCancellableError`（409 `task_not_cancellable`），
任務不受影響，只依實際產出收費。執行中的任務可能退回 `queued`（保留原本的位置），
此時可再免費取消。已取消的任務帶有其 `cost`：排隊中取消的不收費；開始後由客服停止的可能有費用：

```python
if created.is_cancellable:
    try:
        client.tasks.cancel(created.id)  # status "canceled", cost "0.0000"
    except vber.TaskNotCancellableError:
        pass  # it started in the meantime
```

- `queue_position` 是你自己佇列中的位置，不是預估時間；`queued_at` 與 `started_at` 分別說明任務何時
  開始排隊、何時開始執行。
- 佇列已滿時，建立任務會以 `QueueFullError`（429 `queue_full`）拒絕：不會建立任務、不會扣費，
  `details`（`category`、`model`、`queued`、`queue_limit`）會指出是哪個名額池。排隊超過最長排隊時間
  的任務會以 `queue_timeout` 失敗，且不收費。
- `max_wait` 只限制你等待的時間：超過後 `WaitTimeoutError` 會帶著最後一次取得的狀態，而任務仍會繼續
  排隊或執行。
- 同步請求從不排隊：超過上限時會以 `RateLimitError`（`concurrency_limit_exceeded`）拒絕。其回應會在
  `.meta.concurrency` 中回報名額池：`limit` 為名額池的上限，`remaining` 為此刻還能再發起的請求數——即名
  額池的剩餘名額；若你的 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額。因金鑰自身的上限而被拒
  時不指明名額池（`details` 只有金鑰的 `limit` 與 `in_use`，沒有 `category`），也不帶
  `X-Concurrency-*` 標頭。同步請求與你的任務共用名額池，因此大量的同步請求會延後同一名額池中排隊任務的
  開始時間。
- `account.retrieve()` 會列出每個名額池的上限，以及使用中與排隊中的數量。列在 `concurrency.models`
  中的模型有自己的名額池；其他模型都計入其類別的名額池。

## 列表與分頁

```python
page = client.tasks.list(status="succeeded", limit=50)
page.data              # this page
page.has_next_page()   # and page.get_next_page()
for task in page:      # every task, fetching the next pages lazily
    ...
```

使用 `AsyncVber` 時寫成 `async for task in await client.tasks.list()`。

## 圖片、向量與音訊

```python
images = client.images.generate(model="seedream-5-5", prompt="A red fox in fresh snow", size="1024x1024")
images.data[0].url

edited = client.images.edit(model=model, prompt="Snowy pine forest background", image=Path("fox.png"))
# image / mask: URL strings go as JSON; bytes, paths, (name, bytes[, type]) or files as multipart

vectors = client.embeddings.create(model=model, input=["red fox", "arctic fox"])

speech = client.audio.speech.create(model=model, input="Red foxes hunt by sound.", voice=voice)
speech.meta.cost               # charge from X-Cost
speech.write_to("fox.mp3")

text = client.audio.transcriptions.create(model=model, file=Path("clip.mp3"))
```

回傳不只一個結果的模型會說明每個檔案的身分：分層圖片的底圖與圖層，每張圖都帶有 `role`（`base`、`layer`）、`index`（圖層在堆疊中的層次，`0` 為最底層）、`name`、`description` 與 `box`（在底圖上的位置，像素，`[left, top, right, bottom]`）；任務則在 `output.outputs` 以同樣的欄位列出它產生的每個檔案。請依 `role` 挑選檔案，不要依位置；這些欄位都是選填。[文件](https://www.vber.ai/zh-TW/docs)的「圖片」一章有範例。

## 檔案

參考圖片、音訊或影片只需上傳一次，再把回傳的網址傳給任何網址參數即可。SDK 會以檔案的 SHA-256
登記它、把位元組上傳到預先簽署的網址（不附帶你的金鑰），並等到檔案狀態為 `ready`：

```python
file = client.files.upload(Path("first-frame.png"))
client.tasks.run(model="seedance-2-5", input={"prompt": prompt, "image_url": file.url})
```

檔案未通過驗證時（例如不是可讀取的圖片、音訊或影片檔），會引發 `FileRejectedError`。它繼承 `VberError`
而不是 `APIError`，因此需要另外處理。

## 資源庫

以 `purpose="library"` 上傳的檔案會保留在帳戶的資源庫中，直到你刪除為止（一次性的輸入檔會在一天後過期）。
資源庫以 SHA-256 去除重複：上傳資源庫已有的內容時，會直接回傳既有的檔案，不會再次傳送。凡是接受 URL
的輸入參數，都可以直接填入資源庫檔案的 id（`file_…`）。`files.list` 可依資料夾、類型、標籤與檔名篩選；
`files.update` 可重新命名、搬移與更換標籤；`files.delete` 會釋出空間；`files.download_content`
會下載內容；`files.usage` 會回報配額（`bytes_used` 與 `bytes_limit`）以及各資料夾的用量。

**資源庫需要先開通一次。** 帳戶開通資源庫之前，無法加入任何檔案：到主控台的「資源庫」頁面開通，或呼叫
`client.files.enable()`。開通免費，每個帳戶只需一次；平台可能要求帳戶的累計儲值金額先達到門檻（`min_paid`；
`"0.0000"` 代表沒有條件）。`files.usage` 會告訴你帳戶目前的狀態：`enabled`，以及尚未開通時的 `min_paid`、`paid`
與 `eligible`（現在開通是否會成功）。門檻未達到時，開通會以 `BadRequestError`（`invalid_parameter`）失敗，訊息中會寫明這兩個金額；
上傳到尚未開通的資源庫則會收到 `purpose` 上的 `invalid_parameter`。`files.upload` 不會替你開通資源庫。

```python
library = client.files.usage()
if not library.enabled:
    if library.eligible:
        client.files.enable()  # once per account, free
    else:
        print(f"opens at {library.min_paid} paid in total; {library.paid} so far")
```

```python
file = client.files.upload(Path("fox.png"), purpose="library", folder="characters/fox", tags=["reference"])
client.tasks.run(model="seedance-2-5", input={"prompt": prompt, "image_url": file.id})

for f in client.files.list(folder="characters/fox"):   # every file, fetching the next pages lazily
    print(f.filename, f.size, f.tags)

usage = client.files.usage()
print(f"{usage.bytes_used} of {usage.bytes_limit} bytes in {usage.files} files")
```

## 帳戶與模型

```python
account = client.account.retrieve()
account.available             # what can be authorized right now
account.concurrency.categories  # per category: limit, in_use, queued, next_tier
account.concurrency.models      # models with a pool of their own

models = client.models.list(modality="video")
detail = client.models.retrieve("seedance-2-5")   # input_schema, output_schema, pricing
```

帶金鑰呼叫時顯示的是你帳戶的價格；`api_key=None` 時則是公開價格。

即將下架的模型，`status` 為 `"deprecated"`，仍可正常呼叫。`retires_at`（Unix 秒；未設定結束時間時為 `None`）
是它停止服務的時間：屆時模型會從清單移除，呼叫它在 90 天內會得到 `model_retired`，之後則是 `model_not_found`。`replacement` 是建議改用的模型 ID，
有指定時才會出現。

## 相容介面

也提供 OpenAI Videos、Anthropic Messages 與 OpenAI Responses，方便沿用既有的程式碼：

```python
video = client.videos.create(model="seedance-2-5", prompt=prompt, seconds="5", size="1280x720", wait=30)
mp4 = client.videos.download_content(video.id)          # or variant="thumbnail"

message = client.messages.create(model=model, max_tokens=1024, messages=messages)
message.text
for event in client.messages.stream(model=model, max_tokens=1024, messages=messages):
    ...

response = client.responses.create(model=model, input="Write a tagline.")
response.output_text
```

## 錯誤

每個 API 錯誤都是 `APIError`，帶有 `status`、`type`、`code`、`message`、`param`、`request_id`、
`retry_after` 與 `details`。例外類別依錯誤 `code` 而定：

| 類別 | HTTP | 錯誤碼 |
|---|---|---|
| `BadRequestError` | 400 | `invalid_parameter`、`missing_parameter`、`unsupported_parameter`、`invalid_json` |
| `AuthenticationError` | 401 | `invalid_api_key`、`revoked_api_key` |
| `BillingError` | 402 | `insufficient_balance`、`spend_limit_exceeded`、`account_restricted` |
| `MaxCostExceededError` | 402 | `max_cost_exceeded` |
| `PermissionDeniedError` | 403 | `account_suspended`、`ip_not_allowed`、`scope_not_allowed` |
| `NotFoundError` | 404 | `model_not_found`、`resource_not_found` |
| `ModelRetiredError` | 404 | `model_retired` |
| `ConflictError` | 409 | `request_in_progress` |
| `TaskNotCancellableError` | 409 | `task_not_cancellable` |
| `IdempotencyKeyReusedError` | 422 | `idempotency_key_reused` |
| `ContentRejectedError` | 422 | `content_rejected` |
| `InputUnprocessableError` | 422 | `input_unprocessable` |
| `RateLimitError` | 429 | `concurrency_limit_exceeded`、`rate_limit_exceeded`、`rejection_rate_exceeded` |
| `QueueFullError` | 429 | `queue_full` |
| `InternalServerError` | 500 | `internal_error` |
| `GenerationFailedError` | 502 | `generation_failed` |
| `ServiceUnavailableError` | 503 | `service_unavailable` |
| `GatewayTimeoutError` | 504 | `timeout` |

`MaxCostExceededError` 繼承 `BillingError`，422 類別繼承 `UnprocessableEntityError`，5xx 類別繼承
`ServerError`。用戶端這一側的失敗是 `APIConnectionError` 及其子類別 `APITimeoutError`、
`WaitTimeoutError`、`TaskFailedError` 與 `FileRejectedError`（上傳的檔案未通過驗證）；以上全部都繼承
`VberError`。

`TaskNotCancellableError` 繼承 `ConflictError`，`QueueFullError` 繼承 `RateLimitError`。呼叫本身從不
引發 `queue_timeout`：它是排隊超過最長排隊時間的任務（不收費）其 `TaskFailedError` 的 `code`。

```python
import vber

try:
    client.tasks.create(model=model, input=inputs)
except vber.QueueFullError as e:
    print(f"{e.details['queued']} tasks already queued; retry in {e.retry_after}s or cancel some")
except vber.BillingError:
    ...  # top up
except vber.APIError as e:
    print(e.code, e.message, e.request_id)  # quote the request id to support
```

曾經上架、在最近 90 天內下架的模型，會回 `model_retired` 而不是 `model_not_found`。`ModelRetiredError` 繼承 `NotFoundError`，
原本處理模型不存在的程式碼仍會接到它；它不會重試，也不收費。`retired_at` 是模型下架的時間（Unix 秒），`replacement`
是替代模型的 ID；沒有指定替代模型或替代模型已不再販售時為 `None`。超過 90 天後，這個 ID 會和任何不存在的名稱一樣回
`model_not_found`。替代模型接受的輸入與價格可能不同：改用之前先讀取它的模型詳情。

```python
try:
    client.tasks.create(model=model, input=inputs)
except vber.ModelRetiredError as e:
    # retired_at is Unix seconds; replacement is None when no model is named
    print(f"{model} was retired; switch to {e.replacement or 'another model'}")
```

`message` 可能是來自模型後端、經過清理的說明文字：請視為不可信任的文字。

## 重試、逾時與冪等

- 連線錯誤、逾時、`429` 與 `503` 會以指數退避重試 `max_retries` 次（0.5
  秒、1 秒、2 秒……並加上隨機抖動）；API 送出 `Retry-After` 時則恰好等待該時間。長於 `max_retry_delay`
  的 `Retry-After` 會立即引發例外。不會重試的有：`409 task_not_cancellable`，以及 `details["limit"]`
  為 `0` 的 `429 concurrency_limit_exceeded`（該模型不對你的帳戶開放，或你的 API 金鑰自身的並行上限為
  0）。
- 每個 POST 都帶有 `Idempotency-Key`（`sdk-<uuid>`），每次重試都相同：API 會重送第一次的結果，而不會
  執行並扣費兩次。傳入你自己的 `idempotency_key=`，就能讓請求跨行程安全地重複送出（鍵保留 24 小時）。
- `409 request_in_progress` 表示同一次呼叫先前的嘗試仍在執行。它不計入重試次數：呼叫會以相同的鍵重複
  送出，最長 10 分鐘（`max_retries` 設為 0 時關閉），讓你取得第一次的結果而不是錯誤。每個 POST 的錯
  誤都會在 `e.idempotency_key` 中帶有送出時使用的鍵：要再試一次，請以該鍵重複相同的呼叫，換用新的鍵
  可能會執行並扣費兩次。
  收到 `200` 之後的錯誤也一樣：失敗或中斷的串流，以及無法讀取的回應，都會帶有這個鍵。
- `timeout` 也涵蓋讀取回應主體：回應途中斷線或停滯時，會與完全沒有回應時一樣重試。串流與結果下載一旦
  開始就不會重試。
- 建立時的 `wait` 若比逾時時間更長，SDK 會自動延長該次呼叫的逾時時間，也會蓋過你自己的 `http_client` 所設的
  逾時（每次呼叫都會設定自己的逾時）。

## Webhook

信任每次投遞之前，先以**原始**請求主體驗證它：

```python
from vber import webhooks, WebhookVerificationError

@app.post("/hooks/vber")
async def hook(request: Request):
    body = await request.body()
    try:
        event = webhooks.verify(body, request.headers)  # secret from VBER_WEBHOOK_SECRET
    except WebhookVerificationError:
        return Response(status_code=400)
    if event.type == "task.succeeded":
        deliver(event.data)  # the full Task snapshot
    return Response(status_code=204)
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`；輪替密鑰期間，標頭會為
  每一組有效的密鑰各帶一個 `v1`，`secret` 也可以是 list。
- 超過 `tolerance` 秒（預設 300）的舊簽章一律拒絕，以防重送攻擊。
- 投遞至少一次且不保證順序：請以 `event.id`（`X-Event-Id` 標頭）去除重複。
- `webhooks.sign(body, secret, timestamp)` 會產生一個標頭，方便測試你自己的處理程式。

## 金額

金額是美元十進位字串，絕不使用浮點數。金額欄位（`cost`、`cost_estimate`、`balance`、`available`、
`min_charge`、各項限額）恰有四位小數（`"1.3955"`）；目錄的單位價格（`PriceItem.price`）有 4 到 9 位
小數（`"0.2790924"`），且從不逐項取整：一次扣費是各項「數量 × 單位價格」的總和，最後只無條件進位一次
到 $0.0001。以下輔助函式可精確解析這兩種格式：

```python
from vber import to_nano_usd, format_usd

total = sum(to_nano_usd(t.cost or "0") for t in client.tasks.list(limit=100))
format_usd(total)  # "12.4310"
format_usd(30 * to_nano_usd("0.2790924"))  # "8.3728": 30 s, rounded up once
```

## 回應中繼資料與未知欄位

每個回應模型都有 `.meta`（`request_id`、來自 `X-Cost` 的 `cost`、`rate_limit`、`concurrency`——來自同步
生成回應的 `X-Concurrency-*`：`limit` 為該請求所屬名額池的上限，`remaining` 為此刻還能再發起的請求數
（名額池的剩餘名額；若 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額）；名額池不設上限時為
`None`——`idempotency_key`、`headers`），以及 `.to_dict()`，內容與收到的 JSON 完全一致。在這個 SDK 版本
之後才加入 API 的欄位，仍可作為屬性讀取。
