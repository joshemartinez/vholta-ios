// Hands the sound over to the page, 20 ms at a time (see src/tracks.ts).
registerProcessor('tap', class extends AudioWorkletProcessor {
  constructor() { super(); this.size = Math.round(sampleRate / 50); this.at = 0; this.box = null; }
  process([input]) {
    if (!input.length) return true;
    const channels = input.length, size = this.size;
    let from = 0;
    while (from < input[0].length) {
      this.box ??= new Float32Array(size * channels);
      const n = Math.min(size - this.at, input[0].length - from);
      for (let c = 0; c < channels; c++) this.box.set(input[c].subarray(from, from + n), c * size + this.at);
      from += n;
      this.at += n;
      if (this.at === size) {
        this.port.postMessage(this.box, [this.box.buffer]);
        this.box = null;
        this.at = 0;
      }
    }
    return true;
  }
});
