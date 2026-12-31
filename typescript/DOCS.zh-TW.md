---
title: TypeScript SDK
description: 官方 TypeScript 與 JavaScript 用戶端：支援 Node 18+、Deno、Bun 與 Edge 執行環境。
sdk: typescript
package: '@vber.ai/sdk'
version: 0.4.0
install: npm install @vber.ai/sdk
order: 1
---

# TypeScript SDK

`@vber.ai/sdk` 以一個有型別的用戶端包裝整個公開 API，沒有任何執行期相依套件。它只用到 `fetch`、
Web Crypto 與 Web Streams，因此同一個套件可以在 Node 18+、Deno 2、Bun 與 Edge 執行環境上執行，
ES 模組與 CommonJS 皆可使用。English: [`DOCS.md`](DOCS.md)。

## 安裝

```sh
npm install @vber.ai/sdk      # pnpm add / yarn add / bun add work the same
```

```ts
import Vber from '@vber.ai/sdk';          // ESM
const { Vber } = require('@vber.ai/sdk'); // CommonJS
```

範例中的模型 ID 僅供參考，目前上架的模型請見[模型頁面](https://www.vber.ai/zh-TW/models)。

## 設定

```ts
const client = new Vber({
  apiKey: process.env.VBER_API_KEY, // the default
  timeout: 120_000,                    // ms per attempt (default 10 min)
  maxRetries: 3,                       // default 2
});
```

| 選項 | 預設值 | 說明 |
|---|---|---|
| `apiKey` | `VBER_API_KEY` | 你的金鑰（`sk-vb-…`）。傳入 `null` 可匿名讀取公開的模型目錄。 |
| `baseURL` | `VBER_BASE_URL`，其次為 `https://api.vber.ai` | API 來源；結尾帶 `/v1` 亦可。 |
| `timeout` | `600000` | 單次嘗試的時間上限（毫秒），包含讀取回應主體。 |
| `maxRetries` | `2` | 連線錯誤、逾時、`429` 與 `503` 之後的重試次數；設為 `0` 時，也不會等待仍在執行的請求。 |
| `maxRetryDelay` | `60000` | 自動等待的 `Retry-After` 上限；更長的會立即拋出。 |
| `defaultHeaders` | — | 附加在每個 API 請求上的標頭（下載結果時絕不送出）。 |
| `fetch` | 全域 `fetch` | 自訂實作（代理伺服器、監測、測試）。 |
| `webhookSecret` | `VBER_WEBHOOK_SECRET` | `client.webhooks.verify()` 使用的密鑰（可多組）。 |
| `dangerouslyAllowBrowser` | `false` | 解除 SDK 拒絕在網頁中執行的限制。它只解除這道防護：API 不送出 CORS 標頭，因此瀏覽器無法直接呼叫它。請把金鑰留在你的伺服器上。 |

每個方法也接受單次呼叫的選項：`{ idempotencyKey, timeout, maxRetries, headers, signal }`。

## 對話

```ts
const completion = await client.chat.completions.create({
  model: 'seed-2-1-turbo',
  messages: [
    { role: 'system', content: 'You are a concise copywriter.' },
    { role: 'user', content: 'Write a one-line tagline for a documentary about red foxes.' },
  ],
});
completion.choices[0].message.content;
completion.usage.cost; // "0.0001" — the final charge, 4 decimals
```

以 `stream()`（或 `create({ stream: true })`）取得串流，再用 `for await` 逐一讀取。最後一個 chunk
帶有用量與扣費金額；`finalCompletion()` 會把所有內容合併成一個完整的 completion。

```ts
const stream = await client.chat.completions.stream({ model: 'seed-2-1-turbo', messages });
for await (const chunk of stream) {
  process.stdout.write(chunk.choices[0]?.delta.content ?? '');
}
console.log(stream.usage?.cost);

const joined = await (await client.chat.completions.stream({ model, messages })).finalCompletion();
```

以 `stream.controller.abort()`（或傳入 `signal`）中止串流：請求會被取消，已產生的 token 照常扣費。
接著迴圈會拋出該 signal 的 `AbortError`（即它的 `reason`），而不是 `VberError`；任何透過 `signal`
中止的呼叫都是如此。輸出開始之後才發生的錯誤，會以有型別的錯誤從迴圈中拋出；
中途斷線則是 `APIConnectionError`，且串流不會重試。

不屬於 OpenAI 格式的模型參數直接放進請求主體即可，可用的參數見模型的 `input_schema`
（`client.models.retrieve(id)`）。

### 訊息中的檔案

模型詳細資料的 `chat_inputs` 列出模型能在訊息中讀取的檔案種類：`image`、`audio`、`video`、`document`。
沒有這個欄位的模型只讀文字。

```ts
const review = await client.chat.completions.create({
  model,
  messages: [
    {
      role: 'user',
      content: [
        { type: 'file', file: { file_id: file.id }, cache_control: { type: 'ephemeral' } },
        { type: 'video_url', video_url: { url: 'https://example.com/demo.mp4' } },
        { type: 'text', text: 'Does the video follow the brief?' },
      ],
    },
  ],
});
```

`file` 部分可填[上傳檔案](#檔案)的 `file_id`，或在 `file_data` 填入 `data:` URI 或 HTTPS 網址。`messages` 以
`document` 區塊傳送文件，`responses` 則用 `input_file` 部分。一次請求能帶幾個檔案、檔案大小上限為何，見模型
`input_schema` 中 `messages` 的 `x-chat-files`；超出限制的檔案會以 `input_unprocessable` 失敗。`cache_control`
會快取到該部分為止的提示（含該部分），只對支援的模型有效，其他模型會忽略它。
`usage.prompt_tokens_details` 列出分開計費的 token：`cached_tokens`、`cache_write_tokens`、`audio_tokens`
與 `cached_audio_tokens`。

## 報價

每個生成類資源都有 `quote()`：請求會經過驗證並計價（`dry_run`），但不會執行，也不會扣費。

```ts
const quote = await client.tasks.quote({ model: 'seedance-2-5', input: { prompt, duration: 5 } });
quote.cost_estimate; // "1.4071": a conservative estimate, not a cap
quote.charge_basis; // "actual_usage": the charge is the price of what the model actually used
```

`chat.completions`、`embeddings`、`images`、`audio.speech`、`tasks`、`videos`、`messages` 與
`responses` 都提供這個方法。報價並非上限：最終扣費依實際用量（token、圖片、輸出秒數……）計算，
通常低於報價，模型用量超過預估時則會高於報價——無論這次呼叫是否帶有 `max_cost_estimate`。

## 預估上限

每個計費呼叫都接受 `max_cost_estimate`，也就是這次呼叫的預估上限，單位為美元（字串，最多四位小數）。預估高於它的
請求會在任何工作開始之前以 `MaxCostEstimateExceededError`（402）失敗；未帶 `max_tokens` 的聊天，其輸出長度限制會調低到它負擔得起的範圍（可能以 finish reason `length` 結束）。
它只檢查預估：扣費依實際用量計算，可能高於它。由 Agent 或批次作業發出的每個呼叫都應設定它。

```ts
import { MaxCostEstimateExceededError } from '@vber.ai/sdk';

try {
  const task = await client.tasks.run({ model: 'seedance-2-5', input: { prompt, duration: 10 }, max_cost_estimate: '3.0000' });
} catch (e) {
  if (e instanceof MaxCostEstimateExceededError) console.log(e.message); // nothing ran, nothing was charged
  else throw e;
}
```

帶有 `max_cost_estimate` 的 `quote()` 會回傳帶著這個預估上限送出之請求的報價（`quote.max_cost_estimate`）；預估高於它時則拋出同一個錯誤。

## 影片與其他長時間任務

`tasks.run()` 以 `Prefer: wait` 建立任務（一分鐘內完成的任務會在同一個呼叫中回傳），否則以逐漸拉長的
間隔輪詢，最後以成功的任務 resolve：

```ts
const task = await client.tasks.run(
  { model: 'seedance-2-5', input: { prompt: 'A red fox running through snow', duration: 5, resolution: '720p' } },
  { maxWait: 10 * 60_000 },
);
task.output;          // { video_url: 'https://cdn…/out.mp4', … }
task.cost;            // "1.4071"
client.tasks.outputUrls(task); // every result URL, main artefact first
```

任務失敗或被取消時，它會拋出 `TaskFailedError`；超過 `maxWait` 時則拋出 `WaitTimeoutError`（帶有最後
一次取得的狀態）。`TaskFailedError` 帶有該任務（已退款時其 `cost` 為 `"0.0000"`）與 `code`，也就是任務的
`error.code`：任務被取消時沒有這個值。

各個步驟也可以單獨使用：

```ts
const created = await client.tasks.create({ model, input, webhook_url, metadata: { order_id: '42' } }, { wait: 30 });
const done = await client.tasks.wait(created.id, { maxWait: 300_000, pollInterval: 2_000 });
await client.tasks.cancel(created.id);
const one = await client.tasks.retrieve(created.id);
```

`wait()` 會以任何終止狀態的任務（`succeeded`、`failed` 或 `canceled`）完成，只會拋出
`WaitTimeoutError` 或輪詢本身的錯誤：請自行檢查 `status`。只有 `run()` 會拋出 `TaskFailedError`。

輪詢若因暫時性原因失敗（連線中斷、逾時、`408`、`429` 或 5xx），等待不會因此結束：SDK 會繼續輪詢，
直到超過 `maxWait`（拋出 `WaitTimeoutError`）；只有連續 5 分鐘沒有任何一次輪詢得到回應時，才會拋出最後一次的
錯誤。停滯的輪詢同樣會在這個時間點中斷，但至少會等 10 秒。任務一旦建立，`run()`
與 `wait()` 拋出的每個錯誤都會在 `taskId` 與訊息中帶有任務的 ID。任務可能仍在執行：請用這個 ID
再次等待，因為再呼叫一次 `run()` 會建立第二個任務並另外收費。

下載結果時不必把金鑰交給 CDN：SDK 會自行抓取結果網址，且不附帶任何憑證。

```ts
import { saveTo } from '@vber.ai/sdk/node'; // Node, Bun, Deno

const file = await client.tasks.download(task);        // main artefact; { index } picks another
await saveTo(file, 'fox.mp4');                        // streams to disk
const bytes = await (await client.tasks.download(task)).bytes(); // or keep it in memory
```

結果檔案在 `task.expires_at` 到期（預設為 7 天）。從 CDN 下載失敗時，會拋出對應其狀態碼的錯誤類別
（檔案已到期或已刪除時為 `NotFoundError`），訊息為 `could not download the file: HTTP 404 from <host>`；
不會包含儲存服務本身的回應內容。下載途中斷線會拋出 `APIConnectionError`，且不會重試。`saveTo` 會先寫入
目標旁的暫存檔，完成後再改名，因此中斷的下載不會留下不完整的檔案，也不會損壞既有的檔案。若目標所在的目錄不允許建立檔案，但目標本身可以寫入，則直接寫入目標，此時中斷的下載會留下不完整的內容。

### 包含多個檔案的結果

3D 模型、分層圖片，或附有最後一格畫面的影片，結果都不只一個檔案：除了結果本身，還有其他格式、貼圖、
材質與預覽圖。`outputFiles(task)` 會把每個檔案各列一次，結果本身排在最前面，並說明每個檔案是什麼；`saveAll`
則一次全部存檔：

```ts
import { saveAll } from '@vber.ai/sdk/node'; // Node, Bun, Deno

for (const f of client.tasks.outputFiles(task)) {
  console.log(f.filename, f.type, f.role, f.format, f.name); // no role: the result itself
}
const saved = await saveAll(client, task, './out'); // ./out/<task id>/<filename>
console.log(saved.map((s) => s.path));
```

- 請依 `role`、`format` 與 `name` 挑選檔案，不要依位置。這個版本不認得的 role 會原樣提供。
- 以檔名互相參照的檔案（OBJ、它的 MTL 與貼圖；glTF 與它的 `.bin`）會保留 API 給的檔名，包括空格與非英文字母，並放在同一個目錄，因此仍能找到彼此。
  其他檔案依 role、名稱與順序命名，例如 `texture-base-color-1.png`。檔名不會重複。
- `size` 以位元組計，`contentType` 說明內容的實際類型：貼圖即使是 JPEG，也會保留 `wood.png` 這樣的檔名。
- 目錄中已有的檔案會保留。部分檔案失敗時，其餘檔案仍會存好，`saveAll` 會拋出 `DownloadError`，並附上兩份清單；
  再呼叫一次只會下載缺少的檔案。
- 連結過期時，會重新讀取任務以取得新連結。`output_expired` 為 true 時，檔案已不存在。
- 影片結果會先列出影片，最後一格畫面等靜態圖排在最後；`client.tasks.outputUrls(task)` 的順序相同。

## 排隊與取消

你的帳戶在每個模型類別（`text`、`image`、`video`、`audio`、`3d`、`embedding`）各有一個並行上限，部分模型另
有自己的上限；每個對模型的請求都只計入一個名額池。超過名額池上限的任務不會被拒絕：它會以 `queued` 狀
態被接受並帶有排隊位置 `queue_position`（1 表示下一個開始），名額空出時依建立順序開始。任務的價格在
建立時即已固定、金額即已預授權；排隊期間不佔用名額。`onUpdate` 會收到 SDK 輪詢到的每個狀態：

```ts
const task = await client.tasks.run(
  { model: 'seedance-2-5', input: { prompt: 'A red fox running through snow' } },
  {
    maxWait: 30 * 60_000,
    onUpdate: (t) => console.log(t.status === 'queued' ? `queued, position ${t.queue_position}` : t.status),
  },
);
```

只有仍在 `queued` 的任務可以取消：取消免費，預授權的金額全額釋放。任務一旦開始（`processing`），
取消會拋出 `TaskNotCancellableError`（409 `task_not_cancellable`），
任務不受影響，只依實際產出收費。執行中的任務可能退回 `queued`（保留原本的位置），
此時可再免費取消。已取消的任務帶有其 `cost`：排隊中取消的不收費；開始後由客服停止的可能有費用：

```ts
import { TaskNotCancellableError, isCancellable } from '@vber.ai/sdk';

if (isCancellable(created)) {
  try {
    await client.tasks.cancel(created.id); // status "canceled", cost "0.0000"
  } catch (e) {
    if (!(e instanceof TaskNotCancellableError)) throw e; // it started in the meantime
  }
}
```

- `queue_position` 是你自己佇列中的位置，不是預估時間；`queued_at` 與 `started_at` 分別說明任務何時
  開始排隊、何時開始執行。
- 佇列已滿時，建立任務會以 `QueueFullError`（429 `queue_full`）拒絕：不會建立任務、不會扣費，
  `details`（`category`、`model`、`queued`、`queue_limit`）會指出是哪個名額池。排隊超過最長排隊時間
  的任務會以 `queue_timeout` 失敗，且不收費。
- `maxWait` 只限制你等待的時間：超過後 `WaitTimeoutError` 會帶著最後一次取得的狀態，而任務仍會繼續排
  隊或執行。
- 同步請求從不排隊：超過上限時會以 `RateLimitError`（`concurrency_limit_exceeded`）拒絕。其回應會在
  `_meta.concurrency` 中回報名額池：`limit` 為名額池的上限，`remaining` 為此刻還能再發起的請求數——即名
  額池的剩餘名額；若你的 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額。因金鑰自身的上限而被拒
  時不指明名額池（`details` 只有金鑰的 `limit` 與 `in_use`，沒有 `category`），也不帶
  `X-Concurrency-*` 標頭。同步請求與你的任務共用名額池，因此大量的同步請求會延後同一名額池中排隊任務的
  開始時間。
- `account.retrieve()` 會列出每個名額池的上限，以及使用中與排隊中的數量。列在 `concurrency.models`
  中的模型有自己的名額池；其他模型都計入其類別的名額池。

## 列表與分頁

`tasks.list()` 回傳一頁結果；迭代它時會按需逐頁讀取後續的每一頁。

```ts
const page = await client.tasks.list({ status: 'succeeded', limit: 50 });
page.data;          // this page
page.hasNextPage(); // and page.getNextPage()
for await (const task of page) {
  // every task, newest first
}
```

## 圖片、向量與音訊

```ts
const images = await client.images.generate({ model: 'seedream-5-5', prompt: 'A red fox in fresh snow', size: '1024x1024' });
images.data[0].url;

const edited = await client.images.edit({ model, prompt: 'Snowy pine forest background', image: await readFile('fox.png') });
// image / mask: URLs are sent as JSON, Blob / Uint8Array / ArrayBuffer as multipart

const vectors = await client.embeddings.create({ model, input: ['red fox', 'arctic fox'] });

const speech = await client.audio.speech.create({ model, input: 'Red foxes hunt by sound.', voice });
speech._meta.cost;                      // charge from X-Cost
await saveTo(speech, 'fox.mp3');

const text = await client.audio.transcriptions.create({ model, file: audioBytes, filename: 'clip.mp3' });
```

在 Node 18 上，第一次 multipart 上傳（以位元組傳給 `images.edit`、`audio.transcriptions` 或
`videos.create`）會印出一次關於 `buffer.File` 的 `ExperimentalWarning`。它來自 Node 本身的 `FormData`，
而不是 SDK；Node 20 以上不會印出。

回傳不只一個結果的模型會說明每個檔案的身分：分層圖片的底圖與圖層，每張圖都帶有 `role`（`base`、`layer`）、`index`（圖層在堆疊中的層次，`0` 為最底層）、`name`、`description` 與 `box`（在底圖上的位置，像素，`[left, top, right, bottom]`）；任務則在 `output.outputs` 以同樣的欄位列出它產生的每個檔案。請依 `role` 挑選檔案，不要依位置；這些欄位都是選填。[文件](https://www.vber.ai/zh-TW/docs)的「圖片」一章有範例。

## 檔案

圖片、音訊、影片、3D 或文件檔案只需上傳一次，再把回傳的網址傳給任何網址參數即可。SDK 會以檔案的 SHA-256
登記它、把位元組上傳到預先簽署的網址（不附帶你的金鑰），並等到檔案狀態為 `ready`：

```ts
import { readUpload } from '@vber.ai/sdk/node';

const { data, filename, contentType } = await readUpload('first-frame.png');
const file = await client.files.upload(data, { filename, contentType });
await client.tasks.run({ model: 'seedance-2-5', input: { prompt, image_url: file.url } });
```

檔案未通過驗證時（例如內容與傳送時指定的類型不符），會拋出 `FileRejectedError`。它繼承 `VberError`
而不是 `APIError`，因此需要另外處理。

網址參數也接受你自行存放的檔案網址。檔案會在請求執行時讀取，因此網址必須能公開存取、不需登入，並維持到
請求結束；任務可能先在佇列中等候。檔案無法讀取，或不被模型接受時，會以 `InputUnprocessableError` 失敗，
原因寫在訊息中；若任務已建立，則任務會以代碼 `input_unprocessable` 失敗。先上傳檔案可避免這兩種情況：檔案在
到期之前都能讀取，類型與大小也會在使用前先行檢查。參數接受的類型與大小，見模型 `input_schema` 中該參數的
`x-file`。大小上限見[文件](https://www.vber.ai/zh-TW/docs)的「檔案」一章。

## 資源庫

以 `purpose: "library"` 上傳的檔案會保留在帳戶的資源庫中，直到你刪除為止（一次性的輸入檔會在一天後過期）。資源庫以 SHA-256
去除重複：上傳資源庫已有的內容時，會直接回傳既有的檔案，不會再次傳送。凡是接受 URL 的輸入參數，都可以直接填入資源庫檔案的 id
（`file_…`）。`list` 可依資料夾、類型、標籤與檔名篩選；`update` 可重新命名、搬移與更換標籤；`delete` 會釋出空間；
`downloadContent` 會下載內容；`usage` 會回報配額（`bytes_used` 與 `bytes_limit`）以及各資料夾的用量。

**資源庫需要先開通一次。** 帳戶開通資源庫之前，無法加入任何檔案：到控制台的「資源庫」頁面開通，或呼叫
`client.files.enable()`。開通免費，每個帳戶只需一次；平台可能要求帳戶的累計儲值金額先達到門檻（`min_paid`；
`"0.0000"` 代表沒有條件）。`usage` 會告訴你帳戶目前的狀態：`enabled`，以及尚未開通時的 `min_paid`、`paid`
與 `eligible`（現在開通是否會成功）。門檻未達到時，開通會以 `BadRequestError`（`invalid_parameter`）失敗，訊息中會寫明這兩個金額；
上傳到尚未開通的資源庫則會收到 `purpose` 上的 `invalid_parameter`。`upload` 不會替你開通資源庫。

```ts
const library = await client.files.usage();
if (!library.enabled) {
  if (library.eligible) await client.files.enable(); // once per account, free
  else console.log(`opens at ${library.min_paid} paid in total; ${library.paid} so far`);
}
```

```ts
const asset = await client.files.upload(data, {
  filename,
  contentType,
  purpose: 'library',
  folder: 'characters/fox',
  tags: ['reference'],
});
await client.tasks.run({ model: 'seedance-2-5', input: { prompt, image_url: asset.id } });

for await (const f of await client.files.list({ folder: 'characters', recursive: true })) console.log(f.id, f.filename);
const usage = await client.files.usage();
console.log(`${usage.bytes_used} of ${usage.bytes_limit} bytes`, usage.folders);
```

## 帳戶與模型

```ts
const account = await client.account.retrieve();
account.available;           // what can be authorized right now
account.concurrency.categories; // per category: limit, in_use, queued, next_tier
account.concurrency.models;     // models with a pool of their own

const models = await client.models.list({ modality: 'video' });
const detail = await client.models.retrieve('seedance-2-5'); // input_schema, output_schema, pricing
```

帶金鑰呼叫時顯示的是你帳戶的價格；`apiKey: null` 時則是公開價格。

即將下架的模型，`status` 為 `"deprecated"`，仍可正常呼叫。`retires_at`（Unix 秒；未設定結束時間時為 `undefined`）
是它停止服務的時間：屆時模型會從清單移除，呼叫它在 90 天內會得到 `model_retired`，之後則是 `model_not_found`。`replacement` 是建議改用的模型 ID，
有指定時才會出現。

`status` 為 `"preview"` 的模型是你的帳戶可在上架前呼叫的模型：它不會出現在列表中，只有詳情會是這個狀態，
參數與價格仍可能調整。對不能呼叫它的帳戶而言，這個名稱不存在（`model_not_found`）。

## 相容介面

也提供 OpenAI Videos、Anthropic Messages 與 OpenAI Responses，方便沿用既有的程式碼：

```ts
const video = await client.videos.create({ model: 'seedance-2-5', prompt, seconds: '5', size: '1280x720' }, { wait: 30 });
const mp4 = await client.videos.downloadContent(video.id);                 // or { variant: 'thumbnail' }

const message = await client.messages.create({ model, max_tokens: 1024, messages });
for await (const event of await client.messages.create({ model, max_tokens: 1024, messages, stream: true })) { /* … */ }

const response = await client.responses.create({ model, input: 'Write a tagline.' });
```

## 錯誤

每個 API 錯誤都是 `APIError`，帶有 `status`、`type`、`code`、`message`、`param`、`requestId` 與
`retryAfter`。錯誤類別依錯誤 `code` 而定：

| 類別 | HTTP | 錯誤碼 |
|---|---|---|
| `BadRequestError` | 400 | `invalid_parameter`、`missing_parameter`、`unsupported_parameter`、`invalid_json` |
| `AuthenticationError` | 401 | `invalid_api_key`、`revoked_api_key` |
| `BillingError` | 402 | `insufficient_balance`、`spend_limit_exceeded`、`account_restricted` |
| `MaxCostEstimateExceededError` | 402 | `max_cost_estimate_exceeded` |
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

`MaxCostEstimateExceededError` 繼承 `BillingError`；三個 422 類別繼承 `UnprocessableEntityError`；5xx 類別繼承
`ServerError`。用戶端這一側的失敗是 `APIConnectionError` 及其子類別 `APITimeoutError`、`WaitTimeoutError`、
`TaskFailedError` 與 `FileRejectedError`（上傳的檔案未通過驗證）；以上全部都繼承 `VberError`。

`TaskNotCancellableError` 繼承 `ConflictError`，`QueueFullError` 繼承 `RateLimitError`。呼叫本身從不
拋出 `queue_timeout`：它是排隊超過最長排隊時間的任務（不收費）其 `TaskFailedError` 的 `code`。

```ts
import { BillingError, QueueFullError, APIError } from '@vber.ai/sdk';

try {
  await client.tasks.create({ model, input });
} catch (e) {
  if (e instanceof QueueFullError) {
    console.log(`${e.details?.queued} tasks already queued; retry in ${e.retryAfter}s or cancel some`);
  } else if (e instanceof BillingError) {
    // top up
  } else if (e instanceof APIError) {
    console.error(e.code, e.message, e.requestId); // quote the request id to support
  } else throw e;
}
```

曾經上架、在最近 90 天內下架的模型，會回 `model_retired` 而不是 `model_not_found`。`ModelRetiredError` 繼承 `NotFoundError`，
原本處理模型不存在的程式碼仍會接到它；它不會重試，也不收費。`retiredAt` 是模型下架的時間（Unix 秒），`replacement`
是替代模型的 ID；沒有指定替代模型或替代模型已不再販售時為 `null`。超過 90 天後，這個 ID 會和任何不存在的名稱一樣回
`model_not_found`。替代模型接受的輸入與價格可能不同：改用之前先讀取它的模型詳情。

```ts
import { ModelRetiredError } from '@vber.ai/sdk';

try {
  await client.tasks.create({ model, input });
} catch (e) {
  if (!(e instanceof ModelRetiredError)) throw e;
  // retiredAt is Unix seconds; replacement is null when no model is named
  console.warn(`${model} was retired; switch to ${e.replacement ?? 'another model'}`);
}
```

`message` 可能是來自模型後端、經過清理的說明文字：請視為不可信任的文字。

## 重試、逾時與冪等

- 連線錯誤、逾時、`429` 與 `503` 會以指數退避重試 `maxRetries` 次（0.5 秒、
  1 秒、2 秒……並加上隨機抖動）；API 送出 `Retry-After` 時則恰好等待該時間。長於 `maxRetryDelay` 的
  `Retry-After` 會立即拋出，由你決定如何處理。不會重試的有：`409 task_not_cancellable`，以及
  `details.limit` 為 `0` 的 `429 concurrency_limit_exceeded`（該模型不對你的帳戶開放，或你的 API 金鑰
  自身的並行上限為 0）。
- 每個 POST 都帶有 `Idempotency-Key`（`sdk-<uuid>`），每次重試都相同：API 會重送第一次的結果，而不會
  執行並扣費兩次。傳入你自己的 `idempotencyKey`，就能讓請求跨行程安全地重複送出（鍵保留 24 小時）。
- `409 request_in_progress` 表示同一次呼叫先前的嘗試仍在執行。它不計入重試次數：呼叫會以相同的鍵重複
  送出，最長 10 分鐘（`maxRetries` 設為 0 時關閉），讓你取得第一次的結果而不是錯誤。每個 POST 的錯誤
  都會在 `idempotencyKey` 中帶有送出時使用的鍵：要再試一次，請以該鍵重複相同的呼叫，換用新的鍵可能會
  執行並扣費兩次。
  收到 `200` 之後的錯誤也一樣：失敗或中斷的串流，以及無法讀取的回應，都會帶有這個鍵。
  你自己的 `signal` 中止時的原因不帶鍵：若可能重複已中止的呼叫，請傳入
  `idempotencyKey`。
- `timeout` 限制單次嘗試，包含讀取回應主體：回應途中斷線或停滯時，會與完全沒有回應時一樣重試。串流與
  下載在收到標頭之前受它限制，之後則由你的 `signal` 控制，而且一旦開始就不會重試。
- 建立時的 `wait` 若比逾時時間更長，SDK 會自動延長該次呼叫的逾時時間。你自己的 `fetch` 若有自己的逾時，
  請設為 75 秒以上，這是帶 `Prefer: wait` 的呼叫最長所需的時間。

## Webhook

信任每次投遞之前，先以**原始**請求主體驗證它。驗證使用 Web Crypto，因此是 `async` 函式，且在每種
執行環境上都能運作：

```ts
import { verifyWebhook, WebhookVerificationError } from '@vber.ai/sdk';

app.post('/hooks/vber', express.raw({ type: 'application/json' }), async (req, res) => {
  try {
    const event = await verifyWebhook(req.body, req.headers, { secret: process.env.VBER_WEBHOOK_SECRET });
    if (event.type === 'task.succeeded') await deliver(event.data); // the full task snapshot
    res.sendStatus(204);
  } catch (e) {
    if (e instanceof WebhookVerificationError) return res.sendStatus(400);
    throw e;
  }
});
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`；輪替密鑰期間，標頭會為
  每一組有效的密鑰各帶一個 `v1`，`secret` 也可以是陣列。
- 超過 `tolerance` 秒（預設 300）的舊簽章一律拒絕，以防重送攻擊。
- 投遞至少一次且不保證順序：請以 `event.id`（`X-Event-Id` 標頭）去除重複。
- `signWebhook(body, secret, timestamp)` 會產生一個標頭，方便測試你自己的處理程式。

## 金額

金額是美元十進位字串，絕不使用浮點數。金額欄位（`cost`、`cost_estimate`、`balance`、`available`、
`min_charge`、各項限額）恰有四位小數（`"1.3955"`）；目錄的單位價格（`PriceItem.price`）有 4 到 9 位
小數（`"0.2790924"`），且從不逐項取整：一次扣費是各項「數量 × 單位價格」的總和，最後只無條件進位一次
到 $0.0001。以下輔助函式可精確解析這兩種格式：

```ts
import { toNanoUSD, formatUSD } from '@vber.ai/sdk';

const total = tasks.map((t) => toNanoUSD(t.cost ?? '0')).reduce((a, b) => a + b, 0n);
formatUSD(total); // "12.4310"
formatUSD(30n * toNanoUSD('0.2790924')); // "8.3728": 30 s, rounded up once
```

帶有 `increment` 的價格項目依「已開始的單位」計費：數量先向上取整至它的倍數，再套用單價（`output_second` 上的 `"1"`：
每個已開始的秒）。帶有 `output.` 條件的項目按回傳的檔案逐一計費，每個檔案各自取整。這些計算交給 `quote()` 即可。

## 回應中繼資料

API 回傳的每個物件都帶有一個不可列舉的 `_meta`：`requestId`、`cost`（`X-Cost`）、`rateLimit`、
`concurrency`（來自同步生成回應的 `X-Concurrency-*`：`limit` 為該請求所屬名額池的上限，`remaining` 為
此刻還能再發起的請求數——即名額池的剩餘名額，若 API 金鑰自身的並行上限剩下的更少，則為金鑰剩下的名額；
名額池不設上限時不提供）、`idempotencyKey`、`status` 與原始的 `headers`。它永遠不會出現在
`JSON.stringify` 的結果中。
