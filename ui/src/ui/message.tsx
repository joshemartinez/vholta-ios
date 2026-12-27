import { signal } from '@preact/signals';
import { memo } from 'preact/compat';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api } from '../api';
import { quick, usedEmoji, withEmojis } from '../emoji';
import { andList, clock, day, fullDate, length, num, stamp, t, tn, until, why } from '../i18n';
import { Icon } from '../icons';
import { EmojiFace, Line, Markdown, codeIn, plainText, type Ctx } from '../md';
import { ios } from '../phone';
import { boards, channelOf, colorOf, inkOf, dmCh, has, held, isBlocked, me, nameOf, openAt, openThread, roomOf, roomOfMsg, spaceOf, spaceIds, splitRoom, userOf } from '../store';
import { look } from '../theme';
import { P, type Msg, type Space } from '../types';
import { Files, save } from './files';
import { Avatar, Btn, IconBtn, SpaceIcon, attempt, confirmBox, copyText, cx, openMenu, openModal, useGrow, useTick } from './kit';
import { askAddFriend, openProfile, spanName, userMenu } from './people';
import { openEmoji } from './picker';
import { askForward, askJoin } from './places';
import { reader } from './reader';
import { LinkCards } from './links';
import { PlanCard } from './plans';
import { StickerPic, keepGIF } from './stickers';
import { ThreadLine, askThreadName } from './threads';

export const editing = signal(''); // message being changed
export const replying = signal<Record<string, Msg & { quiet?: boolean }>>({}); // by room

const system = new Set(['join', 'leave', 'add', 'kick', 'ban', 'pin', 'ttl', 'call', 'plan']);
export const isSystem = (m: Msg) => system.has(m.kind ?? '');

export function mayWrite(s: Space, ch: string): boolean {
  const c = channelOf(s, ch);
  return !!c && !c.locked && has(c.perms, P.send) && !(s.kind === 'dm' && !!s.peer && isBlocked(s.peer));
}

/** Whether a message continues the one above, without repeating who wrote it. */
export function follows(m: Msg, prev?: Msg): boolean {
  return !!prev && look.value !== 'retro' && prev.from === m.from && prev.bot === m.bot && !prev.thread?.n && !m.title && !isSystem(prev) && !isSystem(m) && prev.kind !== 'me' && m.kind !== 'me' && !m.reply &&
    m.at - prev.at < 7 * 60_000 && new Date(m.at).toDateString() === new Date(prev.at).toDateString();
}

interface RowProps { m: Msg; sid: string; cont: boolean; flash?: boolean; mention?: (id: string) => void; plain?: boolean; head?: boolean }

