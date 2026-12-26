import { effect, signal } from '@preact/signals';
import { keepLook } from './last';
import { ready, settings } from './store';
import { phone } from './phone';
import type { Look, Settings } from './types';
import themes from './themes/maquina.json';
import { contrast, hex, luminance, mix, readable, rgb, worst, type Rgb } from './contrast';

export interface ColorTheme { id: string; name: string; dark: string; accent: string; card: string; modes: string[] }

/** The four colors Vholta always had, in every look. */
export const ownThemes = [
  { id: 'kordus', name: 'Kordus' }, { id: 'amber', name: 'Amber' }, { id: 'green', name: 'Green' }, { id: 'crimson', name: 'Crimson' },
];
type Variant = { colors: Record<string, string>; terminal: Record<string, unknown> };
const variants = (id: string) => themes.find((x) => x.id === id)?.variants as Record<string, Variant> | undefined;
export const moreThemes: ColorTheme[] = themes.map((x) => {
  const c = (x.variants as Record<string, Variant>).dark.colors;
  return { id: x.id, name: x.name, dark: c.background, card: c.card, accent: c.sidebarPrimary ?? c.primary, modes: Object.keys(x.variants) };
});

export const looks: Look[] = ['vholta', 'modern', 'retro', 'irc'];
export const look = signal<Look>('vholta');

/** What people can choose for a role, to know how much of it a theme can bear. */
const roleTints = ['#d9a441', '#e5585e', '#e8794a', '#e6c34a', '#5fc27e', '#3fc1c9', '#5b9cf5', '#8b7cf6', '#c778dd', '#ec6fa8', '#9aa3ad'].map(rgb);

/** Colors for text worked out from a theme. The original ones are kept whenever they can be read. */
function inks(c: Record<string, string>): { vars: Record<string, string>; light: boolean } {
  const bg = rgb(c.background), fg = rgb(c.foreground);
  const light = luminance(bg) > 0.18;
  const side = rgb(c.sidebar ?? c.muted ?? c.background), card = rgb(c.card ?? c.background), pop = rgb(c.popover ?? c.background);
  const accent = rgb(c.sidebarPrimary ?? c.primary);
  const flat = [side, bg, card, pop];
  const strong = readable(fg, flat, 7);
  const lit = [...flat, ...flat.map((g) => mix(strong, g, 0.13))];
  const called = rgb('#e8b04b'); // behind the messages that mention you
  const soft = [...lit, ...flat.flatMap((g) => [mix(accent, g, 0.2), mix(accent, mix(called, g, 0.16), 0.2)])];
  const tx0 = readable(fg, soft, 5.6);
  const ink = [rgb(c.sidebarPrimaryForeground ?? c.primaryForeground ?? '#ffffff'), [255, 255, 255] as Rgb, [0, 0, 0] as Rgb];
  const signs = light ? { ok: '#1a7a42', warn: '#8f6100', bad: '#c22b34', idle: '#b57b08' } : { ok: '#45c17a', warn: '#e8b04b', bad: '#ff8086', idle: '#e8b04b' };
  let name = 100;
  while (name > 0 && roleTints.some((x) => worst(mix(x, tx0, name / 100), lit) < 4.55)) name -= 4;
  const vars: Record<string, string> = {
    sidebar: hex(side), popover: hex(pop), card: hex(card), tx0: hex(tx0),
    tx1: hex(readable(mix(fg, bg, 0.9), soft, 5)), tx2: hex(readable(mix(fg, bg, 0.72), soft, 4.6)), tx3: hex(readable(mix(fg, bg, 0.6), soft, 4.6)),
    accent: hex(accent), accentInk: hex(ink.find((x) => contrast(x, accent) >= 4.5) ?? ink[2]),
    accentTx: hex(readable(mix(accent, fg, 0.72), soft, 4.6)), link: hex(readable(mix(accent, fg, 0.65), soft, 4.6)), name: name + '%',
  };
  for (const [k, x] of Object.entries(signs)) vars[k] = hex(readable(rgb(x), soft, k === 'idle' ? 3 : 4.6));
  return { vars, light };
}

const dark = window.matchMedia('(prefers-color-scheme: dark)');
const systemDark = signal(dark.matches);
dark.addEventListener('change', () => (systemDark.value = dark.matches));

let written = [...document.documentElement.style].filter((k) => k.startsWith('--mq-')); // from early.js

/** The bars of Android continue the top of the window. */
function paintBars(): void {
  const top = document.querySelector('.titlebar') ?? document.body;
  const [r, g, b, a] = (getComputedStyle(top).backgroundColor.match(/[\d.]+/g) ?? ['10', '10', '12']).map(Number);
  const c: Rgb = a === 0 ? rgb(getComputedStyle(document.documentElement).getPropertyValue('--bg0').trim() || '#0a0a0c') : [r, g, b];
  phone!.bars(hex(c), luminance(c) > 0.4);
}

function paint(s: Settings): void {
  const root = document.documentElement;
  look.value = s.style;
  root.dataset.look = s.style;
  root.dataset.theme = s.theme;
  root.dataset.scan = s.scanlines;
  root.dataset.compact = String(!!s.compact);
  root.dataset.still = String(s.motion === false);
  root.style.setProperty('--fs', (s.fontSize || 15) + 'px');
  for (const k of written) root.style.removeProperty(k);
  written = [];
  if (phone) setTimeout(paintBars);
  const all = variants(s.theme);
  const light = s.appearance === 'light' || (s.appearance === 'system' && !systemDark.value);
  if (!all) {
    delete root.dataset.mq;
    // The IRC and Retro looks are dark by nature.
    root.dataset.mode = light && (s.style === 'vholta' || s.style === 'modern') ? 'light' : 'dark';
    return;
  }
  const mode = s.appearance === 'soft' && all.soft ? 'soft' : light && all.light ? 'light' : 'dark';
  const v = all[mode];
  root.dataset.mq = mode;
  const put = (k: string, value: string) => {
    k = '--mq-' + k.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase());
    root.style.setProperty(k, value);
    written.push(k);
  };
  for (const [k, value] of Object.entries(v.colors)) if (typeof value === 'string') put(k, value);
  const made = inks(v.colors);
  root.dataset.mode = made.light ? 'light' : 'dark';
  for (const [k, value] of Object.entries(made.vars)) put(k, value);
  (v.terminal.ansi as string[] | undefined)?.forEach((c, i) => put('ansi-' + i, c));
}

effect(() => {
  paint(settings.value);
  if (ready.value) keepLook(settings.value);
});
