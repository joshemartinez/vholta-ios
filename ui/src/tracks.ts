// Chrome gives and takes the pictures and the sound of a track as a stream of pieces. Safari does not do
// it in the page, so there we read them from a player and paint them on a canvas.

export interface Reader<T> { read(): Promise<{ value?: T; done: boolean }>; cancel(): Promise<unknown> }

const Processor = (window as any).MediaStreamTrackProcessor;
const Generator = (window as any).MediaStreamTrackGenerator;
const paint = 'captureStream' in HTMLCanvasElement.prototype;

export const canRead = !!Processor || 'VideoFrame' in window;
export const canWrite = !!Generator || paint;

export function picturesOf(track: MediaStreamTrack): Reader<VideoFrame> {
  if (Processor) return new Processor({ track, maxBufferSize: 2 }).readable.getReader();
  const v = document.createElement('video');
  v.muted = v.playsInline = true;
  v.srcObject = new MediaStream([track]);
  void v.play().catch(() => undefined);
  let over = false, last = -1;
  return {
    async read() {
      for (;;) {
        await new Promise<void>((ok) => {
          const n = window.setTimeout(ok, 200); // it may be too busy to tell, or have nothing new
          v.requestVideoFrameCallback?.(() => { clearTimeout(n); ok(); });
        });
        if (over || track.readyState === 'ended') return { done: true };
        if (v.readyState < 2 || !v.videoWidth || v.currentTime === last) continue;
        last = v.currentTime;
        return { value: new VideoFrame(v, { timestamp: Math.round(performance.now() * 1000) }), done: false };
      }
    },
    async cancel() { over = true; v.srcObject = null; },
  };
}

/** Somewhere to put pictures that comes out as a track. Each picture is closed once it is shown. */
export function screen(): { track: MediaStreamTrack; show(f: VideoFrame): Promise<void> } {
  if (Generator) {
    const g = new Generator({ kind: 'video' });
    const w = g.writable.getWriter() as WritableStreamDefaultWriter<VideoFrame>;
    return { track: g, show: (f) => w.write(f).catch(() => f.close()) };
  }
  const c = document.createElement('canvas');
  const x = c.getContext('2d', { alpha: false })!; // before the stream: a canvas without a context has none
  const track = c.captureStream().getVideoTracks()[0];
  return {
    track,
    async show(f) {
      if (c.width !== f.displayWidth || c.height !== f.displayHeight) { c.width = f.displayWidth; c.height = f.displayHeight; }
      x.drawImage(f, 0, 0);
      f.close();
    },
  };
}

/** The sound of a track, in small pieces. */
export function soundOf(track: MediaStreamTrack, ctx: AudioContext, channels: number): Reader<AudioData> {
  if (Processor) return new Processor({ track }).readable.getReader();
  const from = ctx.createMediaStreamSource(new MediaStream([track]));
  const queue: AudioData[] = [];
  let over = false, wake = () => {}, tap: AudioWorkletNode | undefined, at = 0;
  void ctx.audioWorklet.addModule(new URL('./tap.js', document.baseURI).href).then(() => {
    if (over) return;
    tap = new AudioWorkletNode(ctx, 'tap', { numberOfInputs: 1, numberOfOutputs: 0, channelCount: channels, channelCountMode: 'explicit' });
    tap.port.onmessage = (e: MessageEvent<Float32Array<ArrayBuffer>>) => {
      const numberOfFrames = e.data.length / channels;
      queue.push(new AudioData({ format: 'f32-planar', sampleRate: ctx.sampleRate, numberOfFrames, numberOfChannels: channels, timestamp: Math.round((at / ctx.sampleRate) * 1e6), data: e.data }));
      at += numberOfFrames;
      if (queue.length > 50) queue.shift()!.close();
      wake();
    };
    from.connect(tap);
  }, (e) => console.warn('tap', e));
  return {
    async read() {
      while (!queue.length && !over) await new Promise<void>((ok) => { wake = ok; });
      return over ? { done: true } : { value: queue.shift()!, done: false };
    },
    async cancel() {
      over = true;
      wake();
      from.disconnect();
      tap?.disconnect();
      queue.splice(0).forEach((d) => d.close());
    },
  };
}