/** `head`: the first message of a thread, above the rest of it. */
export const MessageRow = memo(function MessageRow({ m, sid, cont, flash, mention, plain, head }: RowProps) {
  const s = spaceOf(sid);
  const [open, setOpen] = useState(false);
  if (!s) return null;
  if (isSystem(m)) return <Notice m={m} s={s} />;
  if (isBlocked(m.from) && !open) return <button type="button" class="msg-hidden" onClick={() => setOpen(true)}>{t('msg.blocked')}</button>;
  const u = userOf(m.from);
  const mine = m.from === me.value;
  const color = colorOf(m.from, s);
  const c = ctx(s);
  const waiting = mine && !!m.seq && m.seq > s.acked;
  const keptBy = mine ? Math.max(0, ...(m.files ?? []).map((f) => held.value[f.id] ?? 0)) : 0;
  const bot = m.bot ? s.bots?.find((b) => b.id === m.bot) : undefined;
  const name = m.bot ? bot?.name ?? m.botName ?? 'bot' : nameOf(m.from, s);
  const act = m.kind === 'me';
  const who = (e: MouseEvent) => (m.bot ? botCard(m, s) : e.shiftKey && mention ? mention(m.from) : openProfile(m.from, e.currentTarget as Element, s));
  const ask = (e: MouseEvent) => { if (m.bot) return; e.stopPropagation(); userMenu(e, m.from, s, mention && (() => mention(m.from))); };
  const invite = codeIn(m.text);
  return (
    <article id={plain || head ? undefined : 'm-' + m.id} class={cx('msg', cont ? 'cont' : 'head', mine && 'mine', m.ping && s?.kind !== 'dm' && 'ping', flash && 'flash', waiting && 'waiting', act && 'act')} onContextMenu={(e) => messageMenu(e, m, s)}>
      {m.reply && <ReplyLine s={s} id={m.reply} room={roomOfMsg(m)} />}
      <div class="msg-side">
        {cont || act ? <time title={fullDate(m.at)}>{clock(m.at)}</time> : <button type="button" class="msg-av" tabIndex={-1} aria-hidden="true" onClick={who} onContextMenu={ask}>{m.bot ? <BotFace bot={bot} name={name} size={40} /> : <Avatar id={m.from} size={40} />}</button>}
      </div>
      <div class="msg-main">
        {(!cont || act) && (
          <header>
            <time class="time0" title={fullDate(m.at)}>{clock(m.at)}</time>
            <button type="button" class="who" style={{ color: m.bot ? undefined : color ?? (look.value === 'retro' && u.color ? inkOf(u.color) : undefined) }} onClick={who} onContextMenu={ask}>{name}</button>
            {m.bot && <b class="botmark" data-tip={t('bot.of', { name: nameOf(m.from, s) })}>BOT</b>}
            <span class="says">{t('msg.says')}</span>
            <time title={fullDate(m.at)}>{stamp(m.at)}</time>
            {m.pinned && <span class="pinmark" data-tip={t('msg.pinned')}><Icon n="pin" size={13} /></span>}
          </header>
        )}
        {m.title && <h3 class="msg-title">{m.title}</h3>}
        {editing.value === m.id && !plain ? <Editor m={m} s={s} /> : (
          <div class="msg-text">
            {m.kind === 'roll' ? <Roll text={m.text} /> : m.text && <Markdown text={m.text} c={c} />}
            {!!m.edited && <span class="edited" title={fullDate(m.edited)}>{t('msg.edited')}</span>}
            {mine && keptBy > 0 && <span class="wait" data-tip={tn('msg.held', keptBy)}><Icon n="disk" size={12} /></span>}
            {waiting && <span class="wait" data-tip={t(s.kind === 'dm' ? 'msg.waitingDm' : 'msg.waiting')}><Icon n="clock" size={12} /></span>}
          </div>
        )}
        {!!m.files?.length && (m.kind === 'sticker' ? <StickerPic space={sid} m={m} /> : <Files space={sid} m={m} />)}
        {!!m.previews?.length && <LinkCards m={m} s={s} plain={plain} />}
        {m.poll && <PollBox m={m} s={s} />}
        {invite && !plain && <CodeCard code={invite} />}
        {!!m.react?.length && <Reactions m={m} s={s} />}
        {!plain && !head && !!m.thread && <ThreadLine x={m.thread} s={s} />}
      </div>
      {!plain && <Tools m={m} s={s} />}
    </article>
  );
});

/** The face of a bot: its picture, or a small robot. */
export const BotFace = ({ bot, name, size }: { bot?: { icon?: string }; name: string; size: number }) => (
  <span class="av botface" role="img" aria-label={name} style={{ width: size, height: size }}>{bot?.icon ? <img src={bot.icon} alt="" draggable={false} /> : <Icon n="bot" size={Math.round(size * 0.55)} />}</span>
);
function botCard(m: Msg, s: Space): void {
  const b = s.bots?.find((x) => x.id === m.bot);
  openModal((close) => (
    <div class="dlg s" role="dialog" aria-modal="true">
      <header class="dlg-head"><div><h2>{b?.name ?? m.botName}</h2><p>{t('bot.of', { name: nameOf(m.from, s) })}</p></div><IconBtn n="close" label={t('ui.close')} onClick={close} /></header>
      <div class="dlg-body">
        {b?.desc && <p class="dlg-text">{b.desc}</p>}
        {b ? <p class="dimmed">{t('bot.reads', { list: andList(b.chs.map((x) => '#' + (channelOf(s, x)?.name ?? '…'))) })}</p> : <p class="dimmed">{t('bot.gone')}</p>}
        {!!b?.cmds?.length && <div class="lines">{b.cmds.map((c) => <div class="line" key={c.n}><Icon n="terminal" size={18} /><b>/{c.n}{c.d && <small>{c.d}</small>}</b></div>)}</div>}
      </div>
    </div>
  ));
}

export const ctx = (s: Space): Ctx => ({ s, person: (id, at) => openProfile(id, at, s), code: useCode });
/** What happens when someone presses a Vholta code. */
export function useCode(code: string): void {
  if (code[7] === 'f') askAddFriend(code);
  else askJoin(code);
}

