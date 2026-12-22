import { HttpCore } from './core/http.js';
import { isBrowser, readEnv } from './core/runtime.js';
import { VberError } from './errors.js';
import { Chat, Embeddings, Messages, Responses } from './resources/chat.js';
import { AccountResource, Files } from './resources/files.js';
import { Audio, Images } from './resources/media.js';
import { Models } from './resources/models.js';
import { Tasks } from './resources/tasks.js';
import { Videos } from './resources/videos.js';
import { VERSION } from './version.js';
import { Webhooks } from './webhooks.js';

export const DEFAULT_BASE_URL = 'https://api.vber.ai';

export interface ClientOptions {
  /**
   * API key (`sk-vb-…`). Default: `VBER_API_KEY`. Pass `null` explicitly to call the public
   * catalogue (`models`) anonymously.
   */
  apiKey?: string | null;
  /** API origin, with or without `/v1`. Default: `VBER_BASE_URL`, then the production API. */
  baseURL?: string;
  /** Milliseconds to wait for one attempt (default 600 000 = 10 min). */
  timeout?: number;
  /**
   * Automatic retries (default 2) after connection errors, timeouts, 429 and 503; 0 also turns
   * off the wait, up to 10 minutes, for a request answered 409 `request_in_progress`.
   */
  maxRetries?: number;
  /**
   * Longest `Retry-After` the client waits out by itself, in ms (default 60 000). A longer one
   * (e.g. a full task queue) is thrown at once as `RateLimitError` with `retryAfter`.
   */
  maxRetryDelay?: number;
  /** Headers sent with every API request (never to result-file downloads). */
  defaultHeaders?: Record<string, string>;
  /** A custom `fetch` (proxies, instrumentation, tests). */
  fetch?: typeof fetch;
  /** Webhook signing secret(s) for `client.webhooks.verify`. Default: `VBER_WEBHOOK_SECRET`. */
  webhookSecret?: string | string[];
  /**
   * Allow running in a web page. Off by default: a key in browser code is readable by every
   * visitor. Call the API from your server instead.
   */
  dangerouslyAllowBrowser?: boolean;
}

/** The vber.ai API client. */
export class Vber {
  static readonly VERSION = VERSION;

  readonly models: Models;
  readonly chat: Chat;
  readonly embeddings: Embeddings;
  readonly images: Images;
  readonly audio: Audio;
  readonly tasks: Tasks;
  readonly videos: Videos;
  readonly files: Files;
  readonly account: AccountResource;
  readonly messages: Messages;
  readonly responses: Responses;
  readonly webhooks: Webhooks;
  /** The resolved API origin (without `/v1`). */
  readonly baseURL: string;

  private readonly http: HttpCore;

  constructor(options: ClientOptions = {}) {
    if (isBrowser() && !options.dangerouslyAllowBrowser) {
      throw new VberError(
        'vber.ai refuses to run in a browser: the API key would be visible to every visitor. ' +
          'Call the API from your server, or set dangerouslyAllowBrowser: true if you understand the risk.',
      );
    }
    const apiKey = options.apiKey === null ? null : (options.apiKey ?? readEnv('VBER_API_KEY'));
    if (apiKey === undefined || apiKey === '') {
      throw new VberError(
        'Missing API key: pass { apiKey } or set VBER_API_KEY (pass apiKey: null for anonymous catalogue calls).',
      );
    }
    this.baseURL = normalizeBaseURL(options.baseURL ?? readEnv('VBER_BASE_URL') ?? DEFAULT_BASE_URL);
    const fetchImpl = options.fetch ?? (globalThis.fetch?.bind(globalThis) as typeof fetch | undefined);
    if (!fetchImpl) throw new VberError('no global fetch: use Node 18+ or pass { fetch }');
    this.http = new HttpCore({
      apiKey,
      baseURL: this.baseURL,
      timeout: options.timeout ?? 600_000,
      maxRetries: options.maxRetries ?? 2,
      maxRetryDelay: options.maxRetryDelay ?? 60_000,
      defaultHeaders: options.defaultHeaders ?? {},
      fetch: fetchImpl,
    });
    this.models = new Models(this.http);
    this.chat = new Chat(this.http);
    this.embeddings = new Embeddings(this.http);
    this.images = new Images(this.http);
    this.audio = new Audio(this.http);
    this.tasks = new Tasks(this.http);
    this.videos = new Videos(this.http);
    this.files = new Files(this.http);
    this.account = new AccountResource(this.http);
    this.messages = new Messages(this.http);
    this.responses = new Responses(this.http);
    this.webhooks = new Webhooks(options.webhookSecret ?? readEnv('VBER_WEBHOOK_SECRET'));
  }
}

export function normalizeBaseURL(url: string): string {
  const u = url.trim().replace(/\/+$/, '').replace(/\/v1$/, '');
  try {
    const parsed = new URL(u);
    if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') throw new Error();
  } catch {
    throw new VberError(`invalid baseURL: ${url}`);
  }
  return u;
}
