import { signal } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, windowed } from '../api';
import { ios, phone } from '../phone';
import { clock, num, t, tn, why, type Key } from '../i18n';
import { Icon, type IconName } from '../icons';
import {
  allSpaces, membersShown, toggleMembers, channelOf, dmCh, dms, drawer, folders, go, goBack, goForward, has, incoming, isMuted, me, nameOf, nearby, linked, orderedChannels, patchUI, rail, reach,
  requests, settings, side, spaceOf, tor, totalPings, ui, unreadOf, userOf, vault, view, voice, changeSettings,
} from '../store';
import { look } from '../theme';
import { P, type ChannelView, type Folder, type Space } from '../types';
import { call, preset, toggleDeaf, toggleMute } from '../voice';
import { CallDock, VoiceList, enterVoice } from './calls';
import { ChatView, chanIcon, notifyItems, placeMenu } from './chat';
import { ThreadList } from './threads';
import { PlansLine, askPlan, mayPlan, openPlans } from './plans';
import { canManage, openCommunity } from './community';
import { Home, HomeSide } from './home';
import { openInbox } from './inbox';
import { Avatar, Badge, Btn, Dialog, Field, IconBtn, Input, SpaceIcon, attempt, copyText, cx, openMenu, openModal, openPop, spaceName, useTick } from './kit';
import { linkName, openMe, openMyCode, openProfile, statusText } from './people';
import { askCreate, askJoin, askLeave, askNewDM, editChannel, isOwner, newChannel, openInvite } from './places';
import { askWays } from './trust';
import { ColorPick, openSettings } from './settings';
import { openSwitcher } from './switcher';
import { exportChat } from './export';
import { searchHere } from './search';

// The window: title bar, communities, channels, our card and the place we are in

export function Shell() {
  const v = view.value;
  const l = look.value;
  useEffect(() => { askWays(); if (settings.peek().notify) phone?.allow('notices'); }, []);
  return (
    <div class={cx('shell', drawer.value && 'drawer-open')}>
      {!ios && <TitleBar />}
      {l === 'irc' && <IrcTools />}
      <div class="body">
        <div class="left">
          <div class="left-top"><Rail /><Side /></div>
          <CallDock />
          <MeCard />
        </div>
        <div class="veil" onClick={() => (drawer.value = false)} />
        {v.space ? <ChatView /> : <Home />}
      </div>
      {!ios && (l === 'retro' || l === 'irc') && <Footer />}
    </div>
  );
}

const WinButtons = () => (
  <div class="winbtns">
    <button type="button" aria-label={t('win.min')} onClick={() => void api.winMin()}><Icon n="min" size={15} /></button>
    <button type="button" aria-label={t('win.max')} onClick={() => void api.winMax()}><Icon n="square" size={12} /></button>
    <button type="button" class="shut" aria-label={t('ui.close')} onClick={() => void api.winClose()}><Icon n="close" size={16} /></button>
  </div>
);
/** The bar of the windows without session: only the name and the buttons. */
export const BareBar = ({ quiet }: { quiet?: boolean }) => <header class="titlebar bare" onDblClick={() => void api.winMax()}>{!quiet && !ios && <Wordmark />}<span class="title-gap" />{windowed() && <WinButtons />}</header>;

export const Wordmark = () => {
  const l = look.value;
  return <span class="wordmark"><img src={l === 'retro' ? './logos/vholta-wordmark.png' : './logos/vholta-modern-wordmark.png'} alt="Vholta" draggable={false} /></span>;
};

function TitleBar() {
  const s = spaceOf(view.value.space);
  const c = channelOf(s, view.value.ch);
  const pings = incoming.value.length + requests.value.length;
  const title = s ? (s.kind === 'community' ? `${s.name}${c ? ' · #' + c.name : ''}` : spaceName(s)) : t('app.home');
  return (
    <header class="titlebar" onDblClick={(e) => { if (!(e.target as Element).closest('button')) void api.winMax(); }}>
      {!ios && <Wordmark />}
      <span class="title-nav"><IconBtn n="back" size={16} side="bottom" label={t('ui.back')} onClick={goBack} /><IconBtn n="forward" size={16} side="bottom" label={t('ui.forward')} onClick={goForward} /></span>
      <span class="title-gap title-where">{title}</span>
      <NetChip />
      <IconBtn n="inbox" size={17} side="bottom" label={t('inbox.title')} badge={pings} onClick={(e) => openInbox(e.currentTarget)} />
      {windowed() && <WinButtons />}
    </header>
  );
}