function CodeCard({ code }: { code: string }) {
  const friend = code[7] === 'f';
  const board = boards.value.find((b) => b.code === code);
  return (
    <div class="codecard">
      <Icon n={friend ? 'userAdd' : 'mesh'} size={26} />
      <div><b>{friend ? t('card.friend') : board?.name ?? t('card.invite')}</b><span>{t(friend ? 'card.friendText' : 'card.inviteText')}</span></div>
      <Btn kind="ok" onClick={() => useCode(code)}>{t(friend ? 'friend.add' : 'space.join')}</Btn>
    </div>
  );
}

function ReplyLine({ s, id, room: at }: { s: Space; id: string; room: string }) {
  const room = roomOf(s.id, at);
  const near = room.msgs.value.find((x) => x.id === id);
  const [far, setFar] = useState<Msg | null | undefined>(undefined);
  useEffect(() => {
    if (near) return;
    let live = true;
    api.message(s.id, id).then((m) => live && setFar(m), () => live && setFar(null));
    return () => { live = false; };
  }, [id, !!near]);
  const r = near ?? far;
  return (
    <button type="button" class="reply-line" disabled={!r} onClick={() => r && openAt(s.id, roomOfMsg(r), r.id)}>
      {r ? <>{r.bot ? <Icon n="bot" size={15} /> : <Avatar id={r.from} size={16} />}<b style={{ color: r.bot ? undefined : colorOf(r.from, s) }}>{r.bot ? r.botName : nameOf(r.from, s)}</b>{isBlocked(r.from) ? <span>…</span> : r.text ? <Line text={r.text.slice(0, 200)} c={{ s }} /> : <span class="dimmed">{r.poll ? t('msg.poll') : r.kind === 'sticker' ? t('sticker.one') : t('msg.attachment')}</span>}</> : <span class="dimmed">{r === null ? t('msg.replyGone') : '…'}</span>}
    </button>
  );
}

function Roll({ text }: { text: string }) {
  const [what, total] = [text.slice(0, text.lastIndexOf('=')), text.slice(text.lastIndexOf('=') + 1)];
  return <div class="roll"><Icon n="dice" size={18} /><span>{what.trim()}</span><b>{total.trim()}</b></div>;
}

function Notice({ m, s }: { m: Msg; s: Space }) {
  const who = <button type="button" class="who" onClick={(e) => openProfile(m.from, e.currentTarget, s)}>{nameOf(m.from, s)}</button>;
  const target = m.text && ['add', 'kick', 'ban'].includes(m.kind!) ? <button type="button" class="who" onClick={(e) => openProfile(m.text, e.currentTarget, s)}>{nameOf(m.text, s)}</button> : null;
  const parts = (k: string) => k.split(/(\{who\}|\{target\})/).map((x) => (x === '{who}' ? who : x === '{target}' ? target : x));
  const icon = { join: 'forward', leave: 'back', add: 'userAdd', kick: 'leave', ban: 'ban', pin: 'pin', ttl: 'timer', call: 'phone', plan: 'plan' }[m.kind!] as 'pin';
  const secs = Number(m.text);
  const plan = m.kind === 'plan' ? s.plans?.find((p) => p.id === m.text) : undefined;
  return (
    <div class={cx('notice', m.kind)} id={'m-' + m.id}>
      <Icon n={icon} size={16} />
      <span>
        {m.kind === 'ttl' ? parts(secs ? t('sys.ttl', { t: spanName(Math.max(1, Math.round(secs / 60))) }) : t('sys.ttlOff')) : m.kind === 'call' ? parts(m.dur ? t('sys.callEnded', { t: length(m.dur) }) : t('sys.call')) : parts(t(('sys.' + m.kind) as 'sys.join'))}
        {m.kind === 'pin' && <button type="button" class="link" onClick={() => openAt(s.id, m.ch, m.text)}>{t('sys.seePin')}</button>}
      </span>
      <time title={fullDate(m.at)}>{stamp(m.at)}</time>
      {plan && <PlanCard p={plan} s={s} />}
    </div>
  );
}

