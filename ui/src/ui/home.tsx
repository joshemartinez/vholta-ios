import type { Space } from '../types';
import { useState } from 'preact/hooks';
import { api } from '../api';
import { ios, phone } from '../phone';
import { InboxButton } from './inbox';
import { ago, bytes, num, t, tn, why, type Key } from '../i18n';
import { Icon, type IconName } from '../icons';
import { plainText } from '../md';
import {
  boards, dms, drawer, friendOf, friends, go, incoming, isMuted, linked, linkLabel, me, nameOf, nearby, net, nodes, reach, requests, settings, shortTag, tor, userOf, versions, view, voice, changeSettings,
} from '../store';
import type { NearPerson } from '../types';
import { startCall } from './calls';
import { placeMenu } from './chat';
import { Avatar, Btn, Empty, IconBtn, Input, Note, Row, SpaceIcon, Switch, attempt, cx, initials, spaceName, toast } from './kit';
import { LinkChip, askAddFriend, linkName, messageUser, openMyCode, openProfile, statusText, userMenu } from './people';
import { askCreate, askJoin, askNewDM } from './places';
import { openSettings } from './settings';
import { SureMark, installVersion, nextVersion, openRescue, rescuePending } from './trust';

export const pages: { id: string; key: Key; icon: IconName }[] = [
  { id: 'friends', key: 'home.friends', icon: 'users' }, { id: 'nearby', key: 'home.nearby', icon: 'radar' }, { id: 'explore', key: 'home.explore', icon: 'explore' }, { id: 'network', key: 'home.network', icon: 'mesh' },
];

export function Home() {
  const page = view.value.page;
  return (
    <main class="main home">
      {page === 'nearby' ? <NearbyPage /> : page === 'explore' ? <Explore /> : page === 'network' ? <NetworkPage /> : page === 'requests' ? <Requests /> : <Friends />}
    </main>
  );
}
const previewOf = (s: Space) => (s.preview === '\x01' ? t('msg.voice') : plainText(s.preview ?? '', s));
const Top = ({ icon, title, children }: { icon: IconName; title: string; children?: preact.ComponentChildren }) => (
  <header class="top">
    <IconBtn n="menu" class="burger" label={t('ui.menu')} onClick={() => (drawer.value = !drawer.value)} />
    <div class="top-name"><Icon n={icon} size={20} /><h1>{title}</h1></div>
    {children}
    {ios && <InboxButton />}
  </header>
);

