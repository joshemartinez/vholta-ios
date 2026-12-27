import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { emojis, findEmoji, usedEmoji, type Emo } from '../emoji';
import { t, type Key } from '../i18n';
import { ios } from '../phone';
import { patchUI, ui } from '../store';
import type { Draft, Emoji, Space } from '../types';
import { EmojiFace } from '../md';
import { Btn, cx, openPop } from './kit';
import { GifShelf, StickerShelf } from './stickers';

const groups: { g: number; key: Key; face: string }[] = [
  { g: 0, key: 'emo.faces', face: '😀' }, { g: 1, key: 'emo.people', face: '👋' }, { g: 3, key: 'emo.nature', face: '🐻' }, { g: 4, key: 'emo.food', face: '🍕' },
  { g: 5, key: 'emo.travel', face: '🚗' }, { g: 6, key: 'emo.fun', face: '⚽' }, { g: 7, key: 'emo.objects', face: '💡' }, { g: 8, key: 'emo.symbols', face: '❤️' },
];

export const customCode = (e: Emoji) => `<:${e.name}:${e.id}>`;

export function openEmoji(at: Element, s: Space | null, pick: (e: string) => void, side: 'top' | 'bottom' | 'left' | 'right' = 'top', send?: (d: Partial<Draft>) => void) {
  openPop(at, (close) => {
    const emoji = <Picker s={s} multiple={ios && !!send} close={close} pick={(e, keep) => { usedEmoji(e); pick(e); if (!keep) close(); }} />;
    return send ? <Shelves s={s} send={(d) => { send(d); close(); }}>{emoji}</Shelves> : emoji;
  }, side, 'end');
}

/** Emojis, stickers and GIF behind one button. */
function Shelves({ s, send, children }: { s: Space | null; send: (d: Partial<Draft>) => void; children: preact.ComponentChildren }) {
  const at = ui.value.picker;
  const [q, setQ] = useState('');
  const tabs = [['emoji', t('emo.title')], ['sticker', t('sticker.title')], ['gif', 'GIF']] as const;
  return (
    <div class="shelves">
      <div class="tabs" role="tablist">{tabs.map(([k, name]) => <button type="button" role="tab" key={k} aria-selected={at === k} class={cx(at === k && 'on')} onClick={() => { setQ(''); patchUI({ picker: k }); }}>{name}</button>)}</div>
      {at === 'sticker' || at === 'gif' ? (
        <div class="picker shelf">
          <input class="input" key={at} value={q} placeholder={t(at === 'gif' ? 'gif.search' : 'sticker.search')} aria-label={t(at === 'gif' ? 'gif.search' : 'sticker.search')} onInput={(e) => setQ(e.currentTarget.value)} />
          <div class="picker-body">{at === 'gif' ? <GifShelf s={s} q={q} send={send} /> : <StickerShelf s={s} q={q} send={send} />}</div>
        </div>
      ) : children}
    </div>
  );
}

function Picker({ s, pick, multiple, close }: { s: Space | null; pick: (e: string, keep: boolean) => void; multiple: boolean; close: () => void }) {
  const [q, setQ] = useState('');
  const [over, setOver] = useState('');
  const body = useRef<HTMLDivElement>(null);
  const [limit, setLimit] = useState(2);
  useEffect(() => { // the first groups at once, the rest right after
    const x = setTimeout(() => setLimit(99), 40);
    return () => clearTimeout(x);
  }, []);
  const found = useMemo(() => (q ? findEmoji(q, 120) : []), [q, emojis.value]);
  const custom = (s?.emojis ?? []).filter((e) => !q || e.name.toLowerCase().includes(q.toLowerCase().replace(/:/g, '')));
  const recent = ui.value.emojis.filter((e) => !e.startsWith('<') || s?.emojis?.some((x) => customCode(x) === e)).slice(0, 27);
  const btn = (e: string, name: string) => (
    <button type="button" key={e} aria-label={name} onPointerEnter={() => setOver(name)} onFocus={() => setOver(name)} onClick={(ev) => pick(e, multiple || ev.shiftKey)}><EmojiFace e={e} s={s} /></button>
  );
  const jump = (id: string) => body.current?.querySelector(`[data-g="${id}"]`)?.scrollIntoView({ block: 'start' });
  const list = (l: Emo[]) => <div class="emo-grid">{l.map((x) => btn(x.e, x.code))}</div>;
  return (
    <div class="picker">
      <input class="input" value={q} placeholder={t('emo.search')} aria-label={t('emo.search')} onInput={(e) => { setQ(e.currentTarget.value); body.current?.scrollTo(0, 0); }} data-autofocus ref={(el) => { if (!ios && el && !el.dataset.f) { el.dataset.f = '1'; setTimeout(() => el.focus(), 0); } }}
        onKeyDown={(e) => { if (e.key === 'Enter' && (custom[0] || found[0])) { e.preventDefault(); pick(custom[0] ? customCode(custom[0]) : found[0].e, e.shiftKey); } }} />
      <div class="picker-main">
        <nav>
          {!!s?.emojis?.length && <button type="button" onClick={() => jump('c')} aria-label={s.name}><EmojiFace e={customCode(s.emojis[0])} s={s} /></button>}
          {groups.map((g) => <button type="button" key={g.g} aria-label={t(g.key)} data-tip={t(g.key)} data-side="left" onClick={() => jump(String(g.g))}>{g.face}</button>)}
        </nav>
        <div class="picker-body" ref={body}>
          {custom.length > 0 && <section data-g="c"><h4>{s!.name || t('emo.custom')}</h4><div class="emo-grid">{custom.map((e) => btn(customCode(e), e.name))}</div></section>}
          {q ? (
            found.length ? <section>{list(found)}</section> : !custom.length && <p class="picker-none">{t('emo.none')}</p>
          ) : (
            <>
              {recent.length > 0 && <section data-g="r"><h4>{t('emo.recent')}</h4><div class="emo-grid">{recent.map((e) => btn(e, e))}</div></section>}
              {groups.slice(0, limit).map((g) => <section key={g.g} data-g={g.g}><h4>{t(g.key)}</h4>{list(emojis.value.filter((x) => x.g === g.g))}</section>)}
            </>
          )}
        </div>
      </div>
      {ios ? <footer><Btn wide onClick={close}>{t(multiple ? 'ui.done' : 'ui.close')}</Btn></footer> :
        <footer class={cx(!over && 'dim')}>{over ? <><EmojiFace e={over.length <= 14 && !/^\w+$/.test(over) ? over : emojis.value.find((x) => x.code === over)?.e ?? (custom.find((x) => x.name === over) ? customCode(custom.find((x) => x.name === over)!) : '')} s={s} /><span>{/^\w/.test(over) ? `:${over}:` : ''}</span></> : t('emo.shift')}</footer>}
    </div>
  );
}