function Reactions({ m, s }: { m: Msg; s: Space }) {
  const list = m.react!.filter((r) => !r.e.startsWith('poll:') && r.u.length);
  if (!list.length) return null;
  const can = has(channelOf(s, m.ch)?.perms ?? 0, P.react);
  return (
    <div class="reacts">
      {list.map((r) => {
        const on = r.u.includes(me.value);
        const names = r.u.slice(0, 12).map((x) => nameOf(x, s));
        if (r.u.length > 12) names.push('+' + (r.u.length - 12));
        return <button type="button" key={r.e} class={cx('react', on && 'on')} disabled={!can && !on} aria-pressed={on} data-tip={andList(names)} onClick={() => void attempt(api.react(s.id, m.id, r.e, !on), why)}><EmojiFace e={r.e} s={s} /><b key={r.u.length}>{num(r.u.length)}</b></button>;
      })}
      {can && <button type="button" class="react add" aria-label={t('msg.react')} data-tip={t('msg.react')} onClick={(e) => openEmoji(e.currentTarget, s, (x) => void attempt(api.react(s.id, m.id, x, true), why))}><Icon n="react" size={16} /></button>}
    </div>
  );
}

function PollBox({ m, s }: { m: Msg; s: Space }) {
  const p = m.poll!;
  const votes = p.o.map((_, i) => m.react?.find((r) => r.e === 'poll:' + i)?.u ?? []);
  const people = new Set(votes.flat()).size;
  const over = !!p.u && p.u < Date.now();
  useTick(30_000, !!p.u && !over);
  const voted = votes.some((v) => v.includes(me.value));
  const [peek, setPeek] = useState(false);
  const show = voted || over || peek;
  const best = Math.max(...votes.map((v) => v.length));
  const vote = (i: number) => {
    if (over) return;
    void attempt(api.react(s.id, m.id, 'poll:' + i, !votes[i].includes(me.value)), why);
  };
  return (
    <div class="poll">
      <h4>{p.q}</h4>
      <p class="dimmed">{over ? t('poll.over') : t(p.m ? 'poll.many' : 'poll.one')}</p>
      {p.o.map((o, i) => {
        const n = votes[i].length;
        const pct = people ? Math.round((n / people) * 100) : 0;
        const on = votes[i].includes(me.value);
        return (
          <button type="button" key={i} class={cx('poll-opt', on && 'on', over && n === best && n > 0 && 'won')} aria-pressed={on} disabled={over} data-tip={show && n ? andList(votes[i].slice(0, 10).map((x) => nameOf(x, s))) : undefined} onClick={() => vote(i)}>
            {show && <i style={{ width: pct + '%' }} />}<span>{o}</span>{show && <b>{pct}%<small>{num(n)}</small></b>}<em class={cx('tick', !p.m && 'radio', on && 'on')}>{on && <Icon n="check" size={12} />}</em>
          </button>
        );
      })}
      <footer><span>{tn('poll.votes', people)}</span>{!!p.u && !over && <span>{t('poll.ends', { t: until(p.u) })}</span>}{!voted && !over && <button type="button" class="link" onClick={() => setPeek(!peek)}>{t(peek ? 'poll.hide' : 'poll.see')}</button>}</footer>
    </div>
  );
}

function Editor({ m, s }: { m: Msg; s: Space }) {
  const [v, set] = useState(m.text);
  const ref = useRef<HTMLTextAreaElement>(null);
  useGrow(ref, v, 320);
  useEffect(() => {
    const el = ref.current!;
    el.focus();
    el.setSelectionRange(v.length, v.length);
    el.scrollIntoView({ block: 'nearest' });
  }, []);
  const end = () => { editing.value = ''; focusBox(s, roomOfMsg(m)); };
  const ok = async () => {
    const text = withEmojis(v.trim());
    if (text === m.text) return end();
    if (!text && !m.files?.length) return void askDelete(m, s).then((x) => x && end());
    if ((await attempt(api.edit(s.id, m.id, text).then(() => true), why))) end();
  };
  return (
    <div class="editor">
      <textarea ref={ref} class="input" value={v} maxLength={4000} aria-label={t('msg.edit')} onInput={(e) => set(e.currentTarget.value)} onKeyDown={(e) => {
        if (e.isComposing) return;
        if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); end(); }
        if (!ios && e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); void ok(); }
      }} />
      <p><button type="button" class="link" onClick={end}>{t('ui.cancel')}</button><button type="button" class="link" onClick={() => void ok()}>{t('ui.save')}</button></p>
    </div>
  );
}

