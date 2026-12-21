import type { RequestOptions } from '../core/http.js';
import type { Modality, ModelDetail, ModelList, WithMeta } from '../types.js';
import { APIResource, enc } from './core.js';

export type Locale = 'en' | 'zh-TW';

export interface ModelListParams {
  modality?: Modality;
  /** e.g. `image-to-video`. */
  task_type?: string;
  locale?: Locale;
}

/** The model catalogue with parameter schemas and prices (the prices of your account with a key). */
export class Models extends APIResource {
  list(params: ModelListParams = {}, opts?: RequestOptions): Promise<WithMeta<ModelList>> {
    return this.http.json({ method: 'GET', path: '/v1/models', query: { ...params } }, opts);
  }

  retrieve(id: string, params: { locale?: Locale } = {}, opts?: RequestOptions): Promise<WithMeta<ModelDetail>> {
    return this.http.json({ method: 'GET', path: `/v1/models/${enc(id)}`, query: { ...params } }, opts);
  }
}
