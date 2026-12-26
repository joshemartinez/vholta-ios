import { GtcrnWorkletNode, RnnoiseWorkletNode, loadGtcrn, loadRnnoise } from '@sapphi-red/web-noise-suppressor';
import gtcrnUrl from '@sapphi-red/web-noise-suppressor/gtcrn.wasm?url';
import gtcrnWorklet from '@sapphi-red/web-noise-suppressor/gtcrnWorklet.js?url';
import simdUrl from '@sapphi-red/web-noise-suppressor/rnnoise_simd.wasm?url';
import url from '@sapphi-red/web-noise-suppressor/rnnoise.wasm?url';
import rnnoiseWorklet from '@sapphi-red/web-noise-suppressor/rnnoiseWorklet.js?url';
import { phone } from './phone';

// The strong noise filter: a small neural network that runs in this device. GTCRN silences more and
// changes the voice less; RNNoise needs less from a phone.

let program: Promise<ArrayBuffer> | null = null;
const ready = new WeakMap<AudioContext, Promise<void>>();

export type Filter = GtcrnWorkletNode | RnnoiseWorkletNode;
export async function noiseFilter(ctx: AudioContext): Promise<Filter> {
  program ??= (phone ? loadRnnoise({ url, simdUrl }) : loadGtcrn({ url: gtcrnUrl })).catch((e) => { program = null; throw e; });
  if (!ready.has(ctx)) ready.set(ctx, ctx.audioWorklet.addModule(phone ? rnnoiseWorklet : gtcrnWorklet));
  const [wasmBinary] = await Promise.all([program, ready.get(ctx)]);
  const node = new (phone ? RnnoiseWorkletNode : GtcrnWorkletNode)(ctx, { wasmBinary, maxChannels: 1 });
  node.channelCount = 1; // it only cleans the first channel
  node.channelCountMode = 'explicit';
  return node;
}