export const roomId = (s: Space, ch: string) => s.id + '/' + ch;
/** There may be two boxes to write in: the channel and the thread next to it. */
export const focusBox = (s: Space, room: string) => document.querySelector<HTMLElement>(`.composer[data-room="${roomId(s, room)}"] textarea`)?.focus();
export function replyTo(m: Msg, s: Space): void {
  replying.value = { ...replying.peek(), [roomId(s, roomOfMsg(m))]: m };
  focusBox(s, roomOfMsg(m));
}
async function askDelete(m: Msg, s: Space): Promise<boolean> {
  const x = await confirmBox({ title: t('msg.deleteQ'), text: t(s.kind === 'community' ? 'msg.deleteText' : 'msg.deleteTextDm'), ok: t('ui.delete'), danger: true });
  if (x === null) return false;
  await attempt(api.del(s.id, [m.id]), why);
  return true;
}
export const mayDelete = (m: Msg, s: Space) => m.from === me.value || (s.kind === 'community' && has(channelOf(s, m.ch)?.perms ?? 0, P.messages));
export const mayPin = (m: Msg, s: Space) => s.kind !== 'community' || has(channelOf(s, m.ch)?.perms ?? 0, P.pin);

function Tools({ m, s }: { m: Msg; s: Space }) {
  const [near, setNear] = useState(false);
  if (ios) return <IconBtn class="message-actions" n="more" label={t('msg.actions')} size={18} onClick={(e) => messageMenu(e, m, s)} />;
  const c = channelOf(s, m.ch);
  const can = has(c?.perms ?? 0, P.react);
  const forum = c?.type === 'forum' && !m.th;
  return (
    <div class="msg-tools" onPointerEnter={() => setNear(true)} role="toolbar" aria-label={t('msg.actions')}>
      {can && quick(3).map((e) => <button type="button" class="ibtn emo-quick" key={e} aria-label={e} onClick={() => { usedEmoji(e); void attempt(api.react(s.id, m.id, e, !m.react?.find((r) => r.e === e)?.u.includes(me.value)), why); }}>{e}</button>)}
      {can && <IconBtn n="react" size={18} label={t('msg.react')} onClick={(e) => openEmoji(e.currentTarget, s, (x) => void attempt(api.react(s.id, m.id, x, true), why), 'left')} />}
      {mayEdit(m) ? <IconBtn n="edit" size={18} label={t('msg.edit')} onClick={() => (editing.value = m.id)} /> : null}
      {mayWrite(s, m.ch) && !forum && <IconBtn n="reply" size={18} label={t('msg.reply')} onClick={() => replyTo(m, s)} />}
      {mayThread(m, s) && <IconBtn n="thread" size={18} label={t(m.thread?.n ? 'thread.open' : 'thread.start')} onClick={() => openThread(s.id, m.ch + '/' + m.id)} />}
      <IconBtn n="more" size={18} label={t('ui.more')} onClick={(e) => messageMenu(e, m, s)} data-near={near} />
    </div>
  );
}

export const mayEdit = (m: Msg) => m.from === me.value && !m.bot && !m.poll && m.kind !== 'roll' && m.kind !== 'sticker';
/** A thread hangs from a message of the channel, never from another thread. */
export const mayThread = (m: Msg, s: Space) => !m.th && channelOf(s, m.ch)?.type !== 'forum' && (!!m.thread || mayWrite(s, m.ch));

