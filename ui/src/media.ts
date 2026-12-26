// Pictures, video and sound: measuring, shrinking and cleaning before they are sent.

export async function loadImage(src: Blob | string): Promise<HTMLImageElement> {
  const img = new Image();
  const u = typeof src === 'string' ? src : URL.createObjectURL(src);
  img.src = u;
  try {
    await img.decode();
  } finally {
    if (typeof src !== 'string') setTimeout(() => URL.revokeObjectURL(u), 1000);
  }
  return img;
}

function draw(img: CanvasImageSource, w: number, h: number, sx = 0, sy = 0, sw?: number, sh?: number): HTMLCanvasElement {
  const c = document.createElement('canvas');
  c.width = Math.max(1, Math.round(w));
  c.height = Math.max(1, Math.round(h));
  const g = c.getContext('2d')!;
  g.imageSmoothingQuality = 'high';
  if (sw && sh) g.drawImage(img, sx, sy, sw, sh, 0, 0, c.width, c.height);
  else g.drawImage(img, 0, 0, c.width, c.height);
  return c;
}

/** A data URL that fits in max bytes, lowering quality and then size. */
function fit(img: CanvasImageSource, w: number, h: number, max: number, crop?: { x: number; y: number; w: number; h: number }): string {
  for (let scale = 1; scale > 0.2; scale *= 0.8) {
    const c = draw(img, w * scale, h * scale, crop?.x, crop?.y, crop?.w, crop?.h);
    for (const q of [0.92, 0.82, 0.7, 0.55]) {
      const u = c.toDataURL('image/webp', q);
      if (u.length <= max) return u;
    }
  }
  throw new Error('bad_image');
}

const asData = (f: Blob) => new Promise<string>((ok, no) => {
  const r = new FileReader();
  r.onload = () => ok(r.result as string);
  r.onerror = () => no(r.error);
  r.readAsDataURL(f);
});

/** Square crop chosen by the person: x, y are the center from 0 to 1 and zoom starts at 1. */
export interface Crop { x: number; y: number; zoom: number }
export async function toAvatar(file: Blob | string, crop: Crop = { x: 0.5, y: 0.5, zoom: 1 }, size = 256, max = 62 << 10): Promise<string> {
  if (typeof file !== 'string' && file.type === 'image/gif' && file.size * 1.34 + 40 < max) return asData(file); // small animations stay animated
  const img = await loadImage(file);
  const side = Math.min(img.naturalWidth, img.naturalHeight) / crop.zoom;
  const x = Math.min(Math.max(crop.x * img.naturalWidth - side / 2, 0), img.naturalWidth - side);
  const y = Math.min(Math.max(crop.y * img.naturalHeight - side / 2, 0), img.naturalHeight - side);
  return fit(img, size, size, max, { x, y, w: side, h: side });
}
export async function toBanner(file: Blob, max = 94 << 10): Promise<string> {
  const img = await loadImage(file);
  const ratio = 3;
  let w = img.naturalWidth;
  let h = w / ratio;
  if (h > img.naturalHeight) {
    h = img.naturalHeight;
    w = h * ratio;
  }
  return fit(img, 900, 300, max, { x: (img.naturalWidth - w) / 2, y: (img.naturalHeight - h) / 2, w, h });
}
export async function toEmoji(file: Blob, max = 60 << 10): Promise<string> {
  if (file.type === 'image/gif' && file.size * 1.34 + 40 < max) return asData(file);
  const img = await loadImage(file);
  const k = Math.min(1, 128 / Math.max(img.naturalWidth, img.naturalHeight));
  return fit(img, img.naturalWidth * k, img.naturalHeight * k, max);
}