function Friends() {
  const [tab, setTab] = useState<'on' | 'all' | 'wait' | 'blocked'>(() => (incoming.peek().length && !friends.peek().some((f) => f.state === 'friend') ? 'wait' : 'on'));
  const [q, setQ] = useState('');
  const all = friends.value;
  const pick = all.filter((f) => {
    if (!nameOf(f.id).toLowerCase().includes(q.toLowerCase())) return false;
    if (tab === 'wait') return f.state === 'in' || f.state === 'out';
    if (tab === 'blocked') return f.state === 'blocked';
    return f.state === 'friend' && (tab === 'all' || userOf(f.id).status !== 'offline');
  }).sort((a, b) => nameOf(a.id).localeCompare(nameOf(b.id)));
  const none = !all.some((f) => f.state !== 'blocked');
  const tabs = [['on', 'friends.online'], ['all', 'friends.all'], ['wait', 'friends.waiting'], ['blocked', 'friends.blocked']] as const;
  return (
    <>
      <Top icon="users" title={t('home.friends')}>
        <div class="tabs" role="tablist">{tabs.map(([id, k]) => <button type="button" key={id} role="tab" aria-selected={tab === id} class={cx(tab === id && 'on')} onClick={() => setTab(id)}>{t(k)}{id === 'wait' && incoming.value.length > 0 && <b class="badge">{incoming.value.length}</b>}</button>)}</div>
        <div class="top-tools"><Btn kind="primary" icon="userAdd" small onClick={() => askAddFriend()}>{t('friend.add')}</Btn></div>
      </Top>
      <div class="page">
        <Pending />
        {none && (tab === 'on' || tab === 'all') ? <FirstSteps /> : (
          <>
            <div class="page-search"><Icon n="search" size={16} /><Input value={q} set={setQ} placeholder={t('ui.filter')} aria-label={t('ui.filter')} /></div>
            <h4 class="page-count">{t(tabs.find((x) => x[0] === tab)![1])}<span>{num(pick.length)}</span></h4>
            {pick.map((f) => {
              const u = userOf(f.id);
              return (
                <div class="friend" key={f.id} role="button" tabIndex={0} onKeyDown={(e) => e.key === 'Enter' && e.target === e.currentTarget && f.state === 'friend' && void messageUser(f.id)} onClick={(e) => { if ((e.target as Element).closest('button')) return; if (f.state === 'friend') void messageUser(f.id); else openProfile(f.id, e.currentTarget, null, 'left'); }} onContextMenu={(e) => userMenu(e, f.id)}>
                  <Avatar id={f.id} size={40} status={f.state === 'friend'} />
                  <div class="friend-text"><b>{nameOf(f.id)}<SureMark id={f.id} /><small>{u.tag}</small></b><span>{f.state === 'in' ? f.msg || t('friend.wants') : f.state === 'out' ? t('friend.asked') : f.state === 'blocked' ? t('friend.isBlocked') : u.text || (u.status === 'offline' && u.seen ? t('me.seen', { t: ago(u.seen) }) : statusText(u.status))}</span></div>
                  {f.state === 'friend' && <LinkChip user={f.id} />}
                  {f.state === 'friend' && <><IconBtn n="chat" label={t('chat.message')} onClick={() => void messageUser(f.id)} /><IconBtn n="phone" label={t('call.call')} onClick={() => void startCall(f.id)} /></>}
                  {f.state === 'in' && <><Btn kind="ok" small icon="check" onClick={() => void attempt(api.acceptFriend(f.id), why)}>{t('friend.accept')}</Btn><Btn small onClick={() => void api.removeFriend(f.id)}>{t('friend.reject')}</Btn></>}
                  {f.state === 'out' && <Btn small onClick={() => void api.removeFriend(f.id)}>{t('ui.cancel')}</Btn>}
                  {f.state === 'blocked' && <Btn small onClick={() => void api.block(f.id, false)}>{t('friend.unblock')}</Btn>}
                  <IconBtn n="more" label={t('ui.more')} onClick={(e) => userMenu(e, f.id)} />
                </div>
              );
            })}
            {!pick.length && <Empty icon={tab === 'blocked' ? 'shield' : 'users'} title={t(q ? 'friends.noMatch' : tab === 'on' ? 'friends.noneOn' : tab === 'wait' ? 'friends.noneWait' : tab === 'blocked' ? 'friends.noneBlocked' : 'friends.none')} />}
          </>
        )}
      </div>
    </>
  );
}

/** What cannot be left for later: a new version, and the code that saves the account. */
function Pending() {
  const v = versions.value.length ? nextVersion() : undefined;
  if (v) return <div class="pending"><Icon n="download" size={20} /><span>{t('ver.new', { v: v.version })}</span><Btn small kind="primary" onClick={() => void installVersion(v)}>{t('ver.install')}</Btn></div>;
  if (rescuePending()) return <div class="pending"><Icon n="key" size={20} /><span>{t('sec.rescueAsk')}</span><Btn small kind="primary" onClick={openRescue}>{t('sec.rescueShow')}</Btn></div>;
  return null;
}

/** What a new person sees: the three ways of finding someone. */
function FirstSteps() {
  return (
    <div class="first">
      <h2>{t('first.title', { name: userOf(me.value).name })}</h2>
      <p>{t('first.text')}</p>
      <button type="button" class="first-row" onClick={openMyCode}><Icon n="userAdd" size={24} /><span><b>{t('first.code')}</b><small>{t('first.codeText')}</small></span><Icon n="chevRight" size={18} /></button>
      <button type="button" class="first-row" onClick={() => askAddFriend()}><Icon n="key" size={24} /><span><b>{t('first.paste')}</b><small>{t('first.pasteText')}</small></span><Icon n="chevRight" size={18} /></button>
      <button type="button" class="first-row" onClick={askCreate}><Icon n="plus" size={24} /><span><b>{t('first.create')}</b><small>{t('first.createText')}</small></span><Icon n="chevRight" size={18} /></button>
      <button type="button" class="first-row" onClick={() => go({ page: 'nearby' })}><Icon n="radar" size={24} /><span><b>{t('first.nearby')}</b><small>{t('first.nearbyText')}</small></span><Icon n="chevRight" size={18} /></button>
    </div>
  );
}