type Way = { id: string; icon: IconName; state: 'ok' | 'wait' | 'off' | 'bad' };
function ways(): Way[] {
  const s = settings.value;
  const o = tor.value;
  const r = reach.value;
  const n = nearby.value;
  return [
    { id: 'tor', icon: 'tor', state: !s.tor ? 'off' : o.bootstrapped && o.published ? 'ok' : o.error || !o.binaryFound ? 'bad' : 'wait' },
    { id: 'net', icon: 'globe', state: !s.direct || s.torOnly ? 'off' : r.publicPort ? 'ok' : r.probing ? 'wait' : 'bad' },
    { id: 'lan', icon: 'wifi', state: s.lan ? 'ok' : 'off' },
    { id: 'bt', icon: 'bt', state: !s.bluetooth ? 'off' : n.btOn ? 'ok' : 'bad' },
  ];
}
/** What the app is doing on the network, always in sight: a lamp for each way and the people linked. */
function NetChip() {
  const n = linked.value.length;
  return (
    <button type="button" class="netchip" data-tip={t('net.chip')} data-side="bottom" aria-label={t('net.chip')} onClick={(e) => openPop(e.currentTarget, (close) => <NetPop close={close} />, 'bottom', 'end')}>
      {ways().map((w) => <span key={w.id} class={cx('lamp-ico', w.state)}><Icon n={w.icon} size={14} /></span>)}
      <b>{num(n)}</b>
    </button>
  );
}
function NetPop({ close }: { close: () => void }) {
  const list = linked.value;
  return (
    <div class="netpop">
      <h3>{t('home.network')}</h3>
      <div class="netpop-ways">{ways().map((w) => <div key={w.id} class={w.state}><Icon n={w.icon} size={17} /><span>{t(linkName[w.id].key)}</span><em>{t(('way.' + (w.id === 'net' && w.state === 'bad' ? 'closed' : w.state)) as Key)}{w.id === 'tor' && w.state === 'wait' ? ` ${tor.value.progress}%` : ''}</em></div>)}</div>
      <p>{list.length ? tn('net.linked', list.length) : t('net.alone')}</p>
      {list.slice(0, 6).map((l) => <div class="netpop-user" key={l.user}><Avatar id={l.user} size={22} /><span>{nameOf(l.user)}</span><em><Icon n={(linkName[l.kind] ?? linkName.mesh).icon} size={13} />{l.rtt > 0 ? l.rtt + ' ms' : ''}</em></div>)}
      <Btn wide small onClick={() => { close(); go({ page: 'network' }); }}>{t('net.details')}</Btn>
    </div>
  );
}

// Communities

const drag = signal<{ id: string; from: 'rail' | string } | null>(null);
const dropAt = signal(''); // "before:id", "in:id"

function saveRail(r: string[], f: Folder[]): void {
  const live = f.filter((x) => x.ids.length > 1);
  const out: string[] = [];
  for (const id of r) { // a folder left with one community goes back to being that community
    const old = f.find((x) => x.id === id);
    if (!old) out.push(id);
    else if (old.ids.length > 1) out.push(id);
    else out.push(...old.ids);
  }
  rail.value = [...new Set(out)];
  folders.value = live;
  void api.setRail(rail.peek(), live);
}
function moveTo(target: string, how: 'before' | 'in' | 'end'): void {
  const d = drag.peek();
  drag.value = null;
  dropAt.value = '';
  if (!d || d.id === target) return;
  let r = rail.peek().filter((x) => x !== d.id);
  let f = folders.peek().map((x) => ({ ...x, ids: x.ids.filter((y) => y !== d.id) }));
  const isFolder = f.some((x) => x.id === d.id);
  if (how === 'end') r.push(d.id);
  else if (how === 'in' && !isFolder) {
    const into = f.find((x) => x.id === target);
    if (into) into.ids.push(d.id);
    else {
      const nf: Folder = { id: 'f' + Date.now().toString(36), name: '', ids: [target, d.id], open: true };
      f = [...f, nf];
      r = r.map((x) => (x === target ? nf.id : x));
    }
  } else {
    const inside = f.find((x) => x.ids.includes(target));
    if (inside && !isFolder) inside.ids.splice(inside.ids.indexOf(target), 0, d.id);
    else r.splice(Math.max(0, r.indexOf(inside?.id ?? target)), 0, d.id);
  }
  saveRail(r, f);
}
const dragProps = (id: string, from: string) => ({
  draggable: true,
  onDragStart: (e: DragEvent) => { drag.value = { id, from }; e.dataTransfer!.effectAllowed = 'move'; },
  onDragEnd: () => { drag.value = null; dropAt.value = ''; },
  onDragOver: (e: DragEvent) => {
    if (!drag.peek() || drag.peek()!.id === id) return;
    e.preventDefault();
    const r = (e.currentTarget as Element).getBoundingClientRect();
    dropAt.value = (e.clientY - r.top < r.height * 0.35 ? 'before:' : 'in:') + id;
  },
  onDragLeave: () => { if (dropAt.peek().endsWith(id)) dropAt.value = ''; },
  onDrop: (e: DragEvent) => { e.preventDefault(); e.stopPropagation(); moveTo(id, dropAt.peek().startsWith('before') ? 'before' : 'in'); },
});

