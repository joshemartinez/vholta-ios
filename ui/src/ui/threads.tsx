import { useEffect, useRef, useState } from 'preact/hooks';
import { api, fileURL } from '../api';
import { ago, fullDate, num, t, tn, why } from '../i18n';
import { Icon } from '../icons';
import { pickFiles } from '../media';
import { ios } from '../phone';
import { channelOf, has, me, nameOf, on, openThread, patchUI, side, splitRoom, thread, ui } from '../store';
import { P, type ChannelView, type Msg, type Space, type Thread } from '../types';
import { addFiles, dropPending, takeFiles, trayOf } from '../upload';
import { Messages, focused } from './chat';
import { reader } from './reader';
import { LinkTray, readyCards } from './links';
import { withEmojis } from '../emoji';
import { isImage } from './files';
import { Area, Avatar, Badge, Btn, Dialog, Empty, Field, IconBtn, Input, Seg, attempt, confirmBox, cx, openMenu, openModal, type MenuItem } from './kit';
import { plainText } from '../md';
import { MessageRow, mayWrite } from './message';
import { openEmoji } from './picker';

/** What hangs from a message: how many answers and who gave the last ones. */
export function ThreadLine({ x, s }: { x: Thread; s: Space }) {
  if (!x.n && !x.closed) return null;
  const open = side.value === 'thread' && thread.value?.room === x.ch + '/' + x.id;
  return (
    <button type="button" class={cx('threadline', open && 'on', !!x.unread && 'unread')} onClick={() => openThread(s.id, x.ch + '/' + x.id)}>
      <span class="faces">{(x.who ?? []).slice(0, 3).map((id) => <Avatar key={id} id={id} size={20} />)}</span>
      <b>{tn('thread.count', x.n)}</b>
      {!!x.pings && <Badge n={x.pings} />}
      {x.closed ? <span class="dimmed"><Icon n="lock" size={13} />{t('thread.closed')}</span> : !!x.last && <span class="dimmed">{ago(x.last)}</span>}
    </button>
  );
}

/** How a thread is called: its name, or how its first message starts. */
export const threadName = (x: Thread, s: Space) => plainText(x.name ?? '', s) || t('thread.one');

const mayRule = (s: Space, x: Thread) => x.by === me.value || has(channelOf(s, x.ch)?.perms ?? 0, P.messages);

