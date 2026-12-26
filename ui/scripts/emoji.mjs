// Builds the small emoji tables in src/emoji from emojibase-data (MIT). Run: node scripts/emoji.mjs
import { readFileSync, writeFileSync } from 'node:fs';
const read = (p) => JSON.parse(readFileSync(new URL('../node_modules/emojibase-data/' + p, import.meta.url), 'utf8'));
const data = read('en/data.json');
const codes = read('en/shortcodes/github.json');
const more = read('en/shortcodes/emojibase.json');
const first = (v) => (Array.isArray(v) ? v[0] : v);
const keep = data.filter((e) => e.group !== undefined && e.group !== 2 && e.version <= 15 && !(e.group === 9 && e.subgroup !== undefined && /^1F1/.test(e.hexcode)))
  .sort((a, b) => a.order - b.order);
// [emoji, group, shortcode, has skin tones]
const base = keep.map((e) => [e.emoji, e.group, first(codes[e.hexcode] ?? more[e.hexcode]) ?? e.label.replace(/\W+/g, '_').toLowerCase(), e.skins ? 1 : 0]);
writeFileSync(new URL('../src/emoji/base.json', import.meta.url), JSON.stringify(base));
for (const lang of ['en', 'es', 'zh', 'ru']) {
  const by = new Map(read(lang + '/compact.json').map((e) => [e.hexcode, e]));
  const words = keep.map((e) => { const x = by.get(e.hexcode); return x ? [x.label, ...(x.tags ?? [])].join(' ').toLowerCase() : ''; });
  writeFileSync(new URL(`../src/emoji/${lang}.json`, import.meta.url), JSON.stringify(words));
}
console.log(base.length, 'emojis');
