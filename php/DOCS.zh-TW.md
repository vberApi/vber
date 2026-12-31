---
title: PHP SDK
description: 官方 PHP 用戶端：相容 PSR-18、支援 PHP 8.1+，以 Composer 安裝。
sdk: php
package: vber/sdk
version: 0.4.0
install: composer require vber/sdk
order: 4
---

# PHP SDK

`vber/sdk` 為 PHP 8.1+ 包裝整個公開 API，可搭配任何 PSR-18 HTTP 用戶端與 PSR-17 factory。
回應是唯讀物件：欄位可以用屬性（`$task->status`）或陣列鍵（`$task['status']`）讀取。
English: [`DOCS.md`](DOCS.md)。

## 安裝

```sh
composer require vber/sdk symfony/http-client nyholm/psr7
```

已安裝 Symfony HttpClient（或 Guzzle）時，用戶端會自行完成設定：啟用逾時、關閉自動重新導向。其他
PSR-18 用戶端會透過 `php-http/discovery` 找到，或由你明確傳入。既未安裝也未傳入任何用戶端時，
`new Vber\Client()` 會拋出 `VberException`，訊息中列出上面的安裝指令。

範例中的模型 ID 僅供參考，目前上架的模型請見[模型頁面](https://www.vber.ai/zh-TW/models)。

## 設定

```php
$client = new Vber\Client([
    'timeout' => 120,     // seconds, for the client the SDK builds
    'max_retries' => 3,
]);
```

| 選項 | 預設值 | 說明 |
|---|---|---|
| `api_key` | `VBER_API_KEY` | 你的金鑰（`sk-vb-…`）。傳入 `null` 可匿名讀取公開的模型目錄。 |
| `base_url` | `VBER_BASE_URL`，其次為 `https://api.vber.ai` | API 來源；結尾帶 `/v1` 亦可。 |
| `timeout` | `600` | 秒數，套用在 SDK 所建立 Symfony 或 Guzzle 用戶端的每次嘗試上：Symfony 是最長的無資料時間，涵蓋收到回應之前與讀取主體期間（包括串流與下載）；Guzzle 則是整個傳輸的時間。送出 `Prefer: wait` 的嘗試，逾時至少會比該等待時間多 15 秒。只能針對整個用戶端設定，沒有單次呼叫的逾時。 |
| `max_retries` | `2` | 連線錯誤、逾時、`429` 與 `503` 之後的重試次數；設為 `0` 時，也不會等待仍在執行的請求。 |
| `max_retry_delay` | `60` | 自動等待的 `Retry-After` 上限；更長的會立即拋出。 |
| `default_headers` | — | 附加在每個 API 請求上的標頭（下載結果時絕不送出）。 |
| `http_client` | 自動 | 任何 `Psr\Http\Client\ClientInterface`。請設定為**不**自動跟隨重新導向。SDK 無法變更它的逾時，因此透過它送出的 `Prefer: wait` 最多只要求等待 20 秒，除非以 `http_client_timeout` 告知更長的逾時。 |
| `http_client_timeout` | — | 秒數：你的 `http_client` 的逾時（`0` 表示沒有逾時）。此時 `Prefer: wait` 會比它短 15 秒：設為 75 以上（或 `0`），`tasks->run()` 才能請 API 等滿 60 秒。 |
| `request_factory`、`stream_factory` | 自動 | PSR-17 factory。 |
| `webhook_secret` | `VBER_WEBHOOK_SECRET` | `$client->webhooks` 使用的密鑰（可多組）。 |

每個方法都以陣列接收參數（未知的欄位，例如模型 `input_schema` 中的模型參數，會原樣送出），並可再傳入
選用的 `$options` 陣列：`idempotency_key`、`max_retries`、`headers`，以及建立任務與影片時的 `wait`。
`$options` 一律是最後一個引數，排在方法其他引數之後，例如 `tasks->run($params, $wait, $options)`、
`tasks->wait($id, $wait, $options)`、`files->upload($file, $waitReady, $readyTimeout, $options)`、
`models->retrieve($id, $params, $options)` 與 `videos->downloadContent($id, $variant, $options)`。

## 對話

```php
$completion = $client->chat->completions->create([
    'model' => 'seed-2-1-turbo',
    'messages' => [
        ['role' => 'system', 'content' => 'You are a concise copywriter.'],
        ['role' => 'user', 'content' => 'Write a one-line tagline for a documentary about red foxes.'],
    ],
]);
$completion->text();
$completion->usage->cost; // "0.0001" — the final charge, 4 decimals
```

以 `stream()` 取得串流；最後一個 chunk 帶有用量與扣費金額，`finalCompletion()` 會把所有內容合併成
一個完整的 completion，`text()` 則只產出文字：

```php
$stream = $client->chat->completions->stream(['model' => 'seed-2-1-turbo', 'messages' => $messages]);
foreach ($stream->text() as $delta) {
    echo $delta;
}
echo $stream->usage['cost'];
```

`$stream->close()` 會取消請求，已產生的 token 照常扣費。串流需要能以串流方式讀取回應主體的用戶端
（Symfony HttpClient 可以；Guzzle 預設會先緩衝）。

### 訊息中的檔案

模型詳細資料的 `chat_inputs` 列出模型能在訊息中讀取的檔案種類：`image`、`audio`、`video`、`document`。
沒有這個欄位的模型只讀文字。

```php
$review = $client->chat->completions->create([
    'model' => $model,
    'messages' => [['role' => 'user', 'content' => [
        ['type' => 'file', 'file' => ['file_id' => $file->id], 'cache_control' => ['type' => 'ephemeral']],
        ['type' => 'video_url', 'video_url' => ['url' => 'https://example.com/demo.mp4']],
        ['type' => 'text', 'text' => 'Does the video follow the brief?'],
    ]]],
]);
```

`file` 部分可填[上傳檔案](#檔案)的 `file_id`，或在 `file_data` 填入 `data:` URI 或 HTTPS 網址。`messages` 以
`document` 區塊傳送文件，`responses` 則用 `input_file` 部分。一次請求能帶幾個檔案、檔案大小上限為何，見模型
`input_schema` 中 `messages` 的 `x-chat-files`；超出限制的檔案會以 `input_unprocessable` 失敗。`cache_control`
會快取到該部分為止的提示（含該部分），只對支援的模型有效，其他模型會忽略它。
`usage->prompt_tokens_details` 列出分開計費的 token：`cached_tokens`、`cache_write_tokens`、`audio_tokens`
與 `cached_audio_tokens`。

## 報價

每個生成類資源都有 `quote()`：請求會經過驗證並計價（`dry_run`），但不會執行，也不會扣費。

```php
$quote = $client->tasks->quote(['model' => 'seedance-2-5', 'input' => ['prompt' => $prompt, 'duration' => 5]]);
$quote->cost_estimate; // "1.4071": a conservative estimate, not a cap
$quote->charge_basis;  // "actual_usage": the charge is the price of what the model actually used
```

報價並非上限：最終扣費依實際用量（token、圖片、輸出秒數……）計算，通常低於報價，模型用量超過預估時則會高於報價——無論這次呼叫是否帶有 `max_cost_estimate`。

## 預估上限

每個計費呼叫都接受 `max_cost_estimate`，也就是這次呼叫的預估上限，單位為美元（字串，最多四位小數）。預估高於它的
請求會在任何工作開始之前拋出 `MaxCostEstimateExceededException`（402）；未帶 `max_tokens` 的聊天，其輸出長度限制會調低到它負擔得起的範圍（可能以 finish reason `length` 結束）。
它只檢查預估：扣費依實際用量計算，可能高於它。由 Agent 或批次作業發出的每個呼叫都應設定它。

```php
try {
    $task = $client->tasks->run(['model' => 'seedance-2-5', 'input' => ['prompt' => $prompt, 'duration' => 10], 'max_cost_estimate' => '3.0000']);
} catch (\Vber\Exception\MaxCostEstimateExceededException $e) {
    echo $e->getMessage(); // nothing ran, nothing was charged
}
```

帶有 `max_cost_estimate` 的 `quote()` 會回傳帶著這個預估上限送出之請求的報價（`$quote->max_cost_estimate`）；預估高於它時則拋出同一個例外。

## 影片與其他長時間任務

`tasks->run()` 以 `Prefer: wait` 建立任務（一分鐘內完成的任務會在同一個呼叫中回傳），否則以逐漸拉長的
間隔輪詢，最後回傳成功的任務：

```php
use Vber\Exception\TaskFailedException;
use Vber\Exception\WaitTimeoutException;

try {
    $task = $client->tasks->run(
        ['model' => 'seedance-2-5', 'input' => ['prompt' => 'A red fox running through snow', 'duration' => 5]],
        ['max_wait' => 600],
    );
    $task->outputUrls(); // every result URL, main artefact first
} catch (TaskFailedException $e) {
    echo $e->errorCode, ' ', $e->task->cost; // "0.0000" when refunded
} catch (WaitTimeoutException $e) {
    echo $e->task->status;
}
```

各個步驟：

```php
$created = $client->tasks->create(['model' => $model, 'input' => $input, 'webhook_url' => $url], ['wait' => 30]);
$done = $client->tasks->wait($created->id, ['max_wait' => 300, 'poll_interval' => 2]);
$client->tasks->cancel($created->id);
$client->tasks->retrieve($created->id);
```

輪詢因暫時性的原因失敗時（連線、逾時、`408`、`429`、任何 `5xx`），`run()` 與 `wait()` 不會就此結束，而是
繼續輪詢；有 `Retry-After` 時會照著等待，最長 30 秒。直到達到 `max_wait`，或連續 5 分鐘沒有收到正常回應，
才會停止；後者會拋出最後一次輪詢的例外。停滯的輪詢同樣會在這個時間點中斷，但至少會等 10 秒。其他錯誤會立即結束等待。任務建立之後拋出的每個例外，都會在 `taskId`
（其他例外為 `null`）與訊息中帶有任務 ID。任務仍會繼續執行，而且只收費一次，所以請重新等待它，不要再建立一個：

```php
try {
    $task = $client->tasks->run(['model' => $model, 'input' => $input]);
} catch (Vber\Exception\VberException $e) {
    if ($e->taskId === null || $e instanceof Vber\Exception\TaskFailedException) {
        throw $e; // no task is known to exist, or it has ended
    }
    $task = $client->tasks->wait($e->taskId); // the same task, not a second one
}
```

下載結果時不必把金鑰交給 CDN：

```php
$client->tasks->downloadTo($task, 'fox.mp4');          // streams to disk
$bytes = $client->tasks->download($task, 1)->contents(); // any result, in memory
```

下載失敗時會拋出對應其 HTTP 狀態碼的例外（404 為 `NotFoundException`，以此類推），訊息為
`could not download the file: HTTP <status> from <host>`；儲存主機回傳的錯誤內容不會包含在內。
下載途中連線中斷或停滯時，會拋出 `ConnectionException` 或 `TimeoutException`，且不會重試。`downloadTo()` 與
`saveTo()` 會先寫入目標旁的暫存檔，完成後才重新命名，因此下載失敗時不會留下不完整的檔案，既有的檔案也不受影響。若目標所在的目錄不允許建立檔案，但目標本身可以寫入，則直接寫入目標，此時中斷的下載會留下不完整的內容。Guzzle 會先讀完整個回應才傳回：使用 Guzzle 時，檔案會先讀入暫存串流，下載途中斷線則會從頭重試，與收到標頭前斷線相同。

### 包含多個檔案的結果

3D 模型、分層圖片，或附有最後一格畫面的影片，結果都不只一個檔案：除了結果本身，還有其他格式、貼圖、
材質與預覽圖。`outputFiles()` 會把每個檔案各列一次，結果本身排在最前面，並說明每個檔案是什麼；`downloadAll`
則一次全部存檔：

```php
use Vber\Exception\DownloadException;

foreach ($task->outputFiles() as $f) {
    echo "$f->filename $f->type $f->role $f->format $f->name\n"; // no role: the result itself
}
try {
    $saved = $client->tasks->downloadAll($task, 'out'); // out/<task id>/<filename>
} catch (DownloadException $e) {
    echo count($e->saved), ' saved, ', count($e->failed), " missing: call it again\n";
}
```

- 請依 `role`、`format` 與 `name` 挑選檔案，不要依位置。這個版本不認得的 role 會原樣提供。
- 以檔名互相參照的檔案（OBJ、它的 MTL 與貼圖；glTF 與它的 `.bin`）會保留 API 給的檔名，包括空格與非英文字母，並放在同一個目錄，因此仍能找到彼此。
  其他檔案依 role、名稱與順序命名，例如 `texture-base-color-1.png`。檔名不會重複。
- `size` 以位元組計，`content_type` 說明內容的實際類型：貼圖即使是 JPEG，也會保留 `wood.png` 這樣的檔名。
- 目錄中已有的檔案會保留。部分檔案失敗時，其餘檔案仍會存好，`downloadAll` 會拋出 `DownloadException`，並附上兩份清單；
  再呼叫一次只會下載缺少的檔案。
- 連結過期時，會重新讀取任務以取得新連結。`output_expired` 為 true 時，檔案已不存在。
- 影片結果會先列出影片，最後一格畫面等靜態圖排在最後；`outputUrls()` 的順序相同。

## 排隊與取消

你的帳戶在每個模型類別（`text`、`image`、`video`、`audio`、`3d`、`embedding`）各有一個並行上限，部分模型另
有自己的上限；每個對模型的請求都只計入一個名額池。超過名額池上限的任務不會被拒絕：它會以 `queued` 狀
態被接受並帶有排隊位置 `queue_position`（1 表示下一個開始），名額空出時依建立順序開始。任務的價格在
建立時即已固定、金額即已預授權；排隊期間不佔用名額。`on_update` 會收到 SDK 輪詢到的每個狀態：

```php
$task = $client->tasks->run(
    ['model' => 'seedance-2-5', 'input' => ['prompt' => 'A red fox running through snow']],
    ['max_wait' => 1800, 'on_update' => function (Vber\Object\Task $t): void {
        echo $t->status === 'queued' ? "queued, position {$t->queue_position}\n" : "{$t->status}\n";
    }],
);
```

只有仍在 `queued` 的任務可以取消：取消免費，預授權的金額全額釋放。任務一旦開始（`processing`），
取消會拋出 `TaskNotCancellableException`（409 `task_not_cancellable`），
任務不受影響，只依實際產出收費。執行中的任務可能退回 `queued`（保留原本的位置），
此時可再免費取消。已取消的任務帶有其 `cost`：排隊中取消的不收費；開始後由客服停止的可能有費用：

```php
if ($created->isCancellable()) {
    try {
        $client->tasks->cancel($created->id); // status "canceled", cost "0.0000"
    } catch (Vber\Exception\TaskNotCancellableException $e) {
        // it started in the meantime
    }
}
```

- `queue_position` 是你自己佇列中的位置，不是預估時間；`queued_at` 與 `started_at` 分別說明任務何時
  開始排隊、何時開始執行。
- 佇列已滿時，建立任務會以 `QueueFullException`（429 `queue_full`）拒絕：不會建立任務、不會扣費，
  `details`（`category`、`model`、`queued`、`queue_limit`）會指出是哪個名額池。排隊超過最長排隊時間
  的任務會以 `queue_timeout` 失敗，且不收費。
- `max_wait` 只限制你等待的時間：超過後 `WaitTimeoutException` 會帶著最後一次取得的狀態，而任務仍會
  繼續排隊或執行。
- 同步請求從不排隊：超過上限時會以 `RateLimitException`（`concurrency_limit_exceeded`）拒絕。其回應會
  在 `meta()->concurrency` 中回報名額池：`limit` 為名額池的上限，`remaining` 為此刻還能再發起的請求
  數——即名額池的剩餘名額；若你的 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額。因金鑰自身的上
  限而被拒時不指明名額池（`details` 只有金鑰的 `limit` 與 `in_use`，沒有 `category`），也不帶
  `X-Concurrency-*` 標頭。同步請求與你的任務共用名額池，因此大量的同步請求會延後同一名額池中排隊任務的
  開始時間。
- `account->retrieve()` 會列出每個名額池的上限，以及使用中與排隊中的數量。列在 `concurrency->models`
  中的模型有自己的名額池；其他模型都計入其類別的名額池。

## 列表與分頁

```php
$page = $client->tasks->list(['status' => 'succeeded', 'limit' => 50]);
$page->data;           // this page; $page->hasNextPage(), $page->nextPage()
foreach ($page as $task) {
    // every task, fetching the next pages lazily
}
```

## 圖片、向量與音訊

```php
use Vber\FileInput;

$images = $client->images->generate(['model' => 'seedream-5-5', 'prompt' => 'A red fox in fresh snow', 'size' => '1024x1024']);
$images->data[0]->url;

$edited = $client->images->edit(['model' => $model, 'prompt' => 'Snowy pine forest background', 'image' => FileInput::fromPath('fox.png')]);
// image / mask: URL strings go as JSON, FileInput values as multipart

$vectors = $client->embeddings->create(['model' => $model, 'input' => ['red fox', 'arctic fox']]);

$speech = $client->audio->speech->create(['model' => $model, 'input' => 'Red foxes hunt by sound.', 'voice' => $voice]);
$speech->meta()->cost; // charge from X-Cost
$speech->saveTo('fox.mp3');

$text = $client->audio->transcriptions->create(['model' => $model, 'file' => FileInput::fromPath('clip.mp3')]);
```

回傳不只一個結果的模型會說明每個檔案的身分：分層圖片的底圖與圖層，每張圖都帶有 `role`（`base`、`layer`）、`index`（圖層在堆疊中的層次，`0` 為最底層）、`name`、`description` 與 `box`（在底圖上的位置，像素，`[left, top, right, bottom]`）；任務則在 `output.outputs` 以同樣的欄位列出它產生的每個檔案。請依 `role` 挑選檔案，不要依位置；這些欄位都是選填。[文件](https://www.vber.ai/zh-TW/docs)的「圖片」一章有範例。

## 檔案

```php
use Vber\FileInput;

$file = $client->files->upload(FileInput::fromPath('first-frame.png'));
$client->tasks->run(['model' => 'seedance-2-5', 'input' => ['prompt' => $prompt, 'image_url' => $file->url]]);
```

SDK 會以檔案的 SHA-256 登記它、把位元組上傳到預先簽署的網址（不附帶你的金鑰），並等到檔案狀態為
`ready`。

網址參數也接受你自行存放的檔案網址。檔案會在請求執行時讀取，因此網址必須能公開存取、不需登入，並維持到
請求結束；任務可能先在佇列中等候。檔案無法讀取，或不被模型接受時，會以 `InputUnprocessableException` 失敗，
原因寫在訊息中；若任務已建立，則任務會以代碼 `input_unprocessable` 失敗。先上傳檔案可避免這兩種情況：檔案在
到期之前都能讀取，類型與大小也會在使用前先行檢查。參數接受的類型與大小，見模型 `input_schema` 中該參數的
`x-file`。大小上限見[文件](https://www.vber.ai/zh-TW/docs)的「檔案」一章。

## 資源庫

以 `purpose` `"library"` 上傳的檔案會保留在帳戶的資源庫中，直到你刪除為止（一次性的輸入檔會在一天後過期）。
資源庫以 SHA-256 去除重複：上傳資源庫已有的內容時，會直接回傳既有的檔案，不會再次傳送。凡是接受 URL
的輸入參數，都可以直接填入資源庫檔案的 id（`file_…`）。`files->list` 可依資料夾、類型、標籤與檔名篩選；
`files->update` 可重新命名、搬移與更換標籤；`files->delete` 會釋出空間；`files->downloadContent`
會下載內容；`files->usage` 會回報配額（`bytes_used` 與 `bytes_limit`）以及各資料夾的用量。

**資源庫需要先開通一次。** 帳戶開通資源庫之前，無法加入任何檔案：到控制台的「資源庫」頁面開通，或呼叫
`$client->files->enable()`。開通免費，每個帳戶只需一次；平台可能要求帳戶的累計儲值金額先達到門檻（`min_paid`；
`"0.0000"` 代表沒有條件）。`files->usage` 會告訴你帳戶目前的狀態：`enabled`，以及尚未開通時的 `min_paid`、`paid`
與 `eligible`（現在開通是否會成功）。門檻未達到時，開通會以 `BadRequestException`（`invalid_parameter`）失敗，訊息中會寫明這兩個金額；
上傳到尚未開通的資源庫則會收到 `purpose` 上的 `invalid_parameter`。`files->upload` 不會替你開通資源庫。

```php
$library = $client->files->usage();
if (!$library->enabled) {
    if ($library->eligible) {
        $client->files->enable(); // once per account, free
    } else {
        echo "opens at {$library->min_paid} paid in total; {$library->paid} so far\n";
    }
}
```

```php
use Vber\FileInput;

$file = $client->files->upload(FileInput::fromPath('fox.png'), options: [
    'purpose' => 'library',
    'folder' => 'characters/fox',
    'tags' => ['reference'],
]);
$client->tasks->run(['model' => 'seedance-2-5', 'input' => ['prompt' => $prompt, 'image_url' => $file->id]]);

foreach ($client->files->list(['folder' => 'characters/fox']) as $item) {
    echo $item->filename, ' ', $item->size, "\n";
}

$usage = $client->files->usage();
echo $usage->bytes_used, ' / ', $usage->bytes_limit, "\n";
```

`purpose`、`folder` 與 `tags` 寫在 `files->upload` 的 `$options` 裡。在 `files->list` 與
`files->update` 中，`folder` 為 `''` 代表最上層。

## 帳戶與模型

```php
$account = $client->account->retrieve();
$account->available;
$account->concurrency->categories; // per category: limit, in_use, queued, next_tier
$account->concurrency->models;     // models with a pool of their own

$models = $client->models->list(['modality' => 'video']);
$detail = $client->models->retrieve('seedance-2-5'); // input_schema, output_schema, pricing
```

即將下架的模型，`status` 為 `"deprecated"`，仍可正常呼叫。`retires_at`（Unix 秒；未設定結束時間時為 `null`）
是它停止服務的時間：屆時模型會從清單移除，呼叫它在 90 天內會得到 `model_retired`，之後則是 `model_not_found`。`replacement` 是建議改用的模型 ID，
有指定時才會出現。

`status` 為 `"preview"` 的模型是你的帳戶可在上架前呼叫的模型：它不會出現在列表中，只有詳情會是這個狀態，
參數與價格仍可能調整。對不能呼叫它的帳戶而言，這個名稱不存在（`model_not_found`）。

## 相容介面

也提供 OpenAI Videos、Anthropic Messages 與 OpenAI Responses，方便沿用既有的程式碼：

```php
$video = $client->videos->create(['model' => 'seedance-2-5', 'prompt' => $prompt, 'seconds' => '5'], ['wait' => 30]);
$mp4 = $client->videos->downloadContent($video->id);   // or 'thumbnail'

$message = $client->messages->create(['model' => $model, 'max_tokens' => 1024, 'messages' => $messages]);
foreach ($client->messages->stream(['model' => $model, 'max_tokens' => 1024, 'messages' => $messages]) as $event) {
    echo $event->type, PHP_EOL;
}

$response = $client->responses->create(['model' => $model, 'input' => 'Write a tagline.']);
$response->outputText();
```

## 錯誤

API 錯誤是 `Vber\Exception\ApiException`，帶有 `status`、`type`、`errorCode`、`param`、`requestId`、
`retryAfter` 與 `details`（平台的錯誤碼放在 `errorCode`：PHP 保留了 `getCode()`）。例外類別依錯誤碼而定：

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
類別繼承 `ServerException`。傳輸層的失敗是 `ConnectionException` 與繼承它的 `TimeoutException`，讀取回應主體或
串流途中斷線時也一樣；以上全部都繼承 `VberException`。

`TaskNotCancellableException` 繼承 `ConflictException`，`QueueFullException` 繼承
`RateLimitException`。呼叫本身從不拋出 `queue_timeout`：它是排隊超過最長排隊時間的任務（不收費）其
`TaskFailedException` 的 `errorCode`。

```php
try {
    $client->tasks->create(['model' => $model, 'input' => $input]);
} catch (Vber\Exception\QueueFullException $e) {
    echo "{$e->details['queued']} tasks already queued; retry in {$e->retryAfter}s or cancel some";
} catch (Vber\Exception\ApiException $e) {
    error_log("{$e->errorCode}: {$e->getMessage()} ({$e->requestId})");
}
```

曾經上架、在最近 90 天內下架的模型，會回 `model_retired` 而不是 `model_not_found`。`ModelRetiredException` 繼承 `NotFoundException`，
原本處理模型不存在的程式碼仍會接到它；它不會重試，也不收費。`retiredAt()` 是模型下架的時間（Unix 秒），`replacement()`
是替代模型的 ID；沒有指定替代模型或替代模型已不再販售時為 `null`。超過 90 天後，這個 ID 會和任何不存在的名稱一樣回
`model_not_found`。替代模型接受的輸入與價格可能不同：改用之前先讀取它的模型詳情。

```php
try {
    $client->tasks->create(['model' => $model, 'input' => $input]);
} catch (Vber\Exception\ModelRetiredException $e) {
    // retiredAt() is Unix seconds; replacement() is null when no model is named
    echo "$model was retired; switch to " . ($e->replacement() ?? 'another model');
}
```

## 重試與冪等

連線錯誤、逾時、`429` 與 `503` 會以指數退避重試；API 送出 `Retry-After` 時
則恰好等待該時間（長於 `max_retry_delay` 的會立即拋出）。不會重試的有：`409 task_not_cancellable`，以
及 `details['limit']` 為 `0` 的 `429 concurrency_limit_exceeded`（該模型不對你的帳戶開放，或你的 API
金鑰自身的並行上限為 0）。每個 POST 都帶有 `Idempotency-Key`（`sdk-<uuid>`），每次重試都相同；傳入
`idempotency_key`，就能讓請求跨行程安全地重複送出（鍵保留 24 小時）。讀取 JSON 回應途中斷線，也會以同樣方式
重試；已經開始的串流或下載則不會（使用 Guzzle 時，下載會在該次嘗試內整個讀完，因此會重試）。

`409 request_in_progress` 表示同一次呼叫先前的嘗試仍在執行。它不計入重試次數：呼叫會以相同的鍵重複送
出，最長 10 分鐘（`max_retries` 設為 0 時關閉），讓你取得第一次的結果而不是錯誤。每個 POST 的錯誤都
會在 `$e->idempotencyKey` 中帶有送出時使用的鍵：要再試一次，請以該鍵重複相同的呼叫，換用新的鍵可能會
執行並扣費兩次。
收到 `200` 之後的錯誤也一樣：失敗或中斷的串流，以及無法讀取的回應，都會帶有這個鍵。

## Webhook

信任每次投遞之前，先以**原始**請求主體驗證它：

```php
use Vber\Webhooks;
use Vber\Exception\WebhookVerificationException;

$payload = file_get_contents('php://input');
try {
    $event = Webhooks::verifyPayload($payload, $_SERVER['HTTP_X_VBER_SIGNATURE'] ?? ''); // secret: VBER_WEBHOOK_SECRET
} catch (WebhookVerificationException) {
    http_response_code(400);
    exit;
}
if ($event->type === 'task.succeeded') {
    deliver($event->task()); // the full task snapshot
}
http_response_code(204);
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`；輪替密鑰期間，標頭會為
  每一組有效的密鑰各帶一個 `v1`，也可以傳入多組密鑰。
- 超過 `tolerance` 秒（預設 300）的舊簽章一律拒絕，以防重送攻擊。
- 投遞至少一次且不保證順序：請以 `$event->id`（`X-Event-Id` 標頭）去除重複。
- `Webhooks::sign($payload, $secret, $timestamp)` 會產生一個標頭，方便測試你自己的處理程式。

## 金額

金額是美元十進位字串，絕不使用浮點數。金額欄位（`cost`、`cost_estimate`、`balance`、`available`、
`min_charge`、各項限額）恰有四位小數（`"1.3955"`）；目錄的單位價格（`$model->pricing->items[$i]->price`）
有 4 到 9 位小數（`"0.2790924"`），且從不逐項取整：一次扣費是各項「數量 × 單位價格」的總和，最後只
無條件進位一次到 $0.0001。以下輔助函式可精確解析這兩種格式：

```php
use Vber\Money;

$total = array_sum(array_map(fn ($t) => Money::toNanoUsd($t->cost ?? '0'), $page->data));
Money::formatUsd($total); // "12.4310"
Money::formatUsd(30 * Money::toNanoUsd('0.2790924')); // "8.3728": 30 s, rounded up once
```

帶有 `increment` 的價格項目依「已開始的單位」計費：數量先向上取整至它的倍數，再套用單價（`output_second` 上的 `"1"`：
每個已開始的秒）。帶有 `output.` 條件的項目按回傳的檔案逐一計費，每個檔案各自取整。這些計算交給 `quote()` 即可。

## 回應中繼資料

每個回應物件（包括分頁、串流與二進位回應）都有 `meta()`（`requestId`、來自 `X-Cost` 的 `cost`、`rateLimit`、`concurrency`——來自同步
生成回應的 `X-Concurrency-*`：`limit` 為該請求所屬名額池的上限，`remaining` 為此刻還能再發起的請求數
（名額池的剩餘名額；若 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額）；名額池不設上限時為
null——`idempotencyKey`、`headers`）；JSON 回應物件另有 `toArray()`，內容與收到的 JSON 完全一致。