export interface Shape { w?: number; h?: number; dur?: number; thumb?: string }
/** Size, length and a tiny blurred preview, so the place is ready before the file arrives. */
export async function measure(file: Blob): Promise<Shape> {
  try {
    if (/^image\/(png|jpeg|gif|webp|avif|bmp)/.test(file.type)) {
      const img = await loadImage(file);
      return { w: img.naturalWidth, h: img.naturalHeight, thumb: tiny(img, img.naturalWidth, img.naturalHeight) };
    }
    if (/^(video|audio)\//.test(file.type)) {
      const el = document.createElement(file.type.startsWith('video') ? 'video' : 'audio') as HTMLVideoElement;
      const u = URL.createObjectURL(file);
      el.muted = true;
      el.preload = 'auto';
      el.src = u;
      try {
        await event(el, 'loadeddata', 6000);
        const dur = Number.isFinite(el.duration) ? el.duration : undefined;
        if (!el.videoWidth) return { dur };
        el.currentTime = Math.min(1, (dur ?? 0) / 3);
        await event(el, 'seeked', 3000).catch(() => undefined);
        return { w: el.videoWidth, h: el.videoHeight, dur, thumb: tiny(el, el.videoWidth, el.videoHeight) };
      } finally {
        el.removeAttribute('src');
        el.load();
        URL.revokeObjectURL(u);
      }
    }
  } catch { /* shown as a plain file */ }
  return {};
}
function tiny(img: CanvasImageSource, w: number, h: number): string {
  const k = 28 / Math.max(w, h);
  return draw(img, w * k, h * k).toDataURL('image/webp', 0.6);
}
const event = (el: HTMLElement, name: string, ms: number) => new Promise<void>((ok, no) => {
  const timer = setTimeout(() => no(new Error('timeout')), ms);
  el.addEventListener(name, () => { clearTimeout(timer); ok(); }, { once: true });
  el.addEventListener('error', () => { clearTimeout(timer); no(new Error('media')); }, { once: true });
});

/** Photos carry the place, the camera and the date inside. This leaves only the picture. */
export async function withoutTraces(file: File): Promise<File> {
  try {
    if (file.size > 60 << 20) return file;
    if (file.type === 'image/jpeg') return new File([cleanJPEG(new Uint8Array(await file.arrayBuffer()))] as BlobPart[], file.name, { type: file.type });
    if (file.type === 'image/png') return new File(cleanPNG(new Uint8Array(await file.arrayBuffer())) as BlobPart[], file.name, { type: file.type });
  } catch { /* an odd file goes as it is */ }
  return file;
}

export function cleanJPEG(b: Uint8Array): Uint8Array {
  if (b[0] !== 0xff || b[1] !== 0xd8) return b;
  const v = new DataView(b.buffer, b.byteOffset, b.byteLength);
  const keep: Uint8Array[] = [b.subarray(0, 2)];
  let turn = 1;
  let i = 2;
  while (i + 4 <= b.length && b[i] === 0xff) {
    const mark = b[i + 1];
    if (mark === 0xda) break; // the picture itself
    const len = v.getUint16(i + 2) + 2;
    const isExif = mark === 0xe1;
    if (isExif) turn = orientation(b.subarray(i + 4, i + len)) || turn;
    // APP1 is Exif and XMP, APP13 is Photoshop data and COM is free text. Color profiles (APP2) stay.
    if (!isExif && mark !== 0xed && mark !== 0xfe) keep.push(b.subarray(i, i + len));
    i += len;
  }
  if (turn > 1) { // without this some photos would look sideways
    keep.splice(1, 0, new Uint8Array([0xff, 0xe1, 0, 34, 0x45, 0x78, 0x69, 0x66, 0, 0, 0x4d, 0x4d, 0, 0x2a, 0, 0, 0, 8, 0, 1, 1, 0x12, 0, 3, 0, 0, 0, 1, 0, turn, 0, 0, 0, 0, 0, 0]));
  }
  keep.push(b.subarray(i));
  return join(keep);
}
function orientation(x: Uint8Array): number {
  if (String.fromCharCode(...x.subarray(0, 4)) !== 'Exif') return 0;
  const v = new DataView(x.buffer, x.byteOffset + 6, x.byteLength - 6);
  const little = v.getUint16(0) === 0x4949;
  const dir = v.getUint32(4, little);
  for (let n = v.getUint16(dir, little), i = 0; i < n; i++) {
    const at = dir + 2 + i * 12;
    if (v.getUint16(at, little) === 0x0112) {
      const o = v.getUint16(at + 8, little);
      return o >= 1 && o <= 8 ? o : 0;
    }
  }
  return 0;
}
export function cleanPNG(b: Uint8Array): Uint8Array[] {
  const v = new DataView(b.buffer, b.byteOffset, b.byteLength);
  if (v.getUint32(0) !== 0x89504e47) return [b];
  const keep = [b.subarray(0, 8)];
  let i = 8;
  while (i + 12 <= b.length) {
    const len = v.getUint32(i) + 12;
    const type = String.fromCharCode(...b.subarray(i + 4, i + 8));
    if (!['tEXt', 'zTXt', 'iTXt', 'eXIf', 'tIME'].includes(type)) keep.push(b.subarray(i, i + len));
    i += len;
  }
  return keep;
}
function join(parts: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let at = 0;
  for (const p of parts) {
    out.set(p, at);
    at += p.length;
  }
  return out;
}

