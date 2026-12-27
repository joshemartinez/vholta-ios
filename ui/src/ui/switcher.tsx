import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { t, type Key } from '../i18n';
import { Icon, type IconName } from '../icons';
import { ios } from '../phone';
import { allSpaces, dmCh, friends, go, me, nameOf, openThread, userOf } from '../store';
import { Avatar, IconBtn, SpaceIcon, closeLayers, cx, openModal, spaceName } from './kit';
import { messageUser } from './people';
import { askCreate, askJoin } from './places';
import { openSettings } from './settings';
import { threadName } from './threads';

interface Item { id: string; name: string; sub: string; el: preact.JSX.Element; run: () => void; last: number; hot?: boolean }
const plain = (s: string) => s.toLowerCase().normalize('NFD').replace(/\p{Diacritic}/gu, '');

export function openSwitcher(): void {
  openModal((close) => <Switcher close={close} />);
}

function Switcher({ close }: { close: () => void }) {
  const [q, setQ] = useState('');
  const [at, setAt] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);
  const all = useMemo<Item[]>(() => {
    const out: Item[] = [];
    const inDM = new Set<string>();
    for (const s of allSpaces()) {
      if (s.joining) continue;
      for (const c of s.channels) for (const x of c.threads ?? []) out.push({ id: s.id + c.id + x.id, name: threadName(x, s), sub: s.kind === 'community' ? '#' + c.name + ' · ' + s.name : spaceName(s), el: <Icon n="thread" size={18} />, run: () => openThread(s.id, c.id + '/' + x.id), last: x.last ?? 0, hot: !!x.unread });
      if (s.kind === 'community') {
        out.push({ id: s.id, name: s.name, sub: t('find.community'), el: <SpaceIcon id={s.id} size={26} />, run: () => go({ space: s.id }), last: 0 });
        for (const c of s.channels) if (c.type !== 'category') out.push({ id: s.id + c.id, name: c.name, sub: s.name, el: <Icon n={c.type === 'voice' ? 'volume' : c.type === 'forum' ? 'forum' : 'hash'} size={18} />, run: () => go({ space: s.id, ch: c.id }), last: c.last ?? 0, hot: !!c.n });
      } else {
        if (s.peer) inDM.add(s.peer);
        out.push({ id: s.id, name: spaceName(s), sub: s.peer ? userOf(s.peer).tag : t('dm.group'), el: <SpaceIcon id={s.id} size={26} />, run: () => go({ space: s.id, ch: dmCh }), last: s.last, hot: !!s.channels[0]?.n });
      }
    }
    for (const f of friends.value) if (f.state === 'friend' && !inDM.has(f.id) && f.id !== me.value) out.push({ id: f.id, name: nameOf(f.id), sub: userOf(f.id).tag, el: <Avatar id={f.id} size={26} />, run: () => void messageUser(f.id), last: 0 });
    const act = (k: Key, icon: IconName, run: () => void) => out.push({ id: k, name: t(k), sub: t('find.action'), el: <Icon n={icon} size={18} />, run, last: -1 });
    act('home.friends', 'users', () => go({ page: 'friends' }));
    act('home.nearby', 'radar', () => go({ page: 'nearby' }));
    act('home.explore', 'explore', () => go({ page: 'explore' }));
    act('home.network', 'mesh', () => go({ page: 'network' }));
    act('space.create', 'plus', askCreate);
    act('space.haveCode', 'key', () => askJoin(''));
    act('set.title', 'gear', () => openSettings());
    act('set.look', 'palette', () => openSettings('look'));
    return out;
  }, []);
  const words = plain(q).split(/\s+/).filter(Boolean);
  const list = all
    .map((x) => ({ x, name: plain(x.name), full: plain(x.name + ' ' + x.sub) }))
    .filter((y) => words.every((w) => y.full.includes(w)))
    .sort((a, b) => (words[0] ? +b.name.startsWith(words[0]) - +a.name.startsWith(words[0]) : 0) || +!!b.x.hot - +!!a.x.hot || b.x.last - a.x.last)
    .slice(0, 12).map((y) => y.x);
  useEffect(() => { listRef.current?.children[at]?.scrollIntoView({ block: 'nearest' }); }, [at]);
  const run = (x?: Item) => { if (!x) return; close(); closeLayers(); x.run(); };
  return (
    <div class="finder" role="dialog" aria-modal="true" aria-label={t('find.title')}>
      <div class="finder-in"><Icon n="search" size={20} /><input value={q} placeholder={t('find.ask')} aria-label={t('find.ask')} spellcheck={false} onInput={(e) => { setQ(e.currentTarget.value); setAt(0); }} onKeyDown={(e) => {
        if (e.key === 'ArrowDown') setAt((at + 1) % Math.max(1, list.length));
        else if (e.key === 'ArrowUp') setAt((at - 1 + list.length) % Math.max(1, list.length));
        else if (e.key === 'Enter') run(list[at]);
        else return;
        e.preventDefault();
      }} />{ios && <IconBtn n="close" label={t('ui.close')} onClick={close} />}</div>
      <div class="finder-list" ref={listRef} role="listbox">
        {list.map((x, i) => <button type="button" key={x.id} role="option" aria-selected={i === at} class={cx(i === at && 'on')} onPointerMove={() => i !== at && setAt(i)} onClick={() => run(x)}><span class="finder-el">{x.el}</span><b>{x.name}</b><small>{x.sub}</small>{x.hot && <i class="dot" />}</button>)}
        {!list.length && <p>{t('find.none')}</p>}
      </div>
    </div>
  );
}
