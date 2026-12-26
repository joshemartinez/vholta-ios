// Procedural industrial ASCII-art PFP generator.
// Renders an abstract monochrome "terminal phosphor" glyph field (density ramps, block
// shading, circuit traces, maze slashes, hex dumps) on a dark CRT-style canvas with
// scanlines + vignette, and outputs a compact data:image URL that passes Vholta's
// avatar sanitizer (webp/png, < 100 KB).

interface Palette {
  bg: string;
  grid: string;
  dim: string;
  ink: string;
  hi: string;
  spark: string;
  weight: number;
}

// Phosphor palettes aligned with the app themes (amber / green / steel / cyan / signal red).
const PALETTES: Palette[] = [
  { bg: '#0c0905', grid: 'rgba(217,164,65,0.07)', dim: '#5c4520', ink: '#d9a441', hi: '#ffd889', spark: '#e5585e', weight: 4 },
  { bg: '#0a0b0d', grid: 'rgba(216,220,227,0.06)', dim: '#3e434b', ink: '#b9bfc7', hi: '#ffffff', spark: '#eab65c', weight: 3 },
  { bg: '#050c07', grid: 'rgba(63,212,124,0.07)', dim: '#1d4a2c', ink: '#3fd47c', hi: '#b6ffd0', spark: '#eab65c', weight: 3 },
  { bg: '#050b0c', grid: 'rgba(88,199,206,0.07)', dim: '#1d4649', ink: '#58c7ce', hi: '#c4f7fa', spark: '#e5585e', weight: 2 },
  { bg: '#0d0606', grid: 'rgba(229,88,94,0.07)', dim: '#4f1c1e', ink: '#e5585e', hi: '#ffc0c2', spark: '#eef0f4', weight: 1 },
];

const DENSITY_RAMPS = [' .:-=+*#%@', ' .,:;ox%#@', " .'`^\":;Il!i><~+_-?][}{1)(|/tfjrxnuvczXYUJCLQ0OZmwqpdbkhao*#MW&8%B@$"];
const BLOCK_RAMP = ' ░▒▓█';
const DOT_RAMP = ' ·∙•●';
const HEX_CHARS = '0123456789ABCDEF';
const CIRCUIT_LIGHT = ['─', '│', '┼', '┌', '┐', '└', '┘', '├', '┤', '┬', '┴'];
const CIRCUIT_HEAVY = ['═', '║', '╬', '╔', '╗', '╚', '╝', '╠', '╣', '╦', '╩'];
const SPARK_GLYPHS = ['■', '█', '+', '×', '◆'];
const FONT_STACK = "'Cascadia Mono', 'Cascadia Code', Consolas, 'Lucida Console', monospace";

type GlyphMode = 'density' | 'blocks' | 'dots' | 'hex' | 'circuit' | 'maze';
type Field = (u: number, v: number) => number;

const DETERMINISTIC_CACHE = new Map<string, string>();
const MAX_CACHE = 400;
const TAU = Math.PI * 2;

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

const clamp01 = (x: number): number => (x < 0 ? 0 : x > 1 ? 1 : x);
const smooth = (t: number): number => t * t * (3 - 2 * t);
const pick = <T>(rng: () => number, arr: readonly T[]): T => arr[Math.floor(rng() * arr.length)];

function pickPalette(rng: () => number): Palette {
  const total = PALETTES.reduce((acc, p) => acc + p.weight, 0);
  let r = rng() * total;
  for (const p of PALETTES) {
    r -= p.weight;
    if (r <= 0) return p;
  }
  return PALETTES[0];
}

/** Smooth value noise on a wrapped lattice. */
function makeValueNoise(rng: () => number, lattice: number): Field {
  const vals = Array.from({ length: lattice * lattice }, () => rng());
  const at = (x: number, y: number): number =>
    vals[(((y % lattice) + lattice) % lattice) * lattice + (((x % lattice) + lattice) % lattice)];
  return (u, v) => {
    const x = ((u + 1) / 2) * (lattice - 1);
    const y = ((v + 1) / 2) * (lattice - 1);
    const x0 = Math.floor(x);
    const y0 = Math.floor(y);
    const fx = smooth(x - x0);
    const fy = smooth(y - y0);
    const top = at(x0, y0) * (1 - fx) + at(x0 + 1, y0) * fx;
    const bot = at(x0, y0 + 1) * (1 - fx) + at(x0 + 1, y0 + 1) * fx;
    return top * (1 - fy) + bot * fy;
  };
}