export const pickFiles = (accept = '', many = true) => new Promise<File[]>((done) => {
  const el = document.createElement('input');
  el.type = 'file';
  el.accept = accept;
  el.multiple = many;
  el.onchange = () => done([...(el.files ?? [])]);
  el.oncancel = () => done([]);
  el.click();
});

// Voice notes

export interface Clip { blob: Blob; dur: number; wave: string }
export const waveBars = 48;
const digits = '0123456789abcdefghijklmnopqrstuvwxyz';
export const packWave = (levels: number[]): string => {
  const out: number[] = [];
  for (let i = 0; i < waveBars; i++) {
    const a = Math.floor((i * levels.length) / waveBars);
    const b = Math.max(a + 1, Math.floor(((i + 1) * levels.length) / waveBars));
    out.push(Math.max(0, ...levels.slice(a, b)));
  }
  const top = Math.max(0.05, ...out);
  return out.map((x) => digits[Math.round((x / top) * 35)]).join('');
};
export const unpackWave = (s = ''): number[] => (s ? [...s].map((c) => Math.max(0.08, digits.indexOf(c) / 35)) : Array.from({ length: waveBars }, () => 0.2));

export class Recorder {
  level = 0;
  started = 0;
  private levels: number[] = [];
  private parts: Blob[] = [];
  private rec!: MediaRecorder;
  private stream!: MediaStream;
  private ctx!: AudioContext;
  private timer = 0;

  static async open(device: string, tick: () => void): Promise<Recorder> {
    const r = new Recorder();
    r.stream = await navigator.mediaDevices.getUserMedia({ audio: { deviceId: device ? { ideal: device } : undefined, noiseSuppression: true, echoCancellation: false, autoGainControl: true } });
    r.ctx = new AudioContext();
    const an = r.ctx.createAnalyser();
    an.fftSize = 1024;
    r.ctx.createMediaStreamSource(r.stream).connect(an);
    const buf = new Float32Array(an.fftSize);
    r.rec = new MediaRecorder(r.stream, { mimeType: 'audio/webm;codecs=opus', audioBitsPerSecond: 40000 });
    r.rec.ondataavailable = (e) => e.data.size && r.parts.push(e.data);
    r.rec.start(1000);
    r.started = Date.now();
    r.timer = window.setInterval(() => {
      an.getFloatTimeDomainData(buf);
      r.level = Math.min(1, Math.sqrt(buf.reduce((n, x) => n + x * x, 0) / buf.length) * 4);
      r.levels.push(r.level);
      tick();
    }, 60);
    return r;
  }
  recent = (n: number) => this.levels.slice(-n);
  private close(): void {
    clearInterval(this.timer);
    this.stream.getTracks().forEach((t) => t.stop());
    void this.ctx.close();
  }
  cancel(): void {
    this.rec.ondataavailable = null;
    if (this.rec.state !== 'inactive') this.rec.stop();
    this.close();
  }
  finish(): Promise<Clip> {
    const dur = (Date.now() - this.started) / 1000;
    return new Promise((done) => {
      this.rec.onstop = () => {
        this.close();
        done({ blob: new Blob(this.parts, { type: 'audio/webm' }), dur, wave: packWave(this.levels) });
      };
      this.rec.stop();
    });
  }
}

