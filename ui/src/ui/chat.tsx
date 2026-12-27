import { signal } from '@preact/signals';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { hooks, ios, phone } from '../phone';
import { api } from '../api';
import { num, t, tn, why } from '../i18n';
import { Icon } from '../icons';
import { Line } from '../md';
import {
  channelOf, dmCh, drawer, go, membersShown, toggleMembers, friendOf, has, isMuted, levelOf, me, roomOf, side, spaceOf, splitRoom, syncing, thread, userOf, view, type Room,
} from '../store';
import { look } from '../theme';
import { P, type ChannelView, type Msg, type Space } from '../types';
import { addFiles } from '../upload';
import { CallStage, inCallHere, startCall } from './calls';
import { Composer, Typing, writeIn } from './composer';
import { Avatar, Btn, Empty, IconBtn, SpaceIcon, attempt, cx, openMenu, openModal, spaceName, type MenuItem } from './kit';
import { DayLine, Found, MessageRow, NewLine, editing, follows, isSystem, mayEdit, mayWrite } from './message';
import { LinkChip, Members, addFriend, openProfile, spanName, userMenu } from './people';
import { openPlans } from './plans';
import { reader } from './reader';
import { InboxButton } from './inbox';
import { SearchPanel, search } from './search';
import { askAddPeople, askGroup, askLeave, editChannel, newChannel, openInvite } from './places';
import { SureMark } from './trust';
import { exportChat } from './export';
import { openCommunity } from './community';
import { ForumView, ThreadPanel, ThreadsPanel } from './threads';

export const focused = signal(!phone && document.hasFocus());
if (phone) hooks.seen = (on) => (focused.value = on); // the page goes on without a screen and cannot tell
else {
  window.addEventListener('focus', () => (focused.value = true));
  window.addEventListener('blur', () => (focused.value = false));
}

export function ChatView() {
  const { space, ch } = view.value;
  const s = spaceOf(space);
  const c = channelOf(s, ch);
  const [over, setOver] = useState(false);
  if (!s) return null;
  if (s.joining) return <Waiting s={s} />;
  if (!c) {
    const make = has(s.perms, P.channels);
    return (
      <main class="main"><div class="chat-col"><Empty icon="hash" title={t('chat.noChannels')} text={t(make ? 'chat.noChannelsMake' : 'chat.noChannelsText')}>
        {make && <Btn kind="primary" icon="plus" onClick={() => newChannel(s)}>{t('ch.new')}</Btn>}
      </Empty></div></main>
    );
  }
  const people = s.kind !== 'dm' && membersShown.value;
  const attach = c.type !== 'forum' && has(c.perms, P.attach) && mayWrite(s, ch);
  const open = side.value === 'thread' && thread.value?.space === s.id && splitRoom(thread.value.room)[0] === ch ? thread.value.room : '';
  const calling = inCallHere(s.id, ch);
  return (
    <main class="main chat" data-kind={s.kind} onDragEnter={(e) => attach && e.dataTransfer?.types.includes('Files') && setOver(true)}>
      <Header s={s} c={c} />
      <div class="chat-row">
        <div class="chat-col">
          {(c.type === 'voice' || calling) && <CallStage s={s} c={c} />}
          {c.type === 'forum' ? <ForumView key={space + ch} s={s} c={c} /> : <Messages key={space + ch} s={s} c={c} room={c.id} n={c.n} pings={c.pings} />}
        </div>
        {side.value === 'search' ? <SearchPanel s={s} /> : side.value === 'pins' ? <Pins s={s} c={c} /> : open ? <ThreadPanel key={open} s={s} c={c} room={open} /> : side.value === 'threads' ? <ThreadsPanel key={ch} s={s} c={c} /> : people ? <Members s={s} /> : null}
      </div>
      {over && (
        <div class="drop" onDragOver={(e) => e.preventDefault()} onDragLeave={(e) => e.target === e.currentTarget && setOver(false)} onDrop={(e) => { e.preventDefault(); setOver(false); addFiles(s.id + '/' + ch, [...(e.dataTransfer?.files ?? [])]); }}>
          <div><Icon n="upload" size={40} /><b>{t('file.drop', { name: s.kind === 'community' ? '#' + c.name : spaceName(s) })}</b><span>{t('file.dropText')}</span></div>
        </div>
      )}
    </main>
  );
}