/** Abstract scalar fields in [0, 1] over u, v ∈ [-1, 1]. */
function pickField(rng: () => number): Field {
  const noise = makeValueNoise(rng, 5 + Math.floor(rng() * 4));
  const grain = makeValueNoise(rng, 11);
  const ph = rng() * TAU;
  const kind = Math.floor(rng() * 7);

  switch (kind) {
    case 0: {
      // Concentric pressure rings around an off-centre core
      const cx = (rng() - 0.5) * 0.9;
      const cy = (rng() - 0.5) * 0.9;
      const f = 3 + rng() * 5;
      return (u, v) => 0.5 + 0.5 * Math.sin(Math.hypot(u - cx, v - cy) * f * Math.PI + ph + noise(u, v) * 2);
    }
    case 1: {
      // Wave interference / moiré
      const a = 0.6 + rng() * 3;
      const b = 0.6 + rng() * 3;
      const c = 0.6 + rng() * 3;
      const d = 0.6 + rng() * 3;
      return (u, v) => 0.5 + 0.5 * Math.sin((u * a + v * b) * Math.PI + ph) * Math.cos((u * c - v * d) * Math.PI);
    }
    case 2: {
      // Turbulent smoke / slag
      return (u, v) => clamp01((noise(u, v) * 0.7 + grain(u, v) * 0.45 - 0.08) * 1.15);
    }
    case 3: {
      // Turbine vortex
      const blades = 2 + Math.floor(rng() * 5);
      const twist = 2 + rng() * 5;
      return (u, v) => {
        const r = Math.hypot(u, v);
        return 0.5 + 0.5 * Math.sin(Math.atan2(v, u) * blades + r * twist + ph) * (1 - r * 0.35);
      };
    }
    case 4: {
      // Stacked machined plates (quantized coarse blocks)
      const cells = 3 + Math.floor(rng() * 4);
      const blocks = Array.from({ length: cells * cells }, () => rng());
      return (u, v) => {
        const ix = Math.min(cells - 1, Math.floor(((u + 1) / 2) * cells));
        const iy = Math.min(cells - 1, Math.floor(((v + 1) / 2) * cells));
        return clamp01(blocks[iy * cells + ix] * 0.8 + grain(u, v) * 0.3);
      };
    }
    case 5: {
      // Banded strata at an arbitrary angle
      const th = rng() * Math.PI;
      const bands = 2 + rng() * 4;
      const cs = Math.cos(th);
      const sn = Math.sin(th);
      return (u, v) => {
        const t = (u * cs + v * sn) * bands + noise(u, v) * 1.4 + ph;
        const fr = t - Math.floor(t);
        return clamp01(Math.abs(fr * 2 - 1) * 1.1);
      };
    }
    default: {
      // Monolith: hard-edged core shape fading into grain
      const square = rng() < 0.5;
      const size = 0.35 + rng() * 0.35;
      return (u, v) => {
        const d = square ? Math.max(Math.abs(u), Math.abs(v)) : Math.hypot(u, v);
        const core = d < size ? 1 - d / size * 0.35 : clamp01(1 - (d - size) * 3);
        return clamp01(core * 0.75 + grain(u, v) * 0.35 - 0.05);
      };
    }
  }
}

function pickGlyphMode(rng: () => number): GlyphMode {
  const r = rng();
  if (r < 0.34) return 'density';
  if (r < 0.5) return 'blocks';
  if (r < 0.62) return 'circuit';
  if (r < 0.76) return 'maze';
  if (r < 0.88) return 'hex';
  return 'dots';
}

function glyphFor(mode: GlyphMode, value: number, rng: () => number, ramp: string, heavy: boolean): string {
  switch (mode) {
    case 'blocks':
      return BLOCK_RAMP[Math.min(BLOCK_RAMP.length - 1, Math.floor(value * BLOCK_RAMP.length))];
    case 'dots':
      return DOT_RAMP[Math.min(DOT_RAMP.length - 1, Math.floor(value * DOT_RAMP.length))];
    case 'hex':
      return value < 0.5 ? (rng() < 0.5 ? '0' : '1') : HEX_CHARS[Math.floor(rng() * HEX_CHARS.length)];
    case 'circuit': {
      const set = heavy && value > 0.7 ? CIRCUIT_HEAVY : CIRCUIT_LIGHT;
      return set[Math.floor(rng() * set.length)];
    }
    case 'maze':
      return rng() < 0.5 ? '/' : '\\';
    default:
      return ramp[Math.min(ramp.length - 1, Math.floor(value * ramp.length))];
  }
}

