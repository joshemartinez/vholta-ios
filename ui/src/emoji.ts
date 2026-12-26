import { effect, signal } from '@preact/signals';
import { lang } from './i18n';
import { patchUI, ui } from './store';

export interface Emo { e: string; g: number; code: string; tones: boolean; words: string }
export const emojis = signal<Emo[]>([]);
let base: [string, number, string, number][] | null = null;
const byCode = new Map<string, string>();
const byChar = new Map<string, string>();

const words = {
  en: () => import('./emoji/en.json'), es: () => import('./emoji/es.json'), zh: () => import('./emoji/zh.json'), ru: () => import('./emoji/ru.json'),
};

effect(() => {
  const l = lang.value;
  void (async () => {
    base ??= (await import('./emoji/base.json')).default as [string, number, string, number][];
    const local = (await words[l]()).default as string[];
    const en = l === 'en' ? local : ((await words.en()).default as string[]);
    if (l !== lang.peek()) return;
    emojis.value = base.map(([e, g, code, tones], i) => ({ e, g, code, tones: !!tones, words: local[i] + ' ' + en[i] + ' ' + code.replace(/_/g, ' ') }));
    if (!byCode.size) for (const [e, , code] of base) { byCode.set(code, e); byChar.set(e, code); }
  })();
});

const plain = (s: string) => s.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
export function findEmoji(q: string, max = 60): Emo[] {
  q = plain(q.replace(/^:|:$/g, '').replace(/_/g, ' ').trim());
  if (!q) return [];
  const first: Emo[] = [];
  const rest: Emo[] = [];
  for (const x of emojis.value) {
    const w = plain(x.words);
    if (plain(x.code).startsWith(q.replace(/ /g, '_'))) first.push(x);
    else if (w.startsWith(q) || w.includes(' ' + q)) rest.push(x);
    if (first.length >= max) break;
  }
  return [...first, ...rest].slice(0, max);
}
export const codeOfEmoji = (e: string) => byChar.get(e) ?? byChar.get(e.replace(/\ufe0f/g, '')) ?? '';

/** :smile: becomes 😄 when sending, except inside code. */
export function withEmojis(text: string): string {
  return text.replace(/```[\s\S]*?```|`[^`\n]*`|(<:\w+:\w+>)|:([a-z0-9_+-]{2,40}):/g, (m, custom, code) => (custom || !code ? m : byCode.get(code) ?? m));
}

const joined = /^(?:\p{Extended_Pictographic}(?:\ufe0f|\p{Emoji_Modifier})?(?:\u200d\p{Extended_Pictographic}(?:\ufe0f|\p{Emoji_Modifier})?)*|\p{Regional_Indicator}{2}|[0-9#*]\ufe0f?\u20e3|<:\w+:\w+>|\s)+$/u;
/** Whether a message is only a few emojis, to draw them bigger. */
export function onlyEmojis(text: string): boolean {
  if (!text || text.length > 400 || !joined.test(text) || /^[\s]*$/.test(text)) return false;
  const n = [...new Intl.Segmenter().segment(text.replace(/<:\w+:\w+>/g, '😀').replace(/\s/g, ''))].length;
  return n > 0 && n <= 24;
}

export function usedEmoji(e: string): void {
  patchUI({ emojis: [e, ...ui.peek().emojis.filter((x) => x !== e)].slice(0, 36) });
}
export const favorite = ['👍', '❤️', '😂', '🔥', '👀', '🎉'];
/** Six quick reactions: the ones this person uses, then the usual ones. */
export const quick = (n = 6) => [...new Set([...ui.value.emojis.filter((e) => !e.startsWith('<')), ...favorite])].slice(0, n);