export function messageMenu(e: MouseEvent, m: Msg, s: Space): void {
  const target = e.target as Element;
  const link = target.closest<HTMLAnchorElement>('.md a')?.title;
  const picked = String(window.getSelection() ?? '').trim();
  const can = has(channelOf(s, m.ch)?.perms ?? 0, P.react);
  const pic = m.kind !== 'sticker' && m.files?.length === 1 && /^image\/(gif|webp)$/.test(m.files[0].mime);
  openMenu(e, [
    can && { el: <div class="menu-emojis">{quick(6).map((x) => <button type="button" key={x} aria-label={x} onClick={() => { usedEmoji(x); void attempt(api.react(s.id, m.id, x, !m.react?.find((r) => r.e === x)?.u.includes(me.value)), why); document.querySelector<HTMLElement>('.menu-back')?.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true })); }}>{x}</button>)}</div> },
    ios && can && { label: t('msg.react'), icon: 'react', run: () => {
      const row = document.getElementById('m-' + m.id);
      if (row) openEmoji(row, s, (x) => void attempt(api.react(s.id, m.id, x, true), why));
    } },
    !!picked && { label: t('ui.copySelection'), icon: 'copy', run: () => void copyText(picked) },
    !!link && { label: t('msg.copyLink'), icon: 'link', run: () => void copyText(link) },
    mayWrite(s, m.ch) && !(channelOf(s, m.ch)?.type === 'forum' && !m.th) && { label: t('msg.reply'), icon: 'reply', run: () => replyTo(m, s) },
    mayThread(m, s) && { label: t(m.thread?.n ? 'thread.open' : 'thread.start'), icon: 'thread', run: () => openThread(s.id, m.ch + '/' + m.id) },
    mayThread(m, s) && !!m.thread && { label: t('thread.rename'), icon: 'edit', run: () => askThreadName(s, m.thread!) },
    mayEdit(m) && { label: t('msg.edit'), icon: 'edit', run: () => void (editing.value = m.id) },
    { label: t('msg.forward'), icon: 'forwardMsg', run: () => askForward(m, s) },
    !!m.text && { label: t('msg.copy'), icon: 'copy', run: () => void copyText(m.text) },
    pic && { label: t('gif.keep'), icon: 'star', run: () => void keepGIF(s, m) },
    m.files?.length === 1 && { label: t('file.save'), icon: 'download', run: () => void save(s.id, m, 0) },
    { sep: true },
    mayPin(m, s) && { label: t(m.pinned ? 'msg.unpin' : 'msg.pin'), icon: m.pinned ? 'pinOff' : 'pin', run: () => void attempt(api.pin(s.id, m.id, !m.pinned), why) },
    { label: t('msg.unread'), icon: 'unread', run: () => { reader.hold(s.id, m); void attempt(api.markUnread(s.id, m.id), why); } },
    !!m.react?.some((r) => !r.e.startsWith('poll:')) && { label: t('msg.whoReacted'), icon: 'users', run: () => whoReacted(m, s) },
    { sep: true },
    mayDelete(m, s) && { label: t('msg.delete'), icon: 'trash', danger: true, run: () => void askDelete(m, s) },
  ]);
}
function whoReacted(m: Msg, s: Space) {
  openModal((close) => (
    <div class="dlg s" role="dialog" aria-modal="true">
      <header class="dlg-head"><div><h2>{t('msg.whoReacted')}</h2></div><IconBtn n="close" label={t('ui.close')} onClick={close} /></header>
      <div class="dlg-body who-list">{m.react!.filter((r) => !r.e.startsWith('poll:')).map((r) => <section key={r.e}><h4><EmojiFace e={r.e} s={s} />{num(r.u.length)}</h4>{r.u.map((id) => <div key={id} class="line"><Avatar id={id} size={28} /><b>{nameOf(id, s)}</b></div>)}</section>)}</div>
    </div>
  ));
}

export const DayLine = ({ at }: { at: number }) => <div class="dayline" role="separator"><span>{day(at)}</span></div>;
export const NewLine = () => <div class="newline" role="separator"><span>{t('chat.new')}</span></div>;

/** A message in a list of results: where it is, and it opens there. */
export function Found({ sid, m, onOpen, where = true }: { sid: string; m: Msg; onOpen?: () => void; where?: boolean }) {
  const s = spaceOf(sid);
  if (!s || !spaceIds.value.includes(sid)) return null;
  const ch = channelOf(s, m.ch);
  const at = roomOfMsg(m);
  return (
    <div class="found" role="button" tabIndex={0} onKeyDown={(e) => e.key === 'Enter' && e.currentTarget.click()} onClick={(e) => { if ((e.target as Element).closest('a,button,input,video,audio')) return; if (ch?.type === 'forum' && !m.th) openThread(sid, m.ch + '/' + m.id); else openAt(sid, at, m.id); onOpen?.(); }}>
      {where && <div class="found-where"><SpaceIcon id={sid} size={18} /><span>{s.kind === 'community' ? <>{s.name}<Icon n="chevRight" size={13} />#{ch?.name}{splitRoom(at)[1] && <Icon n="thread" size={13} />}</> : m.ch === dmCh ? plainText(s.kind === 'dm' && s.peer ? nameOf(s.peer) : s.name, s) : ''}</span></div>}
      <MessageRow m={m} sid={sid} cont={false} plain />
    </div>
  );
}
