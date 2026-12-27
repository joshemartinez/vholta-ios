import { useEffect, useState } from 'preact/hooks';
import { api } from '../api';
import { t, tn, why } from '../i18n';
import { Icon } from '../icons';
import { allSpaces, channelOf, go, incoming, isMuted, levelOf, nameOf, openThread, requests, totalPings } from '../store';
import type { Hit } from '../types';
import { Avatar, Btn, Empty, IconBtn, SpaceIcon, attempt, cx, openPop, spaceName } from './kit';
import { Found } from './message';
import { threadName } from './threads';

export function openInbox(at: Element) { openPop(at, (close) => <Inbox close={close} />, 'bottom', 'end'); }

export function InboxButton() {
  return <IconBtn n="inbox" label={t('inbox.title')} badge={totalPings.value} onClick={(e) => openInbox(e.currentTarget)} />;
}

/** Everything waiting for us in one place: requests, unread channels and mentions. */
function Inbox({ close }: { close: () => void }) {
  const [tab, setTab] = useState<'unread' | 'pings'>('unread');
  const [hits, setHits] = useState<Hit[] | null>(null);
  useEffect(() => { if (tab === 'pings' && !hits) void api.search({ pings: true, limit: 30 }).then((r) => setHits(r.hits), () => setHits([])); }, [tab]);
  const list = allSpaces().filter((s) => !s.request && !s.joining).flatMap((s) => s.channels.filter((c) => c.type !== 'category' && !!c.n && levelOf(s, c) !== 'none').map((c) => ({ s, c }))).sort((a, b) => (b.c.pings ?? 0) - (a.c.pings ?? 0) || (b.c.last ?? 0) - (a.c.last ?? 0));
  const threads = allSpaces().filter((s) => !s.request && !s.joining && !isMuted(s)).flatMap((s) => s.channels.flatMap((c) => (c.threads ?? []).filter((x) => x.unread && x.notify !== 'none').map((x) => ({ s, c, x })))).sort((a, b) => (b.x.pings ?? 0) - (a.x.pings ?? 0) || (b.x.last ?? 0) - (a.x.last ?? 0));
  const spaces = [...new Set([...list, ...threads].map((x) => x.s))];
  const asks = incoming.value;
  return (
    <div class="inbox">
      <header><h3>{t('inbox.title')}</h3><div class="tabs" role="tablist"><button type="button" role="tab" aria-selected={tab === 'unread'} class={cx(tab === 'unread' && 'on')} onClick={() => setTab('unread')}>{t('inbox.unread')}</button><button type="button" role="tab" aria-selected={tab === 'pings'} class={cx(tab === 'pings' && 'on')} onClick={() => setTab('pings')}>{t('inbox.pings')}</button></div>
        {tab === 'unread' && spaces.length > 0 && <IconBtn n="checks" size={18} label={t('inbox.readAll')} onClick={() => spaces.forEach((s) => void api.markRead(s.id, ''))} />}
      </header>
      <div class="inbox-body">
        {tab === 'unread' ? (
          <>
            {asks.map((f) => <div class="line" key={f.id}><Avatar id={f.id} size={34} /><b>{nameOf(f.id)}<small>{f.msg || t('friend.wants')}</small></b><Btn small kind="ok" onClick={() => void attempt(api.acceptFriend(f.id), why)}>{t('friend.accept')}</Btn><IconBtn n="close" size={17} label={t('friend.reject')} onClick={() => void api.removeFriend(f.id)} /></div>)}
            {requests.value.length > 0 && <button type="button" class="line" onClick={() => { close(); go({ page: 'requests' }); }}><Icon n="inbox" size={22} /><b>{t('home.requests')}<small>{tn('inbox.asks', requests.value.length)}</small></b><Icon n="chevRight" size={16} /></button>}
            {list.map(({ s, c }) => (
              <button type="button" class="line" key={s.id + c.id} onClick={() => { close(); go({ space: s.id, ch: c.id }); }}>
                <SpaceIcon id={s.id} size={34} /><b>{s.kind === 'community' ? '#' + channelOf(s, c.id)!.name : spaceName(s)}<small>{s.kind === 'community' ? s.name + ' · ' : ''}{tn('chat.newCount', c.n!)}</small></b>{!!c.pings && <b class="badge">{c.pings}</b>}
              </button>
            ))}
            {threads.map(({ s, c, x }) => (
              <button type="button" class="line" key={s.id + x.id} onClick={() => { close(); openThread(s.id, c.id + '/' + x.id); }}>
                <SpaceIcon id={s.id} size={34} /><b>{threadName(x, s)}<small>{s.kind === 'community' ? '#' + c.name + ' · ' : ''}{tn('chat.newCount', x.unread!)}</small></b>{!!x.pings && <b class="badge">{x.pings}</b>}
              </button>
            ))}
            {!list.length && !threads.length && !asks.length && !requests.value.length && <Empty icon="inbox" title={t('inbox.none')} text={t('inbox.noneText')} />}
          </>
        ) : hits && (hits.length ? hits.map((h) => <Found key={h.msg.id} sid={h.space} m={h.msg} onOpen={close} />) : <Empty icon="at" title={t('inbox.noPings')} />)}
      </div>
    </div>
  );
}