function Rail() {
  const v = view.value;
  const inFolder = new Set(folders.value.flatMap((f) => f.ids));
  const missing = allSpaces().filter((s) => s.kind === 'community' && !rail.value.includes(s.id) && !inFolder.has(s.id)).map((s) => s.id);
  const talk = dms.value.filter((s) => { const u = unreadOf(s); return u.pings > 0 && v.space !== s.id; });
  const home = !v.space || spaceOf(v.space)?.kind !== 'community';
  const pend = incoming.value.length + requests.value.length;
  return (
    <nav class="rail" aria-label={t('app.spaces')} onDragOver={(e) => drag.peek() && e.preventDefault()} onDrop={() => moveTo('', 'end')}>
      <div class={cx('rail-item', home && 'on')}>
        <button type="button" class="sico home" aria-label={t('app.home')} data-tip={t('app.home')} data-side="right" onClick={() => go({ page: 'friends' }, true, true)}><Icon n="chat" size={24} /></button>
        {pend > 0 && <Badge n={pend} />}
      </div>
      {talk.map((s) => <div class="rail-item" key={s.id}><button type="button" class="rail-dm" aria-label={spaceName(s)} data-tip={spaceName(s)} data-side="right" onClick={() => go({ space: s.id, ch: dmCh })} onContextMenu={(e) => placeMenu(e, s, s.channels[0])}><SpaceIcon id={s.id} size={46} /></button><Badge n={unreadOf(s).pings} /></div>)}
      <i class="rail-line" />
      {[...rail.value, ...missing].map((id) => { const f = folders.value.find((x) => x.id === id); return f ? <FolderIcon key={id} f={f} /> : <RailIcon key={id} id={id} />; })}
      <button type="button" class="sico add" aria-label={t('space.add')} data-tip={t('space.add')} data-side="right" onClick={(e) => openMenu(e.currentTarget, [{ label: t('space.create'), icon: 'plus', run: askCreate }, { label: t('space.haveCode'), icon: 'key', run: () => askJoin('') }, { label: t('home.explore'), icon: 'explore', run: () => go({ page: 'explore' }) }], 'right')}><Icon n="plus" size={22} /></button>
      <button type="button" class={cx('sico add', !v.space && v.page === 'explore' && 'on')} aria-label={t('home.explore')} data-tip={t('home.explore')} data-side="right" onClick={() => go({ page: 'explore' })}><Icon n="explore" size={22} /></button>
    </nav>
  );
}
function RailIcon({ id, inside }: { id: string; inside?: boolean }) {
  const s = spaceOf(id);
  if (!s || s.kind !== 'community') return null;
  const on = view.value.space === id;
  const u = unreadOf(s);
  const talks = (voice.value[id] ?? []).length > 0;
  const mark = dropAt.value === 'before:' + id ? 'drop-before' : dropAt.value === 'in:' + id ? 'drop-in' : '';
  return (
    <div class={cx('rail-item', on && 'on', !on && u.dot && 'unread', mark, inside && 'inside')} {...dragProps(id, 'rail')}>
      <button type="button" class="rail-sp" aria-label={s.name} aria-current={on ? 'page' : undefined} data-tip={s.name} data-side="right" onClick={() => go({ space: id }, true, true)} onContextMenu={(e) => spaceMenu(e, s)}><SpaceIcon id={id} size={46} /></button>
      {u.pings > 0 && <Badge n={u.pings} />}
      {talks && <span class="rail-voice"><Icon n="volume" size={12} /></span>}
      {s.joining && <span class="rail-voice wait"><Icon n="load" size={12} class="spin" /></span>}
    </div>
  );
}
function FolderIcon({ f }: { f: Folder }) {
  const list = f.ids.map((x) => spaceOf(x)).filter((x): x is Space => !!x);
  if (!list.length) return null;
  const on = list.some((s) => s.id === view.value.space);
  const pings = list.reduce((n, s) => n + unreadOf(s).pings, 0);
  const dot = list.some((s) => unreadOf(s).dot);
  const name = f.name || list.map((s) => s.name).join(', ');
  const open = () => { const next = folders.peek().map((x) => (x.id === f.id ? { ...x, open: !x.open } : x)); folders.value = next; void api.setRail(rail.peek(), next); };
  const mark = dropAt.value === 'before:' + f.id ? 'drop-before' : dropAt.value === 'in:' + f.id ? 'drop-in' : '';
  return (
    <div class={cx('folder', f.open && 'open')} style={f.color ? { '--fold': f.color } : undefined}>
      <div class={cx('rail-item', on && !f.open && 'on', dot && !on && 'unread', mark)} {...dragProps(f.id, 'rail')}>
        <button type="button" class="sico fold" aria-expanded={!!f.open} aria-label={name} data-tip={name} data-side="right" onClick={open} onContextMenu={(e) => openMenu(e, [{ label: t('folder.edit'), icon: 'edit', run: () => editFolder(f) }, { label: t('folder.break'), icon: 'folder', run: () => saveRail(rail.peek().flatMap((x) => (x === f.id ? f.ids : [x])), folders.peek().filter((x) => x.id !== f.id)) }])}>
          {f.open ? <Icon n="folder" size={22} /> : list.slice(0, 4).map((s) => <SpaceIcon key={s.id} id={s.id} size={18} />)}
        </button>
        {pings > 0 && !f.open && <Badge n={pings} />}
      </div>
      {f.open && f.ids.map((x) => <RailIcon key={x} id={x} inside />)}
    </div>
  );
}
function editFolder(f: Folder) {
  const Box = ({ close }: { close: () => void }) => {
    const [name, setName] = useState(f.name);
    const [color, setColor] = useState(f.color ?? '');
    const ok = () => { saveRail(rail.peek(), folders.peek().map((x) => (x.id === f.id ? { ...x, name: name.trim(), color } : x))); close(); };
    return <Dialog title={t('folder.edit')} size="s" onClose={close} onSubmit={ok} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit">{t('ui.save')}</Btn></>}><Field label={t('folder.name')}><Input value={name} set={setName} maxLength={40} /></Field><div class="field"><span class="field-label">{t('role.color')}</span><ColorPick value={color} set={setColor} none={t('ui.none')} /></div></Dialog>;
  };
  openModal((close) => <Box close={close} />);
}

