/** Binary input accepted wherever the API takes a file. */
export type Uploadable = Blob | Uint8Array | ArrayBuffer;

export function isUploadable(v: unknown): v is Uploadable {
  return (
    (typeof Blob !== 'undefined' && v instanceof Blob) || v instanceof Uint8Array || v instanceof ArrayBuffer
  );
}

export function toBlob(data: Uploadable, contentType?: string): Blob {
  if (typeof Blob !== 'undefined' && data instanceof Blob) {
    return contentType && !data.type ? new Blob([data], { type: contentType }) : data;
  }
  return new Blob([data as BlobPart], contentType ? { type: contentType } : undefined);
}

/** Appends `value` to a multipart form: files as parts, objects as JSON text, scalars as strings. */
export function appendField(form: FormData, name: string, value: unknown, filename?: string): void {
  if (value === undefined || value === null) return;
  if (isUploadable(value)) {
    const blob = toBlob(value);
    form.append(name, blob, filename ?? ((value as { name?: string }).name || 'file'));
  } else if (typeof value === 'object') {
    form.append(name, JSON.stringify(value));
  } else {
    form.append(name, String(value));
  }
}
