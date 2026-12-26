/** Small color math, so that every theme stays readable whatever its author chose. */
export type Rgb = [number, number, number];

export function rgb(c: string): Rgb {
  const h = c.replace('#', '');
  const full = h.length < 6 ? [...h.slice(0, 3)].map((x) => x + x).join('') : h;
  return [0, 2, 4].map((i) => parseInt(full.slice(i, i + 2), 16) || 0) as Rgb;
}
export const hex = (c: Rgb) => '#' + c.map((x) => Math.round(Math.max(0, Math.min(255, x))).toString(16).padStart(2, '0')).join('');
/** `part` of the first color over the second one. */
export const mix = (a: Rgb, b: Rgb, part: number): Rgb => a.map((x, i) => x * part + b[i] * (1 - part)) as Rgb;

export function luminance(c: Rgb): number {
  const [r, g, b] = c.map((x) => ((x /= 255) <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
export function contrast(a: Rgb, b: Rgb): number {
  const x = luminance(a), y = luminance(b);
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}
export const worst = (c: Rgb, grounds: Rgb[]) => Math.min(...grounds.map((g) => contrast(c, g)));

const ends: Rgb[] = [[0, 0, 0], [255, 255, 255]];
/** The closest color to `c` that can be read on all those backgrounds. */
export function readable(c: Rgb, grounds: Rgb[], want: number): Rgb {
  const end = worst(ends[0], grounds) > worst(ends[1], grounds) ? ends[0] : ends[1];
  for (let part = 1; part > 0; part -= 0.04) {
    const x = mix(c, end, part);
    if (worst(x, grounds) >= want) return x;
  }
  return end;
}
