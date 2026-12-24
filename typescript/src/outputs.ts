/** The result files of a task, read from its `output`: what each one is and the name to save it under. */
import type { Task } from './types.js';

/** One result file of a task (`client.tasks.outputFiles(task)`). */
export interface OutputFile {
  url: string;
  /** `image`, `video`, `audio` or `3d`; `null` when nothing says. */
  type: string | null;
  /**
   * What the file is beside the result (`texture`, `material`, `layer`, `preview` …); `null` for the
   * result itself. New roles can appear.
   */
  role: string | null;
  /** The file extension without the dot (`glb`, `png` …); `null` when nothing says. */
  format: string | null;
  /** Which one: of a texture `base_color`, of an animation its name. */
  name: string | null;
  /** Its place among files of its kind, from 0. */
  index: number | null;
  /**
   * The MIME type of its bytes. It can differ from the extension: a texture keeps the name its model
   * refers to, whatever kind of image it holds.
   */
  contentType: string | null;
  /** Its size in bytes. */
  size: number | null;
  /**
   * The name to save it under, unique within the task and safe on every system. Files that refer to
   * each other by name (an OBJ, its MTL, the textures) keep the names the API gives them.
   */
  filename: string;
}

/** A result file on disk (`saveAll` of `@vber.ai/sdk/node`). */
export interface SavedFile {
  file: OutputFile;
  path: string;
  bytes: number;
  /** It was there already, complete, from an earlier call: nothing was downloaded. */
  skipped: boolean;
}

type Json = Record<string, unknown>;

const MAIN = ['model_url', 'model_urls', 'video_url', 'video_urls'];
const STILL = /thumbnail|last_frame|preview|cover/;
const KINDS: [string, RegExp][] = [
  ['image', /thumbnail|frame|preview|cover|image/],
  ['video', /video/],
  ['audio', /audio/],
  ['3d', /model/],
];

/** Extension → MIME type of the files the API takes and returns. */
export const MEDIA_TYPES: Record<string, string> = {
  png: 'image/png',
  jpg: 'image/jpeg',
  jpeg: 'image/jpeg',
  webp: 'image/webp',
  gif: 'image/gif',
  avif: 'image/avif',
  svg: 'image/svg+xml',
  mp4: 'video/mp4',
  mov: 'video/quicktime',
  webm: 'video/webm',
  mp3: 'audio/mpeg',
  wav: 'audio/wav',
  m4a: 'audio/mp4',
  ogg: 'audio/ogg',
  flac: 'audio/flac',
  aac: 'audio/aac',
  glb: 'model/gltf-binary',
  gltf: 'model/gltf+json',
  fbx: 'model/fbx',
  obj: 'model/obj',
  mtl: 'model/mtl',
  stl: 'model/stl',
  usdz: 'model/vnd.usdz+zip',
  '3mf': 'model/3mf',
  ply: 'model/ply',
  splat: 'model/splat',
  blend: 'application/x-blender',
  zip: 'application/zip',
  json: 'application/json',
  pdf: 'application/pdf',
  txt: 'text/plain',
  md: 'text/markdown',
  csv: 'text/csv',
  docx: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
  pptx: 'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  xlsx: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
};

/** `.glb` for `model/gltf-binary`; `''` for a type that names no format. */
export function extensionOfType(contentType: string | undefined): string {
  const type = contentType?.split(';')[0]!.trim().toLowerCase();
  const ext = Object.keys(MEDIA_TYPES).find((e) => MEDIA_TYPES[e] === type);
  return ext ? `.${ext}` : '';
}

const isObject = (v: unknown): v is Json => typeof v === 'object' && v !== null && !Array.isArray(v);
const isURL = (v: unknown): v is string => typeof v === 'string' && /^https?:\/\//i.test(v);
const count = (v: unknown): number | null => (Number.isInteger(v) && (v as number) >= 0 ? (v as number) : null);
const text = (v: unknown): string | null => (typeof v === 'string' && v ? v : null);

function extension(v: unknown): string | null {
  return typeof v === 'string' && /^[a-z0-9]{1,10}$/i.test(v) ? v.toLowerCase() : null;
}