const asBlob = (c: HTMLCanvasElement, q: number) => new Promise<Blob>((ok, no) => c.toBlob((b) => (b ? ok(b) : no(new Error('bad_image'))), 'image/webp', q));
/** A sticker: up to 320 pixels, without the empty edges. What moves stays as it is. */
export async function toSticker(file: File, max = 700 << 10): Promise<{ blob: Blob; w: number; h: number }> {
  const img = await loadImage(file);
  const w = img.naturalWidth;
  const h = img.naturalHeight;
  if (file.type === 'image/gif' || (file.type === 'image/webp' && (await moves(file)))) {
    if (file.size > max) throw new Error('file_too_large');
    return { blob: file, w, h };
  }
  for (let size = 320; size >= 120; size *= 0.75) {
    const k = Math.min(1, size / Math.max(w, h));
    const c = draw(img, w * k, h * k);
    for (const q of [0.92, 0.75]) {
      const blob = await asBlob(c, q);
      if (blob.size <= max) return { blob, w: c.width, h: c.height };
    }
  }
  throw new Error('bad_image');
}
const moves = async (f: Blob) => { const b = new Uint8Array(await f.slice(0, 64).arrayBuffer()); return String.fromCharCode(...b).includes('ANIM'); };

/** A short sound, at most eight seconds, as plain audio: whatever else the file carried stays out. */
export const soundLength = 8;
export async function toSound(file: Blob): Promise<{ blob: Blob; dur: number }> {
  const rate = 32000;
  const probe = new OfflineAudioContext(1, 1, rate);
  let a: AudioBuffer;
  try { a = await probe.decodeAudioData(await file.arrayBuffer()); } catch { throw new Error('bad_sound'); }
  const n = Math.min(a.length, soundLength * rate);
  if (n < rate / 50) throw new Error('bad_sound');
  const ch = Array.from({ length: a.numberOfChannels }, (_, i) => a.getChannelData(i));
  const mix = new Float32Array(n);
  let peak = 0;
  for (let i = 0; i < n; i++) {
    for (const c of ch) mix[i] += c[i] / ch.length;
    peak = Math.max(peak, Math.abs(mix[i]));
  }
  const gain = peak > 0.01 ? Math.min(4, 0.89 / peak) : 1;
  const tail = a.length > n ? rate / 4 : 0; // cut sounds end softly
  const out = new DataView(new ArrayBuffer(44 + n * 2));
  const text = (at: number, s: string) => [...s].forEach((x, i) => out.setUint8(at + i, x.charCodeAt(0)));
  text(0, 'RIFF'); out.setUint32(4, 36 + n * 2, true); text(8, 'WAVEfmt ');
  out.setUint32(16, 16, true); out.setUint16(20, 1, true); out.setUint16(22, 1, true); out.setUint32(24, rate, true); out.setUint32(28, rate * 2, true); out.setUint16(32, 2, true); out.setUint16(34, 16, true);
  text(36, 'data'); out.setUint32(40, n * 2, true);
  for (let i = 0; i < n; i++) out.setInt16(44 + i * 2, Math.max(-1, Math.min(1, mix[i] * gain * (n - i < tail ? (n - i) / tail : 1))) * 32767, true);
  return { blob: new Blob([out], { type: 'audio/wav' }), dur: n / rate };
}
