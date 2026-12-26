// How the app looked the last time, for the moment before Go answers. Only colors and language: nothing about anybody.
import type { Settings } from './types';

const KEY = 'vholta.look';
type Kept = Pick<Settings, 'style' | 'theme' | 'appearance' | 'language' | 'scanlines' | 'motion' | 'fontSize' | 'compact'>;

function read(): Partial<Kept> | null {
  try {
    return JSON.parse(localStorage.getItem(KEY) ?? 'null')?.look ?? null;
  } catch {
    return null;
  }
}
export const last = read();

export function keepLook(s: Settings): void {
  const { style, theme, appearance, language, scanlines, motion, fontSize, compact } = s;
  const root = document.documentElement;
  const { look, theme: color, scan, compact: tight, still, mode, mq } = root.dataset;
  const data = { look, theme: color, scan, compact: tight, still, mode, ...(mq && { mq }) };
  try {
    localStorage.setItem(KEY, JSON.stringify({ look: { style, theme, appearance, language, scanlines, motion, fontSize, compact }, data, css: root.style.cssText }));
  } catch { /* it will open with the usual colors */ }
}

/** A different number each time the app opens. */
export function turn(): number {
  try {
    const n = Number(localStorage.getItem('vholta.turn')) || 0;
    localStorage.setItem('vholta.turn', String(n + 1));
    return n;
  } catch {
    return Math.floor(Math.random() * 100);
  }
}
