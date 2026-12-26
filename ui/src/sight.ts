import { api, waiting } from './api';
import { canRead, canWrite, picturesOf, screen } from './tracks';

// Video of the calls that go through someone in the middle: we compress it here, the app seals it and
// whoever is in the middle only passes it on.

export const toB64 = (b: Uint8Array) => {
  let s = '';
  for (let i = 0; i < b.length; i += 8192) s += String.fromCharCode(...b.subarray(i, i + 8192));
  return btoa(s);
};
export const fromB64 = (s: string) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));

export type Kind = 'cam' | 'screen';
export const streamOf = { cam: 2, screen: 3 } as const;
const codecs = ['', 'vp8', 'vp09.00.51.08'];
/** How big and how smooth the picture is with so many bits a second. */
const steps: Record<Kind, [number, number, number][]> = {
  cam: [[0, 320, 10], [140_000, 480, 15], [330_000, 640, 24], [900_000, 960, 30]],
  screen: [[0, 960, 4], [350_000, 1280, 8], [900_000, 1920, 15], [2_600_000, 1920, 30]],
};
const limits: Record<Kind, [number, number, number]> = { cam: [70_000, 550_000, 1_500_000], screen: [150_000, 1_400_000, 4_000_000] };

export const canSee = 'VideoDecoder' in window && canWrite;
export const canShow = 'VideoEncoder' in window && canRead;

/** Our camera or screen on its way to the others. */
export class Feed {
  private enc: VideoEncoder | null = null;
  private track: MediaStreamTrack;
  private stop = false;
  private wantKey = true;
  private keyAt = 0;
  private shape = '';
  private codec: number;
  private due = 0;
  private rate: number;
  private fine = 0;
  private cutAt = 0;
  wanted = false;

  constructor(readonly kind: Kind, readonly stream: MediaStream) {
    this.track = stream.getVideoTracks()[0].clone();
    this.codec = kind === 'cam' ? 1 : 2;
    this.rate = limits[kind][1];
    void this.run();
  }
  private async run(): Promise<void> {
    if (this.kind === 'screen' && !(await VideoEncoder.isConfigSupported(this.config(1920, 1080, 15)).then((x) => x.supported, () => false))) this.codec = 1;
    const read = picturesOf(this.track);
    while (!this.stop) {
      const { value, done } = await read.read();
      if (done || !value) break;
      try { this.frame(value); } catch (e) { console.warn('video', e); this.reset(); } finally { value.close(); }
    }
    await read.cancel().catch(() => undefined);
  }
  private config = (width: number, height: number, framerate: number): VideoEncoderConfig =>
    ({ codec: codecs[this.codec], width, height, framerate, bitrate: this.rate, bitrateMode: 'variable', latencyMode: 'realtime' });

  private frame(f: VideoFrame): void {
    if (!this.wanted) return;
    const [, most, fps] = steps[this.kind].filter((x) => x[0] <= this.rate).at(-1)!;
    const now = performance.now();
    if (now < this.due - 5 && !this.wantKey) return;
    if ((this.enc?.encodeQueueSize ?? 0) > 1 || waiting(streamOf[this.kind]) > 2) return;
    this.due = Math.max(this.due + 1000 / fps, now);
    const long = Math.max(f.displayWidth, f.displayHeight);
    const k = Math.min(1, most / long);
    const w = Math.max(2, Math.round((f.displayWidth * k) / 2) * 2), h = Math.max(2, Math.round((f.displayHeight * k) / 2) * 2);
    const shape = `${w} ${h} ${fps} ${this.rate}`;
    if (!this.enc || this.enc.state === 'closed') {
      this.enc = new VideoEncoder({ output: (c) => this.out(c), error: (e) => { console.warn('video encoder', e); this.reset(); } });
      this.shape = '';
    }
    if (shape !== this.shape) {
      this.enc.configure(this.config(w, h, fps));
      this.shape = shape;
    }
    const key = this.wantKey && now - this.keyAt > 500;
    if (key) { this.wantKey = false; this.keyAt = now; }
    this.enc.encode(f, { keyFrame: key });
  }
  private out(c: EncodedVideoChunk): void {
    if (this.stop) return;
    const b = new Uint8Array(5 + c.byteLength);
    b[0] = this.codec;
    new DataView(b.buffer).setUint32(1, Math.round(performance.now()) >>> 0);
    c.copyTo(b.subarray(5));
    void api.sendMedia(streamOf[this.kind], c.type === 'key', toB64(b));
  }
  private reset(): void {
    if (this.enc && this.enc.state !== 'closed') this.enc.close();
    this.enc = null;
    this.wantKey = true;
  }
  /** Someone needs a whole picture. */
  key(late = false): void {
    this.wantKey = true;
    if (late) this.slower();
  }
  private slower(): void {
    const now = performance.now();
    this.fine = 0;
    if (now - this.cutAt < 1000) return;
    this.cutAt = now;
    this.rate = Math.max(limits[this.kind][0], Math.round(this.rate * 0.7));
  }
  /** Once a second: whether anybody looks, how much got lost and how late things go out. */
  news(wanted: boolean, lost: number, lag: number): void {
    if (wanted && !this.wanted) this.wantKey = true;
    this.wanted = wanted;
    if (!wanted) return;
    if (lost > 0 || lag > 450) this.slower();
    else if (++this.fine >= 5) {
      this.fine = 2;
      this.rate = Math.min(limits[this.kind][2], Math.round(this.rate * 1.15));
    }
  }
  get speed(): number { return this.rate; }
  close(): void {
    this.stop = true;
    this.track.stop();
    this.reset();
  }
}