export function askThreadName(s: Space, x: Thread): void {
  const Box = ({ close }: { close: () => void }) => {
    const [name, setName] = useState(x.name ?? '');
    const ok = async () => { if (await attempt(api.setThread(s.id, x.ch + '/' + x.id, { name: name.trim() }).then(() => true), why)) close(); };
    return <Dialog title={t('thread.rename')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit" disabled={!name.trim()}>{t('ui.save')}</Btn></>}><Field label={t('thread.name')}><Input value={name} set={setName} maxLength={100} /></Field></Dialog>;
  };
  openModal((close) => <Box close={close} />);
}
async function askDrop(s: Space, x: Thread): Promise<void> {
  if ((await confirmBox({ title: t('thread.deleteQ'), text: t('thread.deleteText'), ok: t('ui.delete'), danger: true })) === null) return;
  if (await attempt(api.deleteThread(s.id, x.ch + '/' + x.id).then(() => true), why)) side.value = '';
}
export function threadItems(s: Space, x: Thread): (MenuItem | false)[] {
  const room = x.ch + '/' + x.id;
  const forum = channelOf(s, x.ch)?.type === 'forum';
  return [
    { label: t('chat.markRead'), icon: 'check', off: !x.unread, run: () => void api.markRead(s.id, room) },
    { label: t(x.follow ? 'thread.unfollow' : 'thread.follow'), icon: x.follow ? 'bellOff' : 'bell', run: () => void attempt(api.setNotify(s.id, room, x.follow ? 'none' : 'all', 0), why) },
    { sep: true },
    mayRule(s, x) && { label: t('thread.rename'), icon: 'edit', run: () => askThreadName(s, x) },
    mayRule(s, x) && { label: t(x.closed ? 'thread.reopen' : 'thread.close'), icon: x.closed ? 'refresh' : 'lock', run: () => void attempt(api.setThread(s.id, room, { closed: !x.closed }), why) },
    mayRule(s, x) && { label: t(forum ? 'forum.delete' : 'thread.delete'), icon: 'trash', danger: true, run: () => void askDrop(s, x) },
  ];
}

/** A thread next to its channel. */
export function ThreadPanel({ s, c, room }: { s: Space; c: ChannelView; room: string }) {
  const id = splitRoom(room)[1];
  const [x, setX] = useState<Thread | null>(null);
  const [first, setFirst] = useState<Msg | null>(null);
  const [gone, setGone] = useState(false);
  const box = useRef<HTMLElement>(null);
  const forum = c.type === 'forum';
  useEffect(() => {
    let live = true;
    const load = () => {
      void api.thread(s.id, room).then((v) => live && setX(v), () => live && setX({ id, ch: c.id, n: 0 }));
      void api.message(s.id, id).then((m) => live && setFirst(m), () => live && (setFirst(null), setGone(true)));
    };
    load();
    const off = [
      on('thread', (d: { space: string; thread: Thread }) => d.space === s.id && d.thread.id === id && setX(d.thread)),
      on('msg', (d: { space: string; msg: Msg }) => d.space === s.id && d.msg.id === id && setFirst(d.msg)),
      on('msg.del', (d: { space: string; ids: string[] }) => d.space === s.id && d.ids.includes(id) && (setFirst(null), setGone(true))),
      on('reload', (sp: string) => sp === s.id && load()),
    ];
    return () => { live = false; off.forEach((fn) => fn()); };
  }, [s.id, room]);
  const drag = (e: PointerEvent) => {
    const el = e.currentTarget as HTMLElement;
    const right = box.current!.getBoundingClientRect().right;
    el.setPointerCapture(e.pointerId);
    let w = 0;
    const move = (ev: PointerEvent) => { w = Math.round(Math.min(900, Math.max(320, right - ev.clientX))); box.current!.style.width = w + 'px'; };
    el.addEventListener('pointermove', move);
    el.addEventListener('pointerup', () => { el.removeEventListener('pointermove', move); if (w) patchUI({ panel: w }); }, { once: true });
  };
  const name = x?.name ? threadName(x, s) : (first && plainText(first.title || first.text, s)) || t('thread.one');
  return (
    <aside class="panel thread" ref={box} style={{ width: ui.value.panel }}>
      {!ios && <i class="panel-grip" aria-hidden="true" onPointerDown={drag} />}
      <header class="panel-head">
        <Icon n={forum ? 'forum' : 'thread'} size={18} />
        <h2 title={name}>{name}</h2>
        {x && <IconBtn n={x.follow ? 'bell' : 'bellOff'} size={18} side="bottom" active={!!x.follow} label={t(x.follow ? 'thread.following' : 'thread.follow')} onClick={() => void attempt(api.setNotify(s.id, room, x.follow ? 'none' : 'all', 0).then(() => api.thread(s.id, room)).then(setX), why)} />}
        {x && <IconBtn n="more" size={18} side="bottom" label={t('ui.more')} onClick={(e) => openMenu(e.currentTarget, threadItems(s, x), 'bottom', 'end')} />}
        <IconBtn n="close" label={t('ui.close')} onClick={() => (side.value = '')} />
      </header>
      <Messages s={s} c={c} room={room} n={x?.unread} pings={x?.pings} closed={!!x?.closed} top={
        <div class="thread-top">
          {first ? <MessageRow m={first} sid={s.id} cont={false} head /> : gone && <p class="dimmed">{t('thread.firstGone')}</p>}
          {!!x && <p class="thread-sep"><span>{x.n ? tn('thread.count', x.n) : t(forum ? 'forum.noAnswers' : 'thread.none')}</span></p>}
        </div>
      } />
    </aside>
  );
}

type Sort = '' | 'new' | 'busy';
/** The threads of a channel or the posts of a forum, always up to date. */
function useThreads(s: Space, c: ChannelView) {
  const [text, setText] = useState('');
  const [sort, setSort] = useState<Sort>('');
  const [closed, setClosed] = useState(false);
  const [page, setPage] = useState<{ list: Thread[]; total: number } | null>(null);
  const [turn, setTurn] = useState(0);
  const count = useRef(0);
  useEffect(() => {
    let timer = 0;
    const later = () => { clearTimeout(timer); timer = window.setTimeout(() => setTurn((n) => n + 1), 250); };
    const off = [
      on('thread', (d) => d.space === s.id && d.thread.ch === c.id && later()),
      on('msg', (d) => d.space === s.id && splitRoom(d.ch)[0] === c.id && later()),
      on('msg.del', (d) => d.space === s.id && later()),
      on('reload', (id) => id === s.id && later()),
    ];
    return () => { clearTimeout(timer); off.forEach((fn) => fn()); };
  }, [s.id, c.id]);
  useEffect(() => {
    let live = true;
    const x = window.setTimeout(async () => {
      let r = await attempt(api.threads(s.id, c.id, { text: text.trim(), sort, closed }), why);
      while (live && r && r.list.length < Math.min(r.total, count.current)) {
        const more = await api.threads(s.id, c.id, { text: text.trim(), sort, closed, skip: r.list.length }).catch(() => null);
        if (!more?.list.length) break;
        r = { total: more.total, list: [...r.list, ...more.list] };
      }
      if (live && r) { count.current = r.list.length; setPage(r); }
    }, text ? 200 : 0);
    return () => { live = false; clearTimeout(x); };
  }, [s.id, c.id, text, sort, closed, turn]);
  const more = async () => {
    const r = await attempt(api.threads(s.id, c.id, { text: text.trim(), sort, closed, skip: page!.list.length }), why);
    if (r) { count.current = page!.list.length + r.list.length; setPage({ total: r.total, list: [...page!.list, ...r.list] }); }
  };
  return { text, setText, sort, setSort: (v: Sort) => { count.current = 0; setSort(v); }, closed, setClosed: (v: boolean) => { count.current = 0; setClosed(v); }, page, more };
}

/** The first picture that is already here, to show what a post is about. */
const cover = (s: Space, m?: Msg) => {
  const i = m?.files?.findIndex((f, n) => isImage(f) && !f.spoil && m.have?.[n]) ?? -1;
  return i >= 0 ? fileURL(s.id, m!.id, i) : m?.previews?.find((p) => p.i)?.i;
};

function PostCard({ x, s, forum }: { x: Thread; s: Space; forum: boolean }) {
  const m = x.root;
  const pic = forum ? cover(s, m) : undefined;
  const open = side.value === 'thread' && thread.value?.room === x.ch + '/' + x.id;
  const text = m ? plainText(m.text, s) || (m.files?.length ? m.files[0].name : m.poll?.q ?? '') : '';
  const likes = (m?.react ?? []).filter((r) => !r.e.startsWith('poll:')).reduce((n, r) => n + r.u.length, 0);
  return (
    <button type="button" class={cx('post', open && 'on', !!x.unread && 'unread')} onClick={() => openThread(s.id, x.ch + '/' + x.id)} onContextMenu={(e) => openMenu(e, threadItems(s, x))}>
      <span class="post-main">
        <span class="post-by">{x.by && <Avatar id={x.by} size={20} />}<b>{x.by ? nameOf(x.by, s) : t('thread.firstGone')}</b>{!!x.at && <time title={fullDate(x.at)}>{ago(x.at)}</time>}{m?.pinned && <Icon n="pin" size={13} />}{x.closed && <Icon n="lock" size={13} />}</span>
        <strong>{threadName(x, s)}</strong>
        {text && text !== threadName(x, s) && <span class="post-text">{text.slice(0, 260)}</span>}
        <span class="post-foot">
          <span class="faces">{(x.who ?? []).slice(0, 3).map((id) => <Avatar key={id} id={id} size={18} />)}</span>
          <span><Icon n="message" size={14} />{num(x.n)}</span>
          {likes > 0 && <span><Icon n="react" size={14} />{num(likes)}</span>}
          {!!x.last && <span>{t('forum.last', { t: ago(x.last) })}</span>}
          {!!x.pings && <Badge n={x.pings} />}
        </span>
      </span>
      {pic && <img src={pic} alt="" loading="lazy" draggable={false} />}
    </button>
  );
}

const Sorts = ({ v }: { v: ReturnType<typeof useThreads> }) => (
  <Seg value={v.closed ? 'closed' : v.sort} set={(x) => { v.setClosed(x === 'closed'); if (x !== 'closed') v.setSort(x as Sort); }} label={t('forum.sort')}
    options={[{ v: '', label: t('forum.active') }, { v: 'new', label: t('forum.new') }, { v: 'busy', label: t('forum.busy') }, { v: 'closed', label: t('forum.closed') }]} />
);

/** A channel made of posts instead of a line of messages. */
export function ForumView({ s, c }: { s: Space; c: ChannelView }) {
  const v = useThreads(s, c);
  const may = mayWrite(s, c.id);
  const see = focused.value && (c.n || c.pings);
  useEffect(() => { if (see) reader.read(s.id, c.id); return () => reader.release(s.id + '/' + c.id); }, [see, c.id]);
  return (
    <div class="forum">
      <div class="forum-head">
        <div class="forum-line">
          <span class="search-box"><Icon n="search" size={16} /><Input value={v.text} set={v.setText} placeholder={t('forum.find')} aria-label={t('forum.find')} /></span>
          {may && <Btn kind="primary" icon="plus" onClick={() => newPost(s, c)}>{t('forum.post')}</Btn>}
        </div>
        <Sorts v={v} />
      </div>
      <div class="forum-list">
        {v.page?.list.map((x) => <PostCard key={x.id} x={x} s={s} forum />)}
        {v.page && !v.page.list.length && (v.text || v.closed ? <Empty icon="search" title={t('search.none')} /> : <Empty icon="forum" title={t('forum.empty')} text={c.topic || t('forum.emptyText')}>{may && <Btn kind="primary" icon="plus" onClick={() => newPost(s, c)}>{t('forum.post')}</Btn>}</Empty>)}
        {v.page && v.page.list.length < v.page.total && <Btn wide onClick={() => void v.more()}>{t('ui.more')}</Btn>}
      </div>
    </div>
  );
}

/** Every thread of a channel. */
export function ThreadsPanel({ s, c }: { s: Space; c: ChannelView }) {
  const v = useThreads(s, c);
  return (
    <aside class="panel">
      <header class="panel-head"><h2>{t('thread.all')}</h2>{!!v.page?.total && <span class="count">{num(v.page.total)}</span>}<IconBtn n="close" label={t('ui.close')} onClick={() => (side.value = '')} /></header>
      <div class="search-form"><span class="search-box"><Icon n="search" size={16} /><Input value={v.text} set={v.setText} placeholder={t('thread.find')} aria-label={t('thread.find')} /></span><Sorts v={v} /></div>
      <div class="panel-body">
        {v.page?.list.map((x) => <PostCard key={x.id} x={x} s={s} forum={false} />)}
        {v.page && !v.page.list.length && <Empty icon="thread" title={t(v.text ? 'search.none' : 'thread.noneYet')} text={v.text ? undefined : t('thread.noneText')} />}
        {v.page && v.page.list.length < v.page.total && <Btn wide onClick={() => void v.more()}>{t('ui.more')}</Btn>}
      </div>
    </aside>
  );
}

export function newPost(s: Space, c: ChannelView): void {
  const key = `${s.id}/${c.id}#new`;
  const Box = ({ close }: { close: () => void }) => {
    const [title, setTitle] = useState('');
    const [text, setText] = useState(ui.peek().drafts[key] ?? '');
    const [busy, setBusy] = useState(false);
    const area = useRef<HTMLDivElement>(null);
    const files = trayOf(key).value;
    const attach = has(c.perms, P.attach);
    const change = (v: string) => {
      setText(v);
      const d = { ...ui.peek().drafts };
      if (v.trim()) d[key] = v.slice(0, 8000); else delete d[key];
      patchUI({ drafts: d });
    };
    const insert = (x: string) => {
      const el = area.current?.querySelector('textarea');
      const a = el?.selectionStart ?? text.length;
      change(text.slice(0, a) + x + text.slice(el?.selectionEnd ?? a));
      requestAnimationFrame(() => { el?.focus(); el?.setSelectionRange(a + x.length, a + x.length); });
    };
    const ok = async () => {
      setBusy(true);
      const said = withEmojis(text.trim());
      const m = await attempt((async () => api.send(s.id, c.id, { title: title.trim(), text: said, files: files.length ? await takeFiles(key) : undefined, previews: readyCards(said) }))(), why);
      setBusy(false);
      if (!m) return;
      change('');
      close();
      openThread(s.id, c.id + '/' + m.id);
    };
    return (
      <Dialog title={t('forum.post')} sub={'#' + c.name} onClose={close} onSubmit={() => void ok()} foot={<>
        {attach && <Btn kind="ghost" icon="clip" onClick={() => void pickFiles().then((l) => addFiles(key, l))}>{t('chat.attach')}</Btn>}
        <IconBtn n="smile" label={t('emo.title')} onClick={(e) => openEmoji(e.currentTarget, s, (x) => insert(x))} />
        <span class="grow" /><Btn kind="primary" type="submit" busy={busy} disabled={!title.trim() || (!text.trim() && !files.length)}>{t('poll.publish')}</Btn>
      </>}>
        <Field label={t('forum.title')} right={`${title.length}/100`}><Input value={title} set={setTitle} maxLength={100} placeholder={t('forum.titleEx')} data-autofocus /></Field>
        <div ref={area}><Field label={t('forum.text')}><Area value={text} set={change} rows={8} maxLength={4000} spellcheck onPaste={(e) => { const l = [...(e.clipboardData?.files ?? [])]; if (l.length && attach) { e.preventDefault(); addFiles(key, l); } }} /></Field></div>
        <LinkTray text={text} />
        {files.length > 0 && <div class="tray inline">{files.map((f) => <div key={f.id} class={cx('tray-item', f.error && 'bad')}>{f.preview ? <img src={f.preview} alt="" /> : <Icon n="file" size={34} />}<b title={f.name}>{f.name}</b>{f.p < 1 && !f.error && <i class="bar"><i style={{ width: f.p * 100 + '%' }} /></i>}<span class="tray-tools"><IconBtn n="trash" size={16} danger label={t('ui.remove')} onClick={() => dropPending(key, f.id)} /></span></div>)}</div>}
      </Dialog>
    );
  };
  openModal((close) => <Box close={close} />);
}

/** The threads we follow, under their channel in the list. */
export function ThreadList({ s, c }: { s: Space; c: ChannelView }) {
  const list = c.threads ?? [];
  if (!list.length) return null;
  return (
    <div class="threadlist">
      {[...list].sort((a, b) => (b.last ?? 0) - (a.last ?? 0)).map((x) => {
        const open = side.value === 'thread' && thread.value?.space === s.id && thread.value.room === c.id + '/' + x.id;
        return (
          <button type="button" key={x.id} class={cx('chan sub', open && 'on', !!x.unread && x.notify !== 'none' && 'unread')} onClick={() => openThread(s.id, c.id + '/' + x.id)} onContextMenu={(e) => openMenu(e, threadItems(s, x))}>
            <span>{threadName(x, s)}</span>{!!x.pings && <Badge n={x.pings} />}
          </button>
        );
      })}
    </div>
  );
}