function renderAsciiAvatarFromSeed(seedNum: number, size = 128): string {
  const rng = mulberry32(seedNum);
  const canvas = document.createElement('canvas');
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext('2d');
  if (!ctx) return '';

  const pal = pickPalette(rng);
  const field = pickField(rng);
  const mode = pickGlyphMode(rng);
  const ramp = pick(rng, DENSITY_RAMPS);
  const cols = pick(rng, [9, 10, 11, 12, 14] as const);
  const cell = size / cols;
  const mirrorX = rng() < 0.38;
  const mirrorY = mirrorX && rng() < 0.3;
  const invert = rng() < 0.18;
  const threshold = 0.1 + rng() * 0.16;
  const heavy = rng() < 0.5;

  // Base plate
  ctx.fillStyle = pal.bg;
  ctx.fillRect(0, 0, size, size);

  // Faint engineering grid
  if (rng() < 0.55) {
    ctx.strokeStyle = pal.grid;
    ctx.lineWidth = 1;
    ctx.beginPath();
    for (let i = 1; i < cols; i++) {
      const p = Math.round(i * cell) + 0.5;
      ctx.moveTo(p, 0);
      ctx.lineTo(p, size);
      ctx.moveTo(0, p);
      ctx.lineTo(size, p);
    }
    ctx.stroke();
  }

  // Glyph metrics: monospace glyphs are ~0.55em wide; stretch block-ish modes to fill the cell.
  const fontPx = Math.round(cell * 1.08);
  ctx.font = `700 ${fontPx}px ${FONT_STACK}`;
  ctx.textAlign = 'center';
  ctx.textBaseline = 'middle';
  const glyphW = ctx.measureText('M').width || fontPx * 0.55;
  const stretch = mode === 'blocks' || mode === 'circuit' ? cell / glyphW : 1;

  for (let row = 0; row < cols; row++) {
    for (let col = 0; col < cols; col++) {
      let u = ((col + 0.5) / cols) * 2 - 1;
      let v = ((row + 0.5) / cols) * 2 - 1;
      if (mirrorX) u = -Math.abs(u);
      if (mirrorY) v = -Math.abs(v);

      let value = clamp01(field(u, v));
      if (invert) value = 1 - value;
      // Remap so the threshold becomes negative space and the rest uses the full ramp.
      if (value < threshold) continue;
      value = clamp01((value - threshold) / (1 - threshold));

      const glyph = glyphFor(mode, value, rng, ramp, heavy);
      if (glyph === ' ') continue;

      let color = pal.ink;
      let glow = 0;
      if (value < 0.38) color = pal.dim;
      else if (value > 0.82) {
        color = pal.hi;
        glow = cell * 0.55;
      }

      ctx.save();
      ctx.translate((col + 0.5) * cell, (row + 0.5) * cell + cell * 0.04);
      if (stretch !== 1) ctx.scale(stretch, 1);
      ctx.fillStyle = color;
      ctx.shadowColor = color;
      ctx.shadowBlur = glow;
      ctx.fillText(glyph, 0, 0);
      ctx.restore();
    }
  }

  // Warning-light sparks: 1-2 accent glyphs in a contrasting signal colour
  const sparks = rng() < 0.7 ? 1 + Math.floor(rng() * 2) : 0;
  for (let i = 0; i < sparks; i++) {
    const col = 1 + Math.floor(rng() * (cols - 2));
    const row = 1 + Math.floor(rng() * (cols - 2));
    const x = (col + 0.5) * cell;
    const y = (row + 0.5) * cell;
    ctx.fillStyle = pal.bg;
    ctx.fillRect(col * cell, row * cell, cell, cell);
    ctx.save();
    ctx.fillStyle = pal.spark;
    ctx.shadowColor = pal.spark;
    ctx.shadowBlur = cell * 0.9;
    ctx.fillText(pick(rng, SPARK_GLYPHS), x, y + cell * 0.04);
    ctx.restore();
  }

  // CRT scanlines
  ctx.fillStyle = 'rgba(0, 0, 0, 0.24)';
  for (let y = 0; y < size; y += 3) ctx.fillRect(0, y, size, 1);

  // Vignette
  const vg = ctx.createRadialGradient(size / 2, size / 2, size * 0.28, size / 2, size / 2, size * 0.74);
  vg.addColorStop(0, 'rgba(0, 0, 0, 0)');
  vg.addColorStop(1, 'rgba(0, 0, 0, 0.62)');
  ctx.fillStyle = vg;
  ctx.fillRect(0, 0, size, size);

  // WebP keeps glyph-heavy images small for P2P sync; fall back to PNG if unsupported.
  const webp = canvas.toDataURL('image/webp', 0.9);
  if (webp.startsWith('data:image/webp')) return webp;
  return canvas.toDataURL('image/png');
}

/** Generates a completely random, cryptographically seeded industrial ASCII PFP. */
export function generateRandomAvatar(size = 128): string {
  return renderAsciiAvatarFromSeed(randomCryptoSeed(), size);
}

/** Returns a cached, deterministic industrial ASCII PFP for any user ID / alias. */
export function getDeterministicAvatar(seed: string, size = 128): string {
  const key = `${size}:${(seed || 'vholta').toLowerCase()}`;
  const hit = DETERMINISTIC_CACHE.get(key);
  if (hit) return hit;

  const dataUrl = renderAsciiAvatarFromSeed(hashSeedString(key), size);
  if (DETERMINISTIC_CACHE.size >= MAX_CACHE) {
    const oldest = DETERMINISTIC_CACHE.keys().next().value;
    if (oldest !== undefined) DETERMINISTIC_CACHE.delete(oldest);
  }
  DETERMINISTIC_CACHE.set(key, dataUrl);
  return dataUrl;
}