/** The camera or the screen of someone else, back into a picture. */
export class View {
  private dec: VideoDecoder | null = null;
  private codec = 0;
  private broken = true;
  private soft = false; // the graphics card gave up, which happens when it has too much to do
  private askedAt = 0;
  private base = NaN;
  private screen = screen();
  private waiting = new Set<VideoFrame>();
  private dead = false;
  private shown = false;
  readonly stream: MediaStream;

  constructor(private user: string, private kind: Kind, private delay: () => number, private ready: () => void) {
    this.stream = new MediaStream([this.screen.track]);
  }
  take(key: boolean, data: string): void {
    const b = fromB64(data);
    if (b.length < 6 || this.dead || !codecs[b[0]]) return;
    if (!this.dec || this.dec.state === 'closed' || this.codec !== b[0]) {
      if (!key) return this.ask();
      this.codec = b[0];
      if (this.dec && this.dec.state !== 'closed') this.dec.close();
      this.dec = new VideoDecoder({ output: (f) => this.show(f), error: (e) => { console.warn('video decoder', this.kind, this.soft ? 'software' : 'any', e.message); this.broken = this.soft = true; this.ask(); } });
      this.dec.configure({ codec: codecs[this.codec], optimizeForLatency: true, ...(this.soft ? { hardwareAcceleration: 'prefer-software' as const } : {}) });
    }
    if (key) this.broken = false;
    if (this.broken) return this.ask();
    if (this.dec.decodeQueueSize > 12) { // this computer cannot keep up
      this.broken = true;
      return this.ask();
    }
    const at = new DataView(b.buffer).getUint32(1);
    this.dec.decode(new EncodedVideoChunk({ type: key ? 'key' : 'delta', timestamp: at * 1000, data: b.subarray(5) }));
  }
  private ask(): void {
    const now = performance.now();
    if (now - this.askedAt < 1200) return;
    this.askedAt = now;
    void api.askPicture(this.user, streamOf[this.kind]);
  }
  /** Each picture waits as long as the sound does, so that lips and voice go together. */
  private show(f: VideoFrame): void {
    const now = performance.now(), at = f.timestamp / 1000;
    if (this.dead || this.waiting.size > 12) return f.close();
    const early = now - at;
    if (!(Math.abs(early - this.base) < 1500)) this.base = early; // the first one, or a long gap
    this.base = Math.min(early, this.base + 0.05);
    const wait = Math.min(700, Math.max(0, this.base + at + this.delay() * 1000 - now));
    this.waiting.add(f);
    window.setTimeout(() => {
      this.waiting.delete(f);
      if (this.dead) return f.close();
      void this.screen.show(f);
      if (!this.shown) { this.shown = true; this.ready(); }
    }, wait);
  }
  get live(): boolean { return this.shown; }
  close(): void {
    this.dead = true;
    this.waiting.forEach((f) => f.close());
    this.waiting.clear();
    if (this.dec && this.dec.state !== 'closed') this.dec.close();
    this.screen.track.stop();
  }
}