function Waiting({ s }: { s: Space }) {
  const stuck = s.joining !== 'waiting' && s.joining !== 'syncing';
  return (
    <main class="main">
      <Empty icon={stuck ? 'alert' : 'mesh'} title={t(stuck ? 'join.stuck' : 'join.waiting', { name: s.name })} text={stuck ? why(s.joining) : t('join.waitingText')}>
        <Btn icon="refresh" onClick={() => void attempt(api.retryNet(), why)}>{t('net.retry')}</Btn>
        <Btn kind="ghost" onClick={() => void attempt(api.leave(s.id), why)}>{t('ui.cancel')}</Btn>
      </Empty>
    </main>
  );
}

function Header({ s, c }: { s: Space; c: ChannelView }) {
  const peer = s.peer ? userOf(s.peer) : null;
  const muted = levelOf(s, c) === 'none';
  const calling = inCallHere(s.id, c.id);
  const togglePanel = (panel: 'threads' | 'pins' | 'search') => (side.value = side.value === panel ? '' : panel);
  const mobileActions = (at: Element) => openMenu(at, [
    s.kind === 'group' && { icon: 'userAdd', label: t('dm.addPeople'), run: () => askAddPeople(s) },
    s.kind !== 'dm' && { icon: 'users', label: t('chat.members'), run: toggleMembers },
    c.type !== 'forum' && { icon: 'thread', label: t('thread.all'), run: () => togglePanel('threads') },
    { icon: 'pin', label: t('chat.pins'), run: () => togglePanel('pins') },
    { icon: 'search', label: t('search.title'), run: () => togglePanel('search') },
    !!s.plans?.length && { icon: 'plan', label: t('plan.title'), run: () => openPlans(s) },
    { icon: muted ? 'bellOff' : 'bell', label: t('notify.title'), sub: notifyItems(s, c) },
    { icon: 'mesh', label: t('home.network'), run: () => go({ page: 'network' }) },
  ]);
  return (
    <header class="top">
      <IconBtn n="menu" class="burger" label={t('ui.menu')} onClick={() => (drawer.value = !drawer.value)} />
      {s.kind === 'community' ? (
        <div class="top-name"><Icon n={chanIcon(c)} size={20} /><h1>{c.name}</h1>{!!c.ttl && <span class="chip" data-tip={t('burn.hint')}><Icon n="timer" size={13} />{spanName(Math.max(1, Math.round(c.ttl / 60)))}</span>}</div>
      ) : (
        <button type="button" class="top-name" onClick={(e) => s.peer && openProfile(s.peer, e.currentTarget)}>
          {s.peer ? <Avatar id={s.peer} size={24} status /> : <SpaceIcon id={s.id} size={24} />}<h1>{spaceName(s)}</h1>{s.peer && <SureMark id={s.peer} />}
          {s.peer && <LinkChip user={s.peer} long />}
          {!!c.ttl && <span class="chip" data-tip={t('burn.hint')}><Icon n="timer" size={13} />{spanName(Math.max(1, Math.round(c.ttl / 60)))}</span>}
        </button>
      )}
      {(c.topic || peer?.text) && <button type="button" class="top-topic" onClick={() => c.topic && openModal((close) => <div class="dlg s" role="dialog" aria-modal="true"><header class="dlg-head"><div><h2>#{c.name}</h2></div><IconBtn n="close" label={t('ui.close')} onClick={close} /></header><div class="dlg-body"><p class="dlg-text"><Line text={c.topic!} c={{ s }} /></p></div></div>)}><Line text={c.topic || peer!.text!} c={{ s }} /></button>}
      <div class="top-tools">
        {s.kind !== 'community' && !calling && <><IconBtn n="phone" side="bottom" label={t('call.call')} onClick={() => void startCall('', s.id)} /><IconBtn n="video" class="roomy" side="bottom" label={t('call.video')} onClick={() => void startCall('', s.id, true)} /></>}
        {ios ? <>
          <InboxButton />
          <IconBtn n="more" label={t('ui.more')} onClick={(e) => mobileActions(e.currentTarget)} />
        </> : <>
        {s.kind === 'group' && <IconBtn n="userAdd" side="bottom" label={t('dm.addPeople')} onClick={() => askAddPeople(s)} />}
        <IconBtn n={muted ? 'bellOff' : 'bell'} class={s.kind === 'community' ? '' : 'roomy'} side="bottom" label={t('notify.title')} onClick={(e) => openMenu(e.currentTarget, notifyItems(s, c), 'bottom', 'end')} />
        {c.type !== 'forum' && <IconBtn n="thread" side="bottom" class={s.kind === 'community' ? '' : 'roomy'} label={t('thread.all')} active={side.value === 'threads'} badge={(c.threads ?? []).reduce((n, x) => n + (x.pings ?? 0), 0)} onClick={() => (side.value = side.value === 'threads' ? '' : 'threads')} />}
        {s.kind !== 'community' && !!s.plans?.length && <IconBtn n="plan" side="bottom" label={t('plan.title')} onClick={() => openPlans(s)} />}
        <IconBtn n="pin" side="bottom" label={t('chat.pins')} active={side.value === 'pins'} onClick={() => (side.value = side.value === 'pins' ? '' : 'pins')} />
        {s.kind !== 'dm' && <IconBtn n="users" side="bottom" label={t('chat.members')} active={membersShown.value && !side.value} onClick={toggleMembers} />}
        <form class="top-search" role="search" onSubmit={(e) => { e.preventDefault(); side.value = 'search'; search.start((e.currentTarget.elements.namedItem('q') as HTMLInputElement).value); }}>
          <Icon n="search" size={16} /><input name="q" class="input" placeholder={t('search.title')} aria-label={t('search.title')} autocomplete="off" onFocus={(e) => e.currentTarget.select()} />
        </form>
        <IconBtn n="search" class="only-narrow" side="bottom" label={t('search.title')} active={side.value === 'search'} onClick={() => (side.value = side.value === 'search' ? '' : 'search')} />
        </>}
      </div>
    </header>
  );
}

export const chanIcon = (c: ChannelView) => (c.type === 'voice' ? 'volume' : c.type === 'forum' ? 'forum' : c.private ? 'lock' : 'hash') as 'hash';

const levels = ['all', 'mentions', 'none'] as const;
export function notifyItems(s: Space, c?: ChannelView): MenuItem[] {
  const now = c ? c.notify ?? '' : s.notify ?? '';
  const out: MenuItem[] = [];
  if (!c || s.kind !== 'community') {
    out.push(isMuted(s)
      ? { label: t('notify.unmute'), icon: 'bell', run: () => void api.setNotify(s.id, '', 'keep', 0) }
      : { label: t('notify.mute'), icon: 'bellOff', sub: [15, 60, 480, 1440, -1].map((n) => ({ label: n < 0 ? t('notify.forever') : spanName(n), run: () => void api.setNotify(s.id, '', 'keep', n) })) }, { sep: true });
  }
  if (c && s.kind === 'community') out.push({ label: t('notify.same', { v: t(`notify.${levelOf(s) as 'all'}`) }), radio: true, on: !now, run: () => void api.setNotify(s.id, c.id, '', 0) });
  for (const l of levels) out.push({ label: t(`notify.${l}`), radio: true, on: c && s.kind === 'community' ? now === l : levelOf(s) === l, run: () => void api.setNotify(s.id, c && s.kind === 'community' ? c.id : '', l, 0) });
  return out;
}

/** Menu of a channel or conversation, from the list. */
export function placeMenu(e: MouseEvent, s: Space, c?: ChannelView): void {
  const unread = !!(c ?? s.channels[0])?.n;
  if (s.kind === 'community' && c) {
    const manage = has(c.perms, P.channels);
    return openMenu(e, [
      { label: t('chat.markRead'), icon: 'check', off: !unread, run: () => void api.markRead(s.id, c.id) },
      { label: t('notify.title'), icon: 'bell', sub: notifyItems(s, c) },
      has(s.perms, P.invite) && { label: t('space.invite'), icon: 'userAdd', run: () => openInvite(s) },
      c.type !== 'category' && { label: t('export.title'), icon: 'save', run: () => exportChat(s, c.id) },
      { sep: true },
      manage && { label: t('ch.edit'), icon: 'edit', run: () => editChannel(s, c) },
    ]);
  }
  openMenu(e, [
    { label: t('chat.markRead'), icon: 'check', off: !unread, run: () => void api.markRead(s.id, dmCh) },
    ...(s.peer ? [{ label: t('me.profile'), icon: 'user' as const, run: () => openProfile(s.peer!, new DOMRect(e.clientX, e.clientY, 0, 0)) }] : []),
    ...notifyItems(s).slice(0, 1),
    { label: t('burn.title'), icon: 'timer', sub: [0, 60, 1440, 10080, 43200].map((n) => ({ label: n ? spanName(n) : t('ui.off'), radio: true, on: (s.channels[0]?.ttl ?? 0) === n * 60, run: () => void attempt(api.updateMeta(s.id, { ttl: n * 60 }), why) })) },
    { label: t('export.title'), icon: 'save', run: () => exportChat(s, dmCh) },
    s.kind === 'group' && { label: t('dm.edit'), icon: 'edit', run: () => askGroup(s) },
    { sep: true },
    s.kind === 'dm' && { label: t('dm.close'), icon: 'close', run: () => void api.hideDM(s.id) },
    s.kind === 'group' && { label: t('dm.leave'), icon: 'leave', danger: true, run: () => void askLeave(s) },
  ]);
}

// The list of messages

interface TalkProps { s: Space; c: ChannelView; room: string; n?: number; pings?: number; top?: preact.ComponentChildren; closed?: boolean }
/** `at`: the channel or one of its threads. `top` goes before the first message. */
export function Messages({ s, c, room: at, n: news, pings, top, closed }: TalkProps) {
  const room: Room = roomOf(s.id, at);
  const box = useRef<HTMLDivElement>(null);
  const inner = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const height = useRef(0);
  const anchor = useRef<{ id: string; top: number } | null>(null);
  const seen = useRef(0); // last jump we already did
  const [flash, setFlash] = useState('');
  const [bottom, setBottom] = useState(true);
  const msgs = room.msgs.value;
  const loaded = room.loaded.value;
  const older = room.older.value;
  const newer = room.newer.value;
  const jump = room.jump.value;
  const unread = useRef({ n: 0, pings: 0 });
  unread.current = { n: news ?? 0, pings: pings ?? 0 };

  useEffect(() => {
    const id = room.want;
    room.want = '';
    void room.load(id ? 'around' : '', id);
    return () => { editing.value = ''; reader.release(s.id + '/' + at); };
  }, [room]);

  const measure = () => { // which message is at the top, to keep it there when something above changes
    const el = box.current!;
    for (const kid of inner.current!.children as unknown as HTMLElement[]) {
      if (kid.id && kid.offsetTop + kid.offsetHeight > el.scrollTop) {
        anchor.current = { id: kid.id, top: kid.offsetTop - el.scrollTop };
        return;
      }
    }
  };
  const settle = () => {
    const el = box.current;
    if (!el) return;
    height.current = el.clientHeight;
    if (stick.current && !room.newer.peek()) el.scrollTop = el.scrollHeight;
    else if (anchor.current) {
      const kid = document.getElementById(anchor.current.id);
      if (kid) {
        const want = kid.offsetTop - anchor.current.top;
        if (Math.abs(el.scrollTop - want) > 1) el.scrollTop = want;
      }
    }
  };
  useLayoutEffect(() => {
    if (jump.n === seen.current) return settle();
    seen.current = jump.n;
    const el = box.current!;
    if (jump.id) {
      const kid = document.getElementById('m-' + jump.id);
      if (kid) {
        stick.current = false;
        el.scrollTop = kid.offsetTop - el.clientHeight / 3;
        measure();
        setFlash(jump.id);
        window.setTimeout(() => setFlash(''), 2200);
        return;
      }
    }
    const line = inner.current!.querySelector<HTMLElement>('.newline');
    if (line && el.scrollHeight - line.offsetTop > el.clientHeight) {
      stick.current = false;
      el.scrollTop = line.offsetTop - 80;
      measure();
      setBottom(false);
    } else {
      stick.current = true;
      el.scrollTop = el.scrollHeight;
      setBottom(true);
    }
  }, [msgs, jump]);
  useEffect(() => {
    const ro = new ResizeObserver(settle);
    ro.observe(inner.current!);
    ro.observe(box.current!);
    return () => ro.disconnect();
  }, []);

  const scroll = () => {
    const el = box.current;
    if (!el || !inner.current) return; // the last scroll may arrive after leaving the channel
    // WebKit can scroll the list before ResizeObserver reports the keyboard or composer resizing it.
    if (ios && stick.current && height.current !== el.clientHeight) settle();
    const end = el.scrollHeight - el.scrollTop - el.clientHeight;
    stick.current = end < 40 && !room.newer.peek();
    if (bottom !== end < 200) setBottom(end < 200);
    measure();
    if (el.scrollTop < 900) void room.more('before');
    if (end < 900) void room.more('after');
    if (stick.current) read();
  };
  const read = () => {
    const live = unread.current;
    if (document.hasFocus() && stick.current && (live.n || live.pings)) reader.read(s.id, at);
  };
  useEffect(() => { if (loaded && focused.value) read(); }, [msgs, focused.value, loaded, news, pings]);
  useEffect(() => { // on coming back, what arrived meanwhile goes under a line
    if (!focused.value) room.readAt = room.msgs.peek().at(-1)?.at ?? room.readAt;
  }, [focused.value]);

  const toEnd = () => {
    stick.current = true;
    if (room.newer.peek()) void room.load();
    else box.current?.scrollTo({ top: box.current.scrollHeight, behavior: 'smooth' });
  };
  const sent = () => {
    stick.current = true;
    anchor.current = null;
    if (room.newer.peek()) void room.load();
    else {
      settle();
      // The send reply, the message event and the keyboard layout can arrive in different frames.
      if (ios) requestAnimationFrame(settle);
    }
  };

  const rows: preact.ComponentChild[] = [];
  let prev: Msg | undefined;
  let marked = false;
  for (const m of msgs) {
    const newDay = !prev || new Date(prev.at).toDateString() !== new Date(m.at).toDateString();
    if (newDay) rows.push(<DayLine key={'d' + m.id} at={m.at} />);
    if (!marked && room.readAt && m.at > room.readAt && m.from !== me.value) {
      marked = true;
      if (prev || older) rows.push(<NewLine key="new" />);
      prev = undefined;
    }
    rows.push(<MessageRow key={m.id} m={m} sid={s.id} cont={look.value !== 'retro' && follows(m, prev)} flash={flash === m.id} mention={mayWrite(s, c.id) ? (id) => writeIn(`<@${id}> `, s.id + '/' + at) : undefined} />);
    prev = m;
  }
  const lastMine = () => room.msgs.peek().findLast((m) => mayEdit(m) && !isSystem(m) && !!m.text);
  const compact = c.type === 'voice' && at === c.id && inCallHere(s.id, c.id);

  return (
    <div class={cx('talk', compact && 'talk-small')}>
      {syncing.value[s.id] && <div class="syncing"><Icon n="load" size={14} class="spin" />{t('chat.syncing')}</div>}
      <div class="msgs" ref={box} onScroll={scroll} role="log" aria-label={t('chat.messages')} tabIndex={0}>
        <div class="msgs-in" ref={inner}>
          {!older && loaded && (top ?? <Hello s={s} c={c} empty={!msgs.some((m) => !isSystem(m))} />)}
          {!loaded && !room.error.value && <Skeleton />}
          {room.error.value && !msgs.length && <Empty icon="alert" title={why(room.error.value)}><Btn onClick={() => void room.load()}>{t('ui.retry')}</Btn></Empty>}
          {rows}
        </div>
      </div>
      {(!bottom || newer) && <button type="button" class="to-end" onClick={toEnd}>{news ? tn('chat.newCount', news) : t('chat.toEnd')}<Icon n="down" size={16} /></button>}
      <Typing s={s} ch={at} />
      {s.request ? <RequestBar s={s} /> : <Composer key={s.id + at} s={s} ch={at} closed={closed} last={lastMine} sent={sent} />}
    </div>
  );
}

function RequestBar({ s }: { s: Space }) {
  return (
    <div class="request-bar">
      <div><b>{t('request.title', { name: spaceName(s) })}</b><span>{t('request.text')}</span></div>
      <Btn kind="danger" onClick={() => { void api.block(s.peer!, true); void api.acceptRequest(s.id, false); }}>{t('friend.block')}</Btn>
      <Btn onClick={() => void api.acceptRequest(s.id, false)}>{t('request.ignore')}</Btn>
      <Btn kind="primary" onClick={() => void api.acceptRequest(s.id, true)}>{t('request.accept')}</Btn>
    </div>
  );
}

/** The start of a conversation. */
function Hello({ s, c, empty }: { s: Space; c: ChannelView; empty: boolean }) {
  if (s.kind === 'community') {
    return (
      <div class="hello">
        <span class="hello-icon"><Icon n={chanIcon(c)} size={34} /></span>
        <h2>{t('hello.channel', { name: c.name })}</h2>
        <p>{c.topic ? <Line text={c.topic} c={{ s }} /> : t(c.private ? 'hello.private' : 'hello.channelText', { name: c.name })}</p>
        {empty && s.owner === me.value && s.members.length === 1 && has(s.perms, P.invite) && <div class="hello-tools"><Btn kind="primary" icon="userAdd" onClick={() => openInvite(s)}>{t('space.invite')}</Btn><Btn icon="gear" onClick={() => openCommunity(s.id)}>{t('space.customize')}</Btn></div>}
      </div>
    );
  }
  const f = s.peer ? friendOf(s.peer) : undefined;
  return (
    <div class="hello">
      {s.peer ? <Avatar id={s.peer} size={80} /> : <SpaceIcon id={s.id} size={80} />}
      <h2>{spaceName(s)}</h2>
      <p>{s.peer ? t('hello.dm', { name: spaceName(s) }) : t('hello.group')}</p>
      <p class="hello-lock"><Icon n="lock" size={14} />{t('hello.lock')}</p>
      {s.peer && !f && !s.request && <div class="hello-tools"><Btn icon="userAdd" onClick={() => void addFriend(s.peer!)}>{t('friend.add')}</Btn><Btn kind="ghost" onClick={(e) => userMenu(e as unknown as MouseEvent, s.peer!, null)}>{t('ui.more')}</Btn></div>}
    </div>
  );
}
const Skeleton = () => <div class="skeleton" aria-hidden="true">{[70, 45, 82, 38, 60, 74].map((w, i) => <div key={i}><i /><span><b style={{ width: 90 + (i % 3) * 30 }} /><b style={{ width: w + '%' }} /></span></div>)}</div>;

function Pins({ s, c }: { s: Space; c: ChannelView }) {
  const [list, set] = useState<Msg[] | null>(null);
  const room = roomOf(s.id, c.id);
  const pinned = room.msgs.value.filter((m) => m.pinned).map((m) => m.id).join();
  useEffect(() => { void api.pins(s.id, c.id).then(set, () => set([])); }, [s.id, c.id, pinned]);
  return (
    <aside class="panel">
      <header class="panel-head"><h2>{t('chat.pins')}</h2>{!!list?.length && <span class="count">{num(list.length)}</span>}<IconBtn n="close" label={t('ui.close')} onClick={() => (side.value = '')} /></header>
      <div class="panel-body">{list && (list.length ? list.map((m) => <Found key={m.id} sid={s.id} m={m} where={false} />) : <Empty icon="pin" title={t('pins.none')} text={t('pins.noneText')} />)}</div>
    </aside>
  );
}