export function spaceMenu(e: MouseEvent | Element, s: Space): void {
  openMenu(e, [
    { label: t('chat.markRead'), icon: 'check', off: !unreadOf(s).dot && !unreadOf(s).pings, run: () => void api.markRead(s.id, '') },
    has(s.perms, P.invite) && { label: t('space.invite'), icon: 'userAdd', run: () => openInvite(s) },
    ...notifyItems(s).slice(0, 1),
    { label: t('notify.title'), icon: 'bell', sub: notifyItems(s).slice(2) },
    { sep: true },
    { label: t('plan.title'), icon: 'plan', run: () => openPlans(s) },
    mayPlan(s) && { label: t('plan.new'), icon: 'plus', run: () => askPlan(s) },
    { sep: true },
    canManage(s) && { label: t('com.title'), icon: 'gear', run: () => openCommunity(s.id) },
    has(s.perms, P.channels) && { label: t('ch.new'), icon: 'plus', run: () => newChannel(s) },
    has(s.perms, P.channels) && { label: t('ch.newCategory'), icon: 'folderAdd', run: () => newChannel(s, '', 'category') },
    !canManage(s) && { label: t('com.people'), icon: 'users', run: () => openCommunity(s.id, 'members') },
    s.rules && { label: t('com.rules'), icon: 'log', run: () => showRules(s) },
    { sep: true },
    { label: t('member.nick'), icon: 'edit', off: !has(s.perms, P.nick), run: () => openProfile(me.value, new DOMRect(innerWidth / 2, innerHeight / 3, 0, 0), s) },
    !isOwner(s) && { label: t('space.leave'), icon: 'leave', danger: true, run: () => void askLeave(s) },
  ], 'bottom', 'start');
}
function showRules(s: Space) {
  openModal((close) => <Dialog title={t('com.rules')} sub={s.name} onClose={close}><p class="dlg-text rules">{s.rules}</p></Dialog>);
}