function Requests() {
  return (
    <>
      <Top icon="inbox" title={t('home.requests')} />
      <div class="page">
        <p class="page-text">{t('request.about')}</p>
        {requests.value.map((s) => (
          <div class="friend" key={s.id} role="button" tabIndex={0} onClick={(e) => { if (!(e.target as Element).closest('button')) go({ space: s.id, ch: 'dm' }); }}>
            {s.peer && <Avatar id={s.peer} size={40} />}
            <div class="friend-text"><b>{spaceName(s)}</b><span>{previewOf(s)}</span></div>
            <Btn small kind="ok" onClick={() => { void api.acceptRequest(s.id, true); go({ space: s.id, ch: 'dm' }); }}>{t('request.accept')}</Btn>
            <Btn small onClick={() => void api.acceptRequest(s.id, false)}>{t('request.ignore')}</Btn>
          </div>
        ))}
        {!requests.value.length && <Empty icon="inbox" title={t('request.none')} />}
      </div>
    </>
  );
}

function NearbyPage() {
  const n = nearby.value;
  const s = settings.value;
  const [busy, setBusy] = useState('');
  const people = (n.people ?? []).filter((p) => p.id !== me.value && !nodes.value.some((x) => x.id === p.id));
  const things = n.things ?? [];
  const nameNear = (p: NearPerson) => userOf(p.id).name || p.name || shortTag(p.id);
  const link = async (p: NearPerson) => {
    setBusy(p.id);
    if (await attempt(api.connectNearby(p.id).then(() => true), why)) toast(t('nearby.linked', { name: nameNear(p) }), 'ok');
    setBusy('');
  };
  return (
    <>
      <Top icon="radar" title={t('home.nearby')}><div class="top-tools"><Btn small icon="refresh" onClick={() => void attempt(api.retryNet(), why)}>{t('net.search')}</Btn></div></Top>
      <div class="page">
        <p class="page-text">{t('nearby.about')}</p>
        <div class="ways">
          <div class={cx('way', s.lan && 'on')}><Icon n="wifi" size={22} /><div><b>{t('link.lan')}</b><span>{t(s.lan ? 'nearby.lanOn' : 'ui.off')}</span></div><Switch on={s.lan} label={t('link.lan')} set={(lan) => void changeSettings({ lan })} /></div>
          <div class={cx('way', s.bluetooth && n.btOn && 'on')}><Icon n="bt" size={22} /><div><b>{t('link.bt')}</b><span>{!s.bluetooth ? t('ui.off') : !n.btHardware ? t('nearby.noBt') : !n.btOn ? t('nearby.btOff') : n.btError === 'bt_permission' ? <button type="button" class="link" onClick={() => phone?.allow('bluetooth')}>{t('nearby.btAsk')}</button> : t('nearby.btOn')}</span></div><Switch on={s.bluetooth} label={t('link.bt')} set={(bluetooth) => void changeSettings({ bluetooth })} /></div>
        </div>
        <Row title={t('nearby.visible')} hint={t('nearby.visibleText')} on={s.visible} set={(visible) => void changeSettings({ visible })} />
        <h4 class="page-count">{t('nearby.people')}<span>{num(people.length)}</span></h4>
        {people.map((p) => {
          const f = friendOf(p.id);
          const isLinked = net.value.links.some((l) => l.user === p.id && p.via.includes(l.kind));
          return (
            <div class="friend" key={p.id}>
              <Avatar id={p.id} size={40} />
              <div class="friend-text"><b>{nameNear(p)}<SureMark id={p.id} /><small>{shortTag(p.id)}</small></b><span>{p.via.map((x) => t(('link.' + x) as Key)).join(' · ')}{p.proximity && ' · ' + t(('nearby.' + p.proximity) as Key)}</span></div>
              {isLinked ? <span class="chip on"><Icon n="check" size={13} />{t('nearby.isLinked')}</span> : <Btn small busy={busy === p.id} onClick={() => void link(p)}>{t('nearby.link')}</Btn>}
              {!f && <Btn small kind="primary" icon="userAdd" onClick={() => void attempt(api.addFriend(p.id, ''), why).then((x) => x && toast(t('friend.sent', { name: nameNear(p) }), 'ok'))}>{t('friend.add')}</Btn>}
              {f?.state === 'friend' && <IconBtn n="chat" label={t('chat.message')} onClick={() => void messageUser(p.id)} />}
            </div>
          );
        })}
        {n.strangers > 0 && <Note><b>{tn('nearby.strangers', n.strangers)}</b><br />{t('nearby.strangersText')}</Note>}
        {!people.length && !n.strangers && <Empty icon="radar" title={t('nearby.none')} text={t('nearby.noneText')} />}
        {things.length > 0 && <details class="more"><summary>{tn('nearby.others', things.length)}</summary><div class="chips">{things.map((d) => <span class="chip" key={d.addr}><Icon n="bt" size={13} />{d.name || d.addr}</span>)}</div></details>}
      </div>
    </>
  );
}

