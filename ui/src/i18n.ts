import { computed } from '@preact/signals';
import { ios } from './phone';
import { settings } from './store';
import { S } from './strings';

export type Key = keyof typeof S;
export type Lang = 'en' | 'es' | 'zh' | 'ru';
const order: Record<Lang, number> = { en: 0, es: 1, zh: 2, ru: 3 };
export const languages: { id: Lang; name: string }[] = [
  { id: 'es', name: 'Español' }, { id: 'en', name: 'English' }, { id: 'zh', name: '中文' }, { id: 'ru', name: 'Русский' },
];

const guess = (): Lang => {
  for (const l of navigator.languages ?? [navigator.language]) {
    const two = l.slice(0, 2).toLowerCase();
    if (two in order) return two as Lang;
  }
  return 'en';
};
export const lang = computed<Lang>(() => (settings.value.language in order ? (settings.value.language as Lang) : guess()));

type Vars = Record<string, string | number>;
const fill = (s: string, v?: Vars) => (v ? s.replace(/\{(\w+)\}/g, (m, k) => (k in v ? String(v[k]) : m)) : s);

export function t(k: Key, v?: Vars): string {
  const row = S[k] as readonly string[];
  const text = fill(row[order[lang.value]] || row[0], v);
  return ios ? text.replace('Android', 'iOS') : text;
}

const forms = computed(() => new Intl.PluralRules(lang.value));
/** Texts with a number: "one|many", in Russian "one|few|many", in Chinese a single form. */
export function tn(k: Key, n: number, v?: Vars): string {
  const parts = ((S[k] as readonly string[])[order[lang.value]] || S[k][0]).split('|');
  const kind = forms.value.select(n);
  const i = parts.length === 3 ? (kind === 'one' ? 0 : kind === 'few' ? 1 : 2) : kind === 'one' ? 0 : 1;
  return fill(parts[Math.min(i, parts.length - 1)], { n: num(n), ...v });
}

/** Error codes from Go, in words. */
export function why(e: unknown): string {
  const code = e instanceof Error ? e.message : String(e);
  const k = ('err.' + code) as Key;
  return k in S ? t(k) : t('err.other', { code });
}

export const num = (n: number) => new Intl.NumberFormat(lang.value).format(n);

const cache = new Map<string, Intl.DateTimeFormat>();
function dtf(o: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const k = lang.value + JSON.stringify(o);
  let f = cache.get(k);
  if (!f) cache.set(k, (f = new Intl.DateTimeFormat(lang.value, o)));
  return f;
}
export const clock = (at: number) => dtf({ hour: '2-digit', minute: '2-digit' }).format(at);
export const clockFull = (at: number) => dtf({ hour: '2-digit', minute: '2-digit', second: '2-digit' }).format(at);
export const fullDate = (at: number) => dtf({ dateStyle: 'full', timeStyle: 'short' }).format(at);
export const shortDate = (at: number) => dtf({ day: 'numeric', month: 'short', year: 'numeric' }).format(at);
export const dayKey = (at: number) => new Date(at).toDateString();

export function day(at: number): string {
  const now = new Date();
  if (dayKey(at) === now.toDateString()) return t('time.today');
  now.setDate(now.getDate() - 1);
  if (dayKey(at) === now.toDateString()) return t('time.yesterday');
  return dtf({ weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' }).format(at);
}
/** The date next to a name: only the time for today. */
export function stamp(at: number): string {
  const now = new Date();
  if (dayKey(at) === now.toDateString()) return t('time.todayAt', { t: clock(at) });
  now.setDate(now.getDate() - 1);
  if (dayKey(at) === now.toDateString()) return t('time.yesterdayAt', { t: clock(at) });
  return dtf({ day: '2-digit', month: '2-digit', year: 'numeric' }).format(at) + ' ' + clock(at);
}

export function ago(at: number): string {
  const s = Math.max(0, (Date.now() - at) / 1000);
  const f = new Intl.RelativeTimeFormat(lang.value, { numeric: 'auto', style: 'short' });
  if (s < 60) return t('time.now');
  if (s < 3600) return f.format(-Math.floor(s / 60), 'minute');
  if (s < 86400) return f.format(-Math.floor(s / 3600), 'hour');
  if (s < 86400 * 30) return f.format(-Math.floor(s / 86400), 'day');
  return shortDate(at);
}
export function until(at: number): string {
  const s = Math.max(0, (at - Date.now()) / 1000);
  const f = new Intl.RelativeTimeFormat(lang.value, { numeric: 'always', style: 'short' });
  if (s < 3600) return f.format(Math.max(1, Math.ceil(s / 60)), 'minute');
  if (s < 86400 * 2) return f.format(Math.ceil(s / 3600), 'hour');
  return f.format(Math.ceil(s / 86400), 'day');
}
export function bytes(n: number): string {
  if (n < 1000) return n + ' B';
  const units = ['KB', 'MB', 'GB', 'TB'];
  let i = -1;
  do {
    n /= 1024;
    i++;
  } while (n >= 1000 && i < units.length - 1);
  return new Intl.NumberFormat(lang.value, { maximumFractionDigits: n < 10 ? 1 : 0 }).format(n) + ' ' + units[i];
}
export function length(sec: number): string {
  sec = Math.max(0, Math.round(sec));
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = String(sec % 60).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${s}` : `${m}:${s}`;
}
export function andList(names: string[]): string {
  return new Intl.ListFormat(lang.value, { type: 'conjunction' }).format(names);
}