// Channels

function Side() {
  const s = spaceOf(view.value.space);
  const community = s?.kind === 'community' ? s : null;
  return (
    <aside class="side">
      {community ? <CommunitySide s={community} /> : (
        <>
          <button type="button" class="side-find" onClick={openSwitcher}><Icon n="search" size={15} /><span>{t('find.title')}</span>{!ios && <kbd>Ctrl K</kbd>}</button>
          <div class="side-scroll"><HomeSide /></div>
        </>
      )}
    </aside>
  );
}

function CommunitySide({ s }: { s: Space }) {
  const list = orderedChannels(s);
  const closed = ui.value.closed;
  const manage = has(s.perms, P.channels);
  const [over, setOver] = useState('');
  const moving = useRef<ChannelView | null>(null);
  const toggle = (id: string) => patchUI({ closed: { ...ui.peek().closed, [id]: !ui.peek().closed[id] } });
  const drop = (on: ChannelView) => {
    const c = moving.current;
    moving.current = null;
    setOver('');
    if (!c || c.id === on.id) return;
    const isCat = c.type === 'category';
    let next = list.filter((x) => x.id !== c.id && !(isCat && x.parent === c.id));
    const moved = isCat ? [c, ...list.filter((x) => x.parent === c.id)] : [{ ...c, parent: on.type === 'category' ? on.id : on.parent }];
    let at = next.findIndex((x) => x.id === on.id);
    if (isCat && on.parent) at = next.findIndex((x) => x.id === on.parent);
    if (!isCat && on.type === 'category') at++;
    else if (!isCat && list.indexOf(c) < list.indexOf(on) && c.parent === on.parent) at++;
    next.splice(at, 0, ...moved);
    void attempt(api.orderChannels(s.id, next.map((x, i) => ({ id: x.id, p: x.parent ?? '', o: i }))), why);
  };
  return (
    <>
      <button type="button" class={cx('side-head', s.banner && 'has-banner')} style={s.banner ? { backgroundImage: `linear-gradient(#0000008c, #00000026 60%), url(${s.banner})` } : undefined} onClick={(e) => spaceMenu(e.currentTarget, s)}>
        <h2>{s.name}</h2><Icon n="chevDown" size={18} />
      </button>
      <div class="side-scroll" onContextMenu={(e) => { if (e.target === e.currentTarget) spaceMenu(e, s); }}>
        <PlansLine s={s} />
        {list.map((c) => {
          if (c.type === 'category') {
            const shut = closed[c.id];
            const inside = list.filter((x) => x.parent === c.id);
            if (!inside.length && !manage) return null;
            return (
              <div key={c.id} class={cx('cat', shut && 'shut', over === c.id && 'drop-before')} draggable={manage} onDragStart={() => (moving.current = c)} onDragOver={(e) => { if (moving.current) { e.preventDefault(); setOver(c.id); } }} onDragEnd={() => setOver('')} onDrop={() => drop(c)} onContextMenu={(e) => placeMenu(e, s, c)}>
                <button type="button" aria-expanded={!shut} onClick={() => toggle(c.id)}><Icon n={shut ? 'chevRight' : 'chevDown'} size={13} /><span>{c.name}</span></button>
                {manage && <IconBtn n="plus" size={16} label={t('ch.new')} onClick={() => newChannel(s, c.id)} />}
              </div>
            );
          }
          const on = view.value.ch === c.id;
          if (c.parent && closed[c.parent] && !on && !c.n && !c.threads?.some((x) => x.unread) && !(voice.value[s.id] ?? []).some((v) => v.ch === c.id)) return null;
          const quiet = c.notify === 'none' || isMuted(s);
          return (
            <div key={c.id} class={cx(over === c.id && 'drop-before')} draggable={manage} onDragStart={() => (moving.current = c)} onDragOver={(e) => { if (moving.current) { e.preventDefault(); setOver(c.id); } }} onDragEnd={() => setOver('')} onDrop={() => drop(c)}>
              <div class={cx('chan-row', on && 'on')}>
                <button type="button" class={cx('chan', on && 'on', !!c.n && !quiet && 'unread', quiet && 'muted')} aria-current={on ? 'page' : undefined} onClick={() => go({ space: s.id, ch: c.id })} onDblClick={() => c.type === 'voice' && void enterVoice(s, c)} onContextMenu={(e) => placeMenu(e, s, c)}>
                  <Icon n={chanIcon(c)} size={18} /><span>{c.name}</span>
                  {!!c.pings && <Badge n={c.pings} />}
                </button>
                {c.type === 'voice' && call.value?.ch !== c.id && has(c.perms, P.connect) && <IconBtn n="phone" size={16} class="chan-act" label={t('call.join')} onClick={() => { go({ space: s.id, ch: c.id }); void enterVoice(s, c); }} />}
                {has(c.perms, P.channels) && <IconBtn n="gear" size={16} class="chan-act" label={t('ch.edit')} onClick={() => editChannel(s, c)} />}
              </div>
              {c.type === 'voice' && <VoiceList s={s} c={c} />}
              <ThreadList s={s} c={c} />
            </div>
          );
        })}
      </div>
    </>
  );
}