function Explore() {
  const list = boards.value;
  return (
    <>
      <Top icon="explore" title={t('home.explore')}><div class="top-tools"><Btn small onClick={() => askJoin('')}>{t('space.haveCode')}</Btn><Btn small kind="primary" icon="plus" onClick={askCreate}>{t('space.create')}</Btn></div></Top>
      <div class="page">
        <p class="page-text">{t('explore.about')}</p>
        {list.length ? (
          <div class="boards">{list.map((b) => (
            <article class="board" key={b.id}>
              <span class={cx('sico', !b.icon && 'plain')} style={{ width: 52, height: 52, fontSize: 18 }}>{b.icon ? <img src={b.icon} alt="" /> : initials(b.name)}</span>
              <div><h3>{b.name}</h3><p>{b.desc || t('explore.noDesc')}</p><span class="dimmed">{tn('chat.people', b.members)} · {t('explore.by', { name: nameOf(b.by) })}</span></div>
              {b.joined ? <Btn small onClick={() => go({ space: b.id })}>{t('explore.open')}</Btn> : <Btn small kind="ok" onClick={() => askJoin(b.code)}>{t('space.join')}</Btn>}
            </article>
          ))}</div>
        ) : <Empty icon="explore" title={t('explore.none')} text={t('explore.noneText')} />}
      </div>
    </>
  );
}

/** Every way of being reached, said plainly, and who we are linked with. */
export function NetworkPage() {
  const n = net.value;
  const s = settings.value;
  const r = reach.value;
  const o = tor.value;
  const near = nearby.value;
  const count = (k: string) => n.links.filter((l) => l.kind === k).length;
  const ways: { icon: IconName; name: string; state: 'ok' | 'wait' | 'off' | 'bad'; text: string; n: number }[] = [
    { icon: 'tor', name: t('link.tor'), n: count('tor'), state: !s.tor ? 'off' : o.bootstrapped && o.published ? 'ok' : o.error || !o.binaryFound ? 'bad' : 'wait', text: !s.tor ? t('ui.off') : !o.binaryFound ? t('tor.missing') : o.error ? o.error : o.bootstrapped ? t(o.published ? 'tor.ready' : 'tor.almost') : t('tor.starting', { p: o.progress }) },
    { icon: 'globe', name: t('link.net'), n: count('net'), state: !s.direct || s.torOnly ? 'off' : r.publicPort ? 'ok' : r.probing ? 'wait' : 'bad', text: s.torOnly ? t('net.hidden') : !s.direct ? t('ui.off') : r.publicPort ? t('net.open', { addr: `${r.publicIp}:${r.publicPort}` }) : r.probing ? t('net.checking') : t(r.cgnat ? 'net.cgnat' : 'net.closed') },
    { icon: 'wifi', name: t('link.lan'), n: count('lan'), state: s.lan ? 'ok' : 'off', text: t(s.lan ? 'nearby.lanOn' : 'ui.off') },
    { icon: 'bt', name: t('link.bt'), n: count('bt'), state: !s.bluetooth ? 'off' : near.btOn ? 'ok' : 'bad', text: !s.bluetooth ? t('ui.off') : !near.btHardware ? t('nearby.noBt') : t(near.btOn ? 'nearby.btOn' : 'nearby.btOff') },
  ];
  return (
    <>
      <Top icon="mesh" title={t('home.network')}><div class="top-tools"><Btn small icon="refresh" onClick={() => void attempt(api.retryNet(), why)}>{t('net.retry')}</Btn><Btn small icon="gear" onClick={() => openSettings('network')}>{t('set.title')}</Btn></div></Top>
      <div class="page">
        <p class="page-text">{t('net.about')}</p>
        <div class="ways">{ways.map((w) => <div key={w.name} class={cx('way', w.state)}><Icon n={w.icon} size={22} /><div><b>{w.name}</b><span>{w.text}</span></div>{w.n > 0 && <strong>{num(w.n)}</strong>}<i class="lamp" /></div>)}</div>
        {!linked.value.length && <Note>{t('net.alone')}</Note>}
        <h4 class="page-count">{t('net.links')}<span>{num(n.links.length)}</span></h4>
        {n.links.map((l) => {
          const k = linkName[l.kind] ?? linkName.mesh;
          return <div class="friend" key={l.user + (l.device ?? '') + l.kind} onContextMenu={(e) => userMenu(e, l.user)}><Avatar id={l.user} size={36} status /><div class="friend-text"><b>{linkLabel(l)}<small>{userOf(l.user).tag}</small></b><span>{l.user === me.value ? t('set.devices') + ' · ' : nodes.value.some((x) => x.id === l.user) ? t('set.node') + ' · ' : ''}{t('net.since', { t: ago(l.since) })}</span></div><span class={cx('chip', 'link-' + l.kind)}><Icon n={k.icon} size={13} />{t(k.key)}{l.rtt > 0 && <small>{l.rtt} ms</small>}</span></div>;
        })}
        <dl class="facts"><div><dt>{t('net.around')}</dt><dd>{num(n.around)}</dd></div><div><dt>{t('net.mail')}</dt><dd>{num(n.mail)}</dd></div><div><dt>{t('net.pending')}</dt><dd>{num(n.pending)}</dd></div><div><dt>{t('net.nearby')}</dt><dd>{num(n.near)}</dd></div><div><dt>{t('net.kept')}</dt><dd>{num(n.kept)}{n.keptBytes > 0 && ` · ${bytes(n.keptBytes)}`}</dd></div><div><dt>{t('net.relayed')}</dt><dd>{num(n.relayed)}</dd></div><div><dt>{t('net.saved')}</dt><dd>{num(n.saved)}</dd></div><div><dt>{t('net.port')}</dt><dd>{n.port}</dd></div></dl>
      </div>
    </>
  );
}

