import { signal } from '@preact/signals';
import { useEffect, useState } from 'preact/hooks';
import { api } from '../api';
import { num, t, why } from '../i18n';
import { Icon, type IconName } from '../icons';
import { nameOf, orderedChannels, side, view } from '../store';
import type { Hit, Space } from '../types';
import { Btn, Check, Empty, IconBtn, Input, Pick, Seg, attempt, cx, spaceName } from './kit';
import { Found } from './message';

const blank = { text: '', from: '', ch: '', has: '', pinned: false, pings: false, all: false };
class Search {
  q = signal({ ...blank });
  start(text: string, extra: Partial<typeof blank> = {}): void { this.q.value = { ...blank, ...extra, text: text.trim() }; }
}
export const search = new Search();

export function SearchPanel({ s }: { s: Space }) {
  const q = search.q.value;
  const [text, setText] = useState(q.text);
  const [res, setRes] = useState<{ hits: Hit[]; total: number } | null>(null);
  const [busy, setBusy] = useState(false);
  const set = (p: Partial<typeof blank>) => (search.q.value = { ...search.q.peek(), ...p });
  useEffect(() => setText(q.text), [q.text]);
  useEffect(() => {
    const x = setTimeout(() => text.trim() !== search.q.peek().text && set({ text: text.trim() }), 280);
    return () => clearTimeout(x);
  }, [text]);
  const any = q.text || q.from || q.has || q.pinned || q.pings;
  const run = (skip: number) => attempt(api.search({ space: q.all ? '' : s.id, ch: q.all ? '' : q.ch, text: q.text, from: q.from, has: q.has, pinned: q.pinned, pings: q.pings, skip, limit: 25 }), why);
  useEffect(() => {
    if (!any) return setRes(null);
    let live = true;
    setBusy(true);
    void run(0).then((r) => { if (live) { setRes(r ?? null); setBusy(false); } });
    return () => { live = false; };
  }, [q, s.id]);
  const kinds: { v: string; label: string; icon: IconName }[] = [
    { v: 'image', label: t('search.images'), icon: 'image' }, { v: 'file', label: t('search.files'), icon: 'file' }, { v: 'link', label: t('search.links'), icon: 'link' }, { v: 'audio', label: t('search.audio'), icon: 'mic' }, { v: 'video', label: t('search.video'), icon: 'video' }, { v: 'poll', label: t('search.polls'), icon: 'poll' },
  ];
  useEffect(() => document.querySelector<HTMLElement>('[data-search]')?.focus(), []);
  return (
    <aside class="panel search">
      <header class="panel-head"><h2>{t('search.title')}</h2><IconBtn n="close" label={t('ui.close')} onClick={() => (side.value = '')} /></header>
      <div class="search-form">
        <span class="search-box"><Icon n="search" size={16} /><Input value={text} set={setText} placeholder={t('search.what')} aria-label={t('search.what')} data-search />{text && <IconBtn n="close" size={15} label={t('ui.clear')} onClick={() => { setText(''); set({ text: '' }); }} />}</span>
        <Seg value={q.all ? 'all' : 'here'} set={(v) => set({ all: v === 'all', ch: '' })} label={t('search.where')} options={[{ v: 'here', label: s.kind === 'community' ? s.name : spaceName(s) }, { v: 'all', label: t('search.everywhere') }]} />
        <div class="chips">{kinds.map((k) => <button type="button" key={k.v} class={cx('chip', q.has === k.v && 'on')} aria-pressed={q.has === k.v} onClick={() => set({ has: q.has === k.v ? '' : k.v })}><Icon n={k.icon} size={13} />{k.label}</button>)}</div>
        {!q.all && s.kind !== 'dm' && (
          <div class="search-two">
            <Pick value={q.from} set={(v) => set({ from: v })} label={t('search.from')} options={[{ v: '', label: t('search.anyone') }, ...s.members.map((m) => ({ v: m.id, label: nameOf(m.id, s) })).sort((a, b) => a.label.localeCompare(b.label))]} />
            {s.kind === 'community' && <Pick value={q.ch} set={(v) => set({ ch: v })} label={t('search.in')} options={[{ v: '', label: t('search.anyChannel') }, ...orderedChannels(s).filter((c) => c.type !== 'category').map((c) => ({ v: c.id, label: '#' + c.name }))]} />}
          </div>
        )}
        <div class="search-checks"><Check on={q.pinned} set={(v) => set({ pinned: v })}>{t('search.pinned')}</Check><Check on={q.pings} set={(v) => set({ pings: v })}>{t('search.pings')}</Check></div>
      </div>
      <div class="panel-body">
        {res && <p class="count-line">{t('search.count', { n: num(res.total) })}{busy && <Icon n="load" size={13} class="spin" />}</p>}
        {!any ? <Empty icon="search" title={t('search.start')} text={t('search.startText')} /> : res && !res.hits.length && !busy ? <Empty icon="search" title={t('search.none')} text={t('search.noneText')} /> : res?.hits.map((h) => <Found key={h.msg.id} sid={h.space} m={h.msg} />)}
        {res && res.hits.length < res.total && <Btn wide onClick={() => void run(res.hits.length).then((r) => r && setRes({ total: r.total, hits: [...res.hits, ...r.hits] }))}>{t('ui.more')}</Btn>}
      </div>
    </aside>
  );
}
export const searchHere = () => { if (view.peek().space) side.value = side.peek() === 'search' ? '' : 'search'; };
