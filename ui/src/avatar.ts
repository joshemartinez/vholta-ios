const DETERMINISTIC_CACHE = new Map<string, string>();
const MAX_CACHE = 400;

/** Mulberry32 PRNG returning floats in [0, 1). */
function mulberry32(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** FNV-1a 32-bit string hash for deterministic peer PFPs. */
function hashSeedString(input: string): number {
  let h = 0x811c9dc5;
  const s = input || 'vholta';
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return h >>> 0;
}

function randomCryptoSeed(): number {
  if (typeof crypto !== 'undefined' && crypto.getRandomValues) {
    const arr = new Uint32Array(1);
    crypto.getRandomValues(arr);
    return arr[0] >>> 0;
  }
  return ((Math.random() * 0xffffffff) ^ Date.now()) >>> 0;
}

// Three contrasting colors keep the mirrored pattern readable at chat-list sizes.
const palettes = [
  ['#5828ba', '#b68aff', '#23104d'],
  ['#de434b', '#6cdb66', '#ffcc67'],
  ['#725326', '#ce9c50', '#68dbce'],
  ['#2935b7', '#5faa54', '#131c61'],
  ['#007d88', '#6ee9e3', '#152b58'],
  ['#f47727', '#ffe17e', '#7d2659'],
  ['#bb3174', '#ff9ec9', '#492e94'],
  ['#71b838', '#164c45', '#e3ec85'],
  ['#3675dc', '#92dfff', '#192963'],
  ['#eb975a', '#73382a', '#429d90'],
];

function renderAvatar(seed: number, size: number): string {
  const random = mulberry32(seed);
  const colors = palettes[Math.floor(random() * palettes.length)];
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = size;
  const ctx = canvas.getContext('2d')!;
  const cells = 8;
  const edge = (i: number) => Math.round(i * size / cells);

  // Draw half of each row and mirror it. Integer boundaries keep the pixels sharp.
  for (let row = 0; row < cells; row++) {
    const top = edge(row);
    const height = edge(row + 1) - top;
    for (let col = 0; col < cells / 2; col++) {
      const value = random();
      ctx.fillStyle = colors[value < 0.45 ? 0 : value < 0.85 ? 1 : 2];
      const left = edge(col);
      const right = edge(col + 1);
      ctx.fillRect(left, top, right - left, height);
      ctx.fillRect(size - right, top, right - left, height);
    }
  }
  return canvas.toDataURL('image/png');
}

export function generateRandomAvatar(size = 128): string {
  return renderAvatar(randomCryptoSeed(), size);
}

export function getDeterministicAvatar(seed: string, size = 128): string {
  const id = (seed || 'vholta').toLowerCase();
  const key = `${size}:${id}`;
  const hit = DETERMINISTIC_CACHE.get(key);
  if (hit) return hit;

  // The same user gets the same pattern at every display size.
  const dataUrl = renderAvatar(hashSeedString(id), size);
  if (DETERMINISTIC_CACHE.size >= MAX_CACHE) {
    const oldest = DETERMINISTIC_CACHE.keys().next().value;
    if (oldest !== undefined) DETERMINISTIC_CACHE.delete(oldest);
  }
  DETERMINISTIC_CACHE.set(key, dataUrl);
  return dataUrl;
}