function MeCard() {
  const u = userOf(me.value);
  const c = call.value ?? preset.value;
  return (
    <section class="mecard">
      <button type="button" class="mecard-who" onClick={(e) => openMe(e.currentTarget)} aria-label={t('me.menu')}>
        <Avatar id={me.value} size={36} status talking={false} />
        <span><b>{u.name || '…'}</b><small>{u.text || statusText(u.status)}</small></span>
      </button>
      {(!ios || call.value) && <>
        <IconBtn n={c.muted || c.deaf ? 'micOff' : 'mic'} size={19} danger={c.muted || c.deaf} label={t(c.muted ? 'call.unmute' : 'call.mute')} onClick={toggleMute} />
        <IconBtn n={c.deaf ? 'phonesOff' : 'phones'} size={19} danger={c.deaf} label={t(c.deaf ? 'call.undeafen' : 'call.deafen')} onClick={toggleDeaf} />
      </>}
      {!call.value && vault.value.password && <IconBtn n="lock" size={18} label={t('lock.now')} onClick={() => void api.lock()} />}
      <IconBtn n="gear" size={19} label={t('set.title')} onClick={() => openSettings()} />
    </section>
  );
}

const since = Date.now();
function Footer() {
  useTick(30000);
  return (
    <footer class="foot">
      <span>{t('foot.as')} <b>{userOf(me.value).name}</b></span>
      <span class="foot-code">{userOf(me.value).tag}</span>
      <span class="foot-gap" />
      <span>{tn('net.linked', linked.value.length)}</span>
      <span>{t('foot.time', { t: tn('time.minutes', Math.max(1, Math.floor((Date.now() - since) / 60000))) })}</span>
      <span>{clock(Date.now())}</span>
    </footer>
  );
}

// The IRC look keeps its menu bar, its tools and its tabs