function urlExtension(url: string): string | null {
  const last = url.replace(/[?#].*$/s, '').replace(/^.*\//s, '');
  return last.includes('.') ? extension(last.slice(last.lastIndexOf('.') + 1)) : null;
}

// The main artefact first, then the list of every file, the stills last.
function byRank(a: string, b: string): number {
  const rank = (k: string) => (MAIN.includes(k) ? MAIN.indexOf(k) : k === 'outputs' ? 20 : STILL.test(k) ? 30 : 10);
  return rank(a) - rank(b) || (a < b ? -1 : 1);
}

/**
 * A name the server gave, as one harmless file name: no folder, no hidden file, no device name.
 * Everything else stays: other files of the result refer to this one by exactly this name.
 */
function safe(name: string): string {
  const s = name
    .replace(/^.*[/\\]/s, '')
    .replace(/[\p{Cc}\p{Cf}\uFFFD<>:"|?*]/gu, '_')
    .slice(-240)
    .replace(/^[.\- ]+/, '')
    .replace(/[. ]+$/, '');
  return /^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)/i.test(s) ? `_${s}` : s;
}

const slug = (v: string): string => v.replace(/[^A-Za-z0-9]+/g, '-').slice(0, 60).replace(/^-+|-+$/g, '');

function unique(name: string, taken: Set<string>): string {
  const dot = name.lastIndexOf('.');
  const [stem, ext] = dot > 0 ? [name.slice(0, dot), name.slice(dot)] : [name, ''];
  let out = name;
  // Compared as a file system that ignores case does.
  for (let n = 2; taken.has(out.toLowerCase()); n++) out = `${stem}-${n}${ext}`;
  taken.add(out.toLowerCase());
  return out;
}

/**
 * Every result file of a task's `output`, each once, with what it is and the `filename` to save it
 * under: the main artefact first. Their URLs point to the platform CDN and stop working at
 * `task.expires_at` at the latest; reading the task again gives a fresh link to an account whose
 * links are signed.
 */
export function outputFiles(task: { output?: Task['output'] }): OutputFile[] {
  const root: Json = isObject(task.output) ? task.output : {};
  const listed = new Map<string, Json>();
  for (const entry of Array.isArray(root.outputs) ? root.outputs : []) {
    if (isObject(entry) && isURL(entry.url) && !listed.has(entry.url)) listed.set(entry.url, entry);
  }
  const formats = new Map(isObject(root.model_urls) ? Object.entries(root.model_urls).map(([format, url]) => [url, format]) : []);

  const found = new Map<string, Json>();
  const walk = (v: unknown, member: string): void => {
    if (isURL(v)) {
      if (found.has(v)) return;
      const info: Json = listed.get(v) ?? {
        type: KINDS.find(([, pattern]) => pattern.test(member))?.[0],
        role: ['last_frame', 'thumbnail'].find((role) => member.includes(role)),
      };
      found.set(v, { ...info, format: info.format || formats.get(v) });
    } else if (Array.isArray(v)) v.forEach((x) => walk(x, member));
    else if (isObject(v)) {
      const keys = Object.keys(v).filter((k) => k !== 'text' && k !== 'description');
      for (const k of keys.sort(byRank)) walk(v[k], member || k);
    }
  };
  walk(root, '');

  const taken = new Set<string>();
  const names = new Map<string, string>();
  // The names the API gives come first: the files that use them refer to each other.
  for (const [url, info] of found) {
    const given = typeof info.filename === 'string' ? safe(info.filename) : '';
    if (given) names.set(url, unique(given, taken));
  }
  return [...found].map(([url, info]) => {
    const [type, role, name] = [text(info.type), text(info.role), text(info.name)];
    const [index, contentType, size] = [count(info.index), text(info.content_type), count(info.size)];
    const format = extension(info.format) ?? urlExtension(url) ?? (extensionOfType(contentType ?? '').slice(1) || null);
    let filename = names.get(url);
    if (!filename) {
      const stem = slug(role ?? (type === '3d' ? 'model' : (type ?? ''))) || 'file';
      const parts = [stem, slug(name ?? ''), index === null ? '' : String(index + 1)];
      filename = unique(parts.filter(Boolean).join('-') + (format ? `.${format}` : ''), taken);
    }
    return { url, type, role, format, name, index, contentType, size, filename };
  });
}

/** The URL of every file of `outputFiles(task)`, in the same order. */
export function outputUrls(task: { output?: Task['output'] }): string[] {
  return outputFiles(task).map((f) => f.url);
}
