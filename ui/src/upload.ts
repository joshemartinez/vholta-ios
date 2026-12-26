import { signal, type Signal } from '@preact/signals';
import { uploadFile } from './api';
import { t, why } from './i18n';
import { measure, withoutTraces, type Shape } from './media';
import type { FileInfo } from './types';
import { toast } from './ui/kit';

/** A file next to the text, not sent yet. It is encrypted and stored while the person writes. */
export interface Pending { id: number; name: string; type: string; size: number; preview?: string; spoil: boolean; p: number; error?: string; shape: Shape; info?: FileInfo; job: Promise<void>; stop: AbortController }

const trays = new Map<string, Signal<Pending[]>>();
export function trayOf(room: string): Signal<Pending[]> {
  let s = trays.get(room);
  if (!s) trays.set(room, (s = signal<Pending[]>([])));
  return s;
}
let next = 1;
const limit = 2 * 1024 ** 3;

export function addFiles(room: string, files: File[]): void {
  const tray = trayOf(room);
  for (const f of files) {
    if (tray.peek().length >= 10) return toast(t('file.tooMany'), 'bad');
    if (f.size > limit) { toast(t('err.file_too_big'), 'bad'); continue; }
    if (!f.size) { toast(t('err.empty_file'), 'bad'); continue; }
    const id = next++;
    const type = f.type || guess(f.name);
    const change = (p: Partial<Pending>) => (tray.value = tray.peek().map((x) => (x.id === id ? { ...x, ...p } : x)));
    const stop = new AbortController();
    const name = f.name || (type.startsWith('image/') ? 'image.' + type.slice(6) : 'file');
    const job = (async () => {
      try {
        const clean = await withoutTraces(f);
        const [shape, info] = await Promise.all([measure(f), uploadFile(clean, name, type, (p) => change({ p }), stop.signal)]);
        change({ shape, info, p: 1 });
      } catch (e) {
        if (!stop.signal.aborted) change({ error: why(e) });
      }
    })();
    tray.value = [...tray.peek(), { id, name, type, size: f.size, preview: /^image\//.test(type) ? URL.createObjectURL(f) : undefined, spoil: false, p: 0, shape: {}, job, stop }];
  }
}
export function dropPending(room: string, id: number): void {
  const tray = trayOf(room);
  const x = tray.peek().find((y) => y.id === id);
  x?.stop.abort();
  if (x?.preview) URL.revokeObjectURL(x.preview);
  tray.value = tray.peek().filter((y) => y.id !== id);
}
export function spoilPending(room: string, id: number): void {
  const tray = trayOf(room);
  tray.value = tray.peek().map((x) => (x.id === id ? { ...x, spoil: !x.spoil } : x));
}
/** Waits for the files to be ready and empties the tray. */
export async function takeFiles(room: string): Promise<FileInfo[]> {
  const tray = trayOf(room);
  await Promise.all(tray.peek().map((x) => x.job));
  const list = tray.peek();
  const bad = list.find((x) => x.error || !x.info);
  if (bad) throw new Error('upload_failed');
  tray.value = [];
  list.forEach((x) => x.preview && URL.revokeObjectURL(x.preview));
  return list.map((x) => ({ ...x.info!, ...x.shape, spoil: x.spoil || undefined }));
}

const byExt: Record<string, string> = {
  mp4: 'video/mp4', webm: 'video/webm', mov: 'video/quicktime', mp3: 'audio/mpeg', ogg: 'audio/ogg', wav: 'audio/wav', flac: 'audio/flac', m4a: 'audio/mp4', opus: 'audio/ogg',
  png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp', txt: 'text/plain', md: 'text/markdown', zip: 'application/zip', pdf: 'application/pdf',
};
const guess = (name: string) => byExt[name.split('.').pop()?.toLowerCase() ?? ''] ?? 'application/octet-stream';