/** The left column at home: pages and conversations. */
export function HomeSide() {
  const v = view.value;
  const waiting = requests.value.length;
  return (
    <>
      <div class="side-pages">
        {pages.map((p) => <button type="button" key={p.id} class={cx('chan', !v.space && v.page === p.id && 'on')} onClick={() => go({ page: p.id })}><Icon n={p.icon} size={20} /><span>{t(p.key)}</span>{p.id === 'friends' && incoming.value.length > 0 && <b class="badge">{incoming.value.length}</b>}{p.id === 'network' && linked.value.length > 0 && <small>{linked.value.length}</small>}</button>)}
        {waiting > 0 && <button type="button" class={cx('chan', !v.space && v.page === 'requests' && 'on')} onClick={() => go({ page: 'requests' })}><Icon n="inbox" size={20} /><span>{t('home.requests')}</span><b class="badge">{waiting}</b></button>}
      </div>
      <DMList />
    </>
  );
}
function DMList() {
  const v = view.value;
  return (
    <div class="side-list">
      <div class="cat"><span>{t('dm.title')}</span><IconBtn n="plus" size={16} label={t('dm.new')} onClick={askNewDM} /></div>
      {dms.value.map((s) => {
        const u = s.peer ? userOf(s.peer) : null;
        const c = s.channels[0];
        const muted = isMuted(s);
        const unread = !!c?.n && !muted;
        const live = (voice.value[s.id] ?? []).length > 0;
        return (
          <button type="button" key={s.id} class={cx('chan', 'dm', v.space === s.id && 'on', unread && 'unread', muted && 'muted')} onClick={() => go({ space: s.id, ch: 'dm' })} onContextMenu={(e) => placeMenu(e, s, c)}>
            {u ? <Avatar id={u.id} size={32} status /> : <SpaceIcon id={s.id} size={32} />}
            <span class="dm-text"><b>{spaceName(s)}</b><small>{live ? t('call.live') : previewOf(s) || (u ? u.text || statusText(u.status) : tn('chat.people', s.members.length))}</small></span>
            {live && <Icon n="phone" size={15} class="green" />}{!!c?.pings && !muted && <b class="badge">{c.pings}</b>}
          </button>
        );
      })}
      {!dms.value.length && <p class="side-none">{t('dm.none')}</p>}
    </div>
  );
}