function IrcTools() {
  const [expanded, setExpanded] = useState(false);
  const v = view.value;
  const s = spaceOf(v.space);
  const menus: { name: Key; items: () => Parameters<typeof openMenu>[1] }[] = [
    { name: 'irc.file', items: () => [
      { label: t('space.create'), run: askCreate }, { label: t('space.haveCode'), run: () => askJoin('') }, { label: t('dm.new'), run: askNewDM }, { sep: true },
      !!s && { label: t('export.title'), run: () => exportChat(s, v.ch) }, vault.value.password && { label: t('lock.now'), run: () => void api.lock() }, !ios && { sep: true }, !ios && { label: t('set.quit'), run: () => void api.quit() },
    ] },
    { name: 'irc.tools', items: () => [{ label: t('set.title'), run: () => openSettings() }, { label: t('home.network'), run: () => go({ page: 'network' }) }, { label: t('home.nearby'), run: () => go({ page: 'nearby' }) }, { label: t('search.title'), off: !v.space, run: searchHere }, { label: t('find.title'), run: openSwitcher }] },
    { name: 'irc.dcc', items: () => [{ label: t('friend.myCode'), run: openMyCode }, ...dms.value.slice(0, 10).map((d) => ({ label: spaceName(d), run: () => go({ space: d.id, ch: dmCh }) }))] },
    { name: 'irc.commands', items: () => ['/me', '/msg', '/nick', '/topic', '/roll', '/poll', '/help'].map((x) => ({ label: x, off: !v.space, run: () => void import('./composer').then((m) => m.writeIn(x + ' ')) })) },
    { name: 'irc.window', items: () => [{ label: t('irc.members'), check: true, on: membersShown.value, run: toggleMembers }, { label: t('look.top'), check: true, on: settings.value.onTop, run: () => void changeSettings({ onTop: !settings.peek().onTop }) }, { sep: true }, { label: t('win.min'), run: () => void api.winMin() }, { label: t('win.max'), run: () => void api.winMax() }, { label: t('irc.closeTabs'), run: () => patchUI({ tabs: [] }) }] },
    { name: 'irc.help', items: () => [!ios && { label: t('set.keys'), run: () => openSettings('keys') }, { label: t('set.about'), run: () => openSettings('about') }, { label: t('me.copyId'), run: () => void copyText(me.value) }] },
  ];
  const tool = (n: IconName, label: string, run: () => void, on = false) => <IconBtn n={n} label={label} side="bottom" active={on} onClick={run} />;
  const tabs = ui.value.tabs.map((k) => ({ k, s: spaceOf(k.split('/')[0]), ch: k.split('/')[1] })).filter((x) => x.s && (x.s.kind !== 'community' || channelOf(x.s, x.ch)));
  const order = [...tabs].sort((a, b) => a.k.localeCompare(b.k));
  return (
    <div class={cx('irc-tools', expanded && 'expanded')}>
      {ios && (
        <button type="button" class="irc-toggle" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
          {t('irc.tools')} <Icon n="chevDown" size={16} />
        </button>
      )}
      <div class="irc-menu" role="menubar">{menus.filter((m) => !ios || m.name !== 'irc.window').map((m) => <button type="button" role="menuitem" key={m.name} onClick={(e) => openMenu(e.currentTarget, m.items())}>{t(m.name)}</button>)}</div>
      <div class="irc-bar" role="toolbar">
        {tool('users', t('home.friends'), () => go({ page: 'friends' }), !v.space && v.page === 'friends')}{tool('explore', t('home.explore'), () => go({ page: 'explore' }), v.page === 'explore')}{tool('radar', t('home.nearby'), () => go({ page: 'nearby' }), v.page === 'nearby')}
        <i />{tool('plus', t('space.create'), askCreate)}{tool('at', t('friend.myCode'), openMyCode)}{tool('chat', t('dm.new'), askNewDM)}
        <i />{tool('search', t('search.title'), searchHere, side.value === 'search')}{tool('pin', t('chat.pins'), () => { if (v.space) side.value = side.peek() === 'pins' ? '' : 'pins'; }, side.value === 'pins')}{tool('list', t('irc.members'), toggleMembers, membersShown.value && !side.value)}
        <i />{tool('gear', t('set.title'), () => openSettings())}
      </div>
      <div class="irc-tabs" role="tablist">
        {order.map(({ k, s: sp, ch }) => {
          const c = channelOf(sp!, ch);
          const on = v.space === sp!.id && v.ch === ch;
          return (
            <span key={k} class={cx('irc-tab', on && 'on', !!c?.n && !on && 'unread')} role="tab" aria-selected={on}>
              <button type="button" onClick={() => go({ space: sp!.id, ch })} onAuxClick={(e) => e.button === 1 && dropTab(k)}>{sp!.kind === 'community' ? '#' + c!.name : spaceName(sp!)}</button>
              <button type="button" class="irc-x" aria-label={t('ui.close')} onClick={() => dropTab(k)}><Icon n="close" size={12} /></button>
            </span>
          );
        })}
      </div>
    </div>
  );
}
function dropTab(k: string): void {
  const left = ui.peek().tabs.filter((x) => x !== k);
  patchUI({ tabs: left });
  if (k === view.peek().space + '/' + view.peek().ch) {
    const [sp, ch] = (left[0] ?? '').split('/');
    go(sp ? { space: sp, ch } : { page: 'friends' });
  }
}

/** Unread things also show in the title of the window, for the task bar. */
export function useTitle(): void {
  const n = totalPings.value;
  useEffect(() => { document.title = n ? `(${n}) Vholta` : 'Vholta'; }, [n]);
}
