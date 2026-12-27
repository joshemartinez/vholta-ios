import { signal } from '@preact/signals';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { ios, phone } from '../phone';
import { api, uploadFile } from '../api';
import { runCommand, usable } from '../commands';
import { findEmoji, usedEmoji, withEmojis } from '../emoji';
import { bytes, length, num, t, tn, until, why } from '../i18n';
import { Icon, type IconName } from '../icons';
import { Recorder, pickFiles } from '../media';
import { channelOf, colorOf, has, isBlocked, me, memberOf, nameOf, orderedChannels, patchUI, settings, splitRoom, typing, ui, userOf } from '../store';
import { look } from '../theme';
import { P, type Draft, type Msg, type Space } from '../types';
import { addFiles, dropPending, spoilPending, takeFiles, trayOf } from '../upload';
import { EmojiFace } from '../md';
import { Avatar, Btn, IconBtn, attempt, cx, openMenu, spaceName, toast, useGrow, useTick } from './kit';
import { editing, replying } from './message';
import { customCode, openEmoji } from './picker';
import { askPoll } from './places';
import { LinkTray, readyCards } from './links';
import { askPlan, mayPlan } from './plans';

/** Lets other parts write in the box: mentions from a menu, dropped files… */
export const insert = signal<{ text: string; n: number; room: string }>({ text: '', n: 0, room: '' });
let lastBox = ''; // the one that was used last
export const writeIn = (text: string, room = lastBox) => (insert.value = { text, n: insert.peek().n + 1, room });

const maxText = 4000;
interface Choice { key: string; face: preact.ComponentChildren; name: string; hint?: string; color?: string; put: string }

/** `ch`: a channel or a thread. */
export function Composer({ s, ch, last, sent, closed: closed0 }: { s: Space; ch: string; last: () => Msg | undefined; sent: () => void; closed?: boolean }) {
  const room = s.id + '/' + ch;
  const c = channelOf(s, ch);
  const [text, setText] = useState(ui.peek().drafts[room] ?? '');
  const [caret, setCaret] = useState(0);
  const [pick, setPick] = useState(0);
  const [closed, setClosed] = useState('');
  const [rec, setRec] = useState<Recorder | null>(null);
  const [busy, setBusy] = useState(false);
  const [next, setNext] = useState(0); // slow mode: when we may write again
  const box = useRef<HTMLTextAreaElement>(null);
  const tray = trayOf(room);
  const files = tray.value;
  const reply = replying.value[room];
  const lastTyping = useRef(0);
  useGrow(box, text, 260);
  useTick(1000, next > Date.now());

  const save = (v: string) => {
    const d = { ...ui.peek().drafts };
    if (v.trim()) d[room] = v.slice(0, 8000);
    else delete d[room];
    patchUI({ drafts: d });
  };
  const change = (v: string, at?: number) => {
    setText(v);
    save(v);
    if (at !== undefined) requestAnimationFrame(() => { box.current?.setSelectionRange(at, at); setCaret(at); });
  };
  useLayoutEffect(() => { // at once: a moment later it would take the keys from whatever comes next
    lastBox = room;
    if (!matchMedia('(pointer: coarse)').matches) box.current?.focus({ preventScroll: true });
    return () => { if (lastBox === room) lastBox = room.split('/').slice(0, 2).join('/'); };
  }, [room]);
  useEffect(() => {
    if (!insert.value.n || !insert.value.text || insert.value.room !== room) return;
    const el = box.current;
    const add = insert.value.text;
    insert.value = { text: '', n: 0, room: '' };
    const a = el?.selectionStart ?? text.length;
    const b = el?.selectionEnd ?? a;
    const gap = a > 0 && !/\s$/.test(text.slice(0, a)) ? ' ' : '';
    change(text.slice(0, a) + gap + add + text.slice(b), a + gap.length + add.length);
    if (!ios) el?.focus();
  }, [insert.value]);

  // Suggestions for @someone, #channel, :emoji: and /command

  const word = useMemo(() => {
    const before = text.slice(0, caret);
    if (/^\/\w*$/.test(before) && !text.includes('\n')) return { kind: '/', q: before.slice(1), from: 0 };
    const m = /(^|[\s(])([@#:])([^\s@#:]{0,32})$/.exec(before);
    if (!m || (m[2] === ':' && m[3].length < 2)) return null;
    return { kind: m[2], q: m[3], from: caret - m[3].length - 1 };
  }, [text, caret]);
  const choices = useMemo<Choice[]>(() => {
    if (!word || closed === word.kind + word.from) return [];
    const q = word.q.toLowerCase();
    const hit = (x: string) => x.toLowerCase().includes(q);
    if (word.kind === '/') return [...botCommands(s, ch).filter((x) => x.n.startsWith(q)).slice(0, 8).map((x) => ({ key: x.bot.id + x.n, face: <Icon n="bot" size={18} />, name: '/' + x.n, hint: (x.d ? x.d + ' · ' : '') + x.bot.name, put: '/' + x.n + ' ' })), ...usable({ s, ch }).filter((x) => x.name.startsWith(q)).slice(0, 12).map((x) => ({ key: x.name, face: <Icon n="terminal" size={18} />, name: '/' + x.name + (x.args ? ' ' + t(x.args) : ''), hint: t(x.text), put: '/' + x.name + ' ' }))];
    if (word.kind === '#') return s.kind !== 'community' ? [] : orderedChannels(s).filter((x) => x.type !== 'category' && hit(x.name)).slice(0, 10).map((x) => ({ key: x.id, face: <Icon n={x.type === 'voice' ? 'volume' : x.type === 'forum' ? 'forum' : 'hash'} size={18} />, name: x.name, put: `<#${x.id}> ` }));
    if (word.kind === ':') {
      const own = (s.emojis ?? []).filter((e) => hit(e.name)).slice(0, 6).map((e) => ({ key: e.id, face: <EmojiFace e={customCode(e)} s={s} />, name: ':' + e.name + ':', put: customCode(e) + ' ' }));
      return [...own, ...findEmoji(word.q, 10 - own.length).map((e) => ({ key: e.e, face: <span class="emo">{e.e}</span>, name: ':' + e.code + ':', put: e.e + ' ' }))];
    }
    const people = s.members.filter((m) => hit(nameOf(m.id, s)) || hit(userOf(m.id).name)).sort((a, b) => +nameOf(b.id, s).toLowerCase().startsWith(q) - +nameOf(a.id, s).toLowerCase().startsWith(q)).slice(0, 8)
      .map((m) => ({ key: m.id, face: <Avatar id={m.id} size={24} status />, name: nameOf(m.id, s), hint: userOf(m.id).tag, color: colorOf(m.id, s), put: `<@${m.id}> ` }));
    const all: Choice[] = [];
    if (s.kind !== 'dm' && (s.kind === 'group' || has(c?.perms ?? 0, P.all))) {
      if ('everyone'.startsWith(q)) all.push({ key: 'everyone', face: <Icon n="users" size={18} />, name: '@everyone', hint: t('chat.everyone'), put: '@everyone ' });
      if ('here'.startsWith(q)) all.push({ key: 'here', face: <Icon n="users" size={18} />, name: '@here', hint: t('chat.here'), put: '@here ' });
    }
    const roles = s.roles.filter((r) => r.id !== 'everyone' && hit(r.name) && (r.mention || has(c?.perms ?? 0, P.all))).slice(0, 5).map((r) => ({ key: r.id, face: <Icon n="shield" size={18} />, name: '@' + r.name, color: r.color, put: `<@&${r.id}> ` }));
    return [...people, ...all, ...roles];
  }, [word, closed, s]);
  const at = Math.min(pick, choices.length - 1);
  const choose = (x: Choice) => {
    if (word!.kind === ':') usedEmoji(x.put.trim());
    change(text.slice(0, word!.from) + x.put + text.slice(caret), word!.from + x.put.length);
    setPick(0);
    box.current?.focus();
  };

  const send = async (extra?: Partial<Draft>) => {
    if (busy) return;
    let draft: Draft = { text: withEmojis(text.trim()), ...extra };
    if (!draft.text && !files.length && !draft.files?.length) return;
    if (draft.text.length > maxText) return toast(t('err.too_long'), 'bad');
    setBusy(true);
    try {
      const forBot = !extra && botCommands(s, ch).some((x) => x.n === /^\/(\S+)/.exec(text)?.[1]?.toLowerCase());
      if (!extra && !forBot && text.startsWith('/') && !text.startsWith('//')) {
        const r = await runCommand(text.trim(), { s, ch });
        if (r === null) return change('');
        if (r) draft = r;
      }
      if (!extra && files.length) draft.files = await takeFiles(room);
      if (!extra && draft.text) draft.previews = readyCards(draft.text);
      if (reply) {
        draft.reply = reply.id;
        if (reply.quiet) draft.noping = true;
      }
      if (!extra) change('');
      const quiet = { ...replying.peek() };
      delete quiet[room];
      replying.value = quiet;
      lastTyping.current = 0;
      try {
        await api.send(s.id, ch, draft);
      } catch (e) {
        if (!extra) change(draft.text); // give it back
        throw e;
      }
      if (c?.slow && !has(c.perms, P.messages)) setNext(Date.now() + c.slow * 1000);
      sent();
    } catch (e) {
      toast(why(e), 'bad');
    } finally {
      setBusy(false);
      box.current?.focus({ preventScroll: true });
    }
  };

  const wrap = (mark: string) => {
    const el = box.current!;
    const [a, b] = [el.selectionStart, el.selectionEnd];
    const on = text.slice(a - mark.length, a) === mark && text.slice(b, b + mark.length) === mark;
    const v = on ? text.slice(0, a - mark.length) + text.slice(a, b) + text.slice(b + mark.length) : text.slice(0, a) + mark + text.slice(a, b) + mark + text.slice(b);
    const d = on ? -mark.length : mark.length;
    setText(v);
    save(v);
    requestAnimationFrame(() => { el.focus(); el.setSelectionRange(a + d, b + d); });
  };

  const key = (e: KeyboardEvent) => {
    if (e.isComposing) return;
    if (choices.length) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); return setPick((at + (e.key === 'ArrowDown' ? 1 : -1) + choices.length) % choices.length); }
      if (e.key === 'Tab' || (e.key === 'Enter' && !e.shiftKey && !(word!.kind === '/' && text.trim() === choices[at].put.trim()))) { e.preventDefault(); return choose(choices[at]); }
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); return setClosed(word!.kind + word!.from); }
    }
    if (e.ctrlKey && !e.shiftKey && !e.altKey) {
      const mark = { b: '**', i: '*', u: '__' }[e.key.toLowerCase()];
      if (mark) { e.preventDefault(); return wrap(mark); }
    }
    if (e.key === 'Enter' && !e.shiftKey && !phone) {
      const open = (text.slice(0, caret).match(/```/g)?.length ?? 0) % 2 === 1; // a new line inside a code block
      if (open) return;
      e.preventDefault();
      return void send();
    }
    if (e.key === 'ArrowUp' && !text) {
      const m = last();
      if (m) { e.preventDefault(); editing.value = m.id; }
    }
    if (e.key === 'Escape' && reply) {
      e.preventDefault();
      const r = { ...replying.peek() };
      delete r[room];
      replying.value = r;
    }
  };

  const paste = (e: ClipboardEvent) => {
    const list = [...(e.clipboardData?.files ?? [])];
    if (list.length && has(c?.perms ?? 0, P.attach)) {
      e.preventDefault();
      addFiles(room, list);
    }
  };

  const record = async () => {
    try {
      setRec(await Recorder.open(settings.peek().mic, () => undefined));
    } catch {
      toast(t('call.noMic'), 'bad');
    }
  };
  const finishRecord = async () => {
    const r = rec!;
    setRec(null);
    const clip = await r.finish();
    if (clip.dur < 0.6) return;
    const info = await attempt(uploadFile(clip.blob, 'voice.webm', 'audio/webm'), why);
    if (info) await send({ text: '', files: [{ ...info, dur: clip.dur, wave: clip.wave, voice: true }] });
  };

  const late = memberOf(s, me.value)?.timeout;
  if (c?.locked) return <div class="composer off"><Icon n="lock" size={18} />{t('chat.waitKey')}</div>;
  if (s.kind === 'dm' && s.peer && isBlocked(s.peer)) return <div class="composer off"><Icon n="ban" size={18} />{t('chat.youBlocked')}<Btn small onClick={() => void api.block(s.peer!, false)}>{t('friend.unblock')}</Btn></div>;
  if (late && late > Date.now()) return <div class="composer off"><Icon n="timer" size={18} />{t('chat.timeout', { t: until(late) })}</div>;
  if (!has(c?.perms ?? 0, P.send)) return <div class="composer off"><Icon n="lock" size={18} />{t('chat.readOnly')}</div>;
  if (closed0 && !has(c?.perms ?? 0, P.messages)) return <div class="composer off"><Icon n="lock" size={18} />{t('thread.closedText')}</div>;

  const wait = Math.max(0, Math.ceil((next - Date.now()) / 1000));
  const left = maxText - text.length;
  const attach = has(c?.perms ?? 0, P.attach);
  const empty = !text.trim() && !files.length;
  const plus = (e: MouseEvent) => openMenu(e.currentTarget as Element, [
    attach && { label: t('chat.attach'), icon: 'upload', run: () => void pickFiles().then((l) => addFiles(room, l)) },
    { label: t('poll.make'), icon: 'poll', run: () => askPoll(s, ch) },
    !splitRoom(ch)[1] && mayPlan(s) && { label: t('plan.new'), icon: 'plan', run: () => askPlan(s) },
    attach && { label: t('voice.record'), icon: 'mic', run: () => void record() },
    { label: t('cmd.open'), icon: 'terminal', run: () => { change('/' + text, 1); box.current?.focus(); } },
  ], 'top', 'start');
  const place = splitRoom(ch)[1] ? t('thread.writeIn') : s.kind === 'community' ? t('chat.writeIn', { name: '#' + (c?.name ?? '') }) : t('chat.writeTo', { name: spaceName(s) });
  const marks: [IconName, string, string][] = [['bold', '**', t('fmt.bold')], ['italic', '*', t('fmt.italic')], ['underline', '__', t('fmt.underline')], ['spoiler', '||', t('msg.spoiler')]];

  return (
    <div class={cx('composer', !empty && 'full')} data-room={room} onFocusCapture={() => (lastBox = room)}>
      {choices.length > 0 && (
        <div class="suggest" role="listbox">
          <h4>{t(word!.kind === '/' ? 'cmd.title' : word!.kind === '#' ? 'chat.channels' : word!.kind === ':' ? 'emo.title' : 'chat.members')}</h4>
          {choices.map((x, i) => <button type="button" key={x.key} role="option" aria-selected={i === at} class={cx(i === at && 'on')} onPointerEnter={() => setPick(i)} onPointerDown={(e) => { e.preventDefault(); choose(x); }}><span class="suggest-face">{x.face}</span><b style={{ color: x.color }}>{x.name}</b>{x.hint && <span>{x.hint}</span>}</button>)}
        </div>
      )}
      {reply && (
        <div class="reply-bar">
          <Icon n="reply" size={16} /><span>{t('msg.replying', { name: nameOf(reply.from, s) })}</span>
          {reply.from !== me.value && <button type="button" class={cx('quiet', !reply.quiet && 'on')} aria-pressed={!reply.quiet} data-tip={t('msg.pingHint')} onClick={() => (replying.value = { ...replying.peek(), [room]: { ...reply, quiet: !reply.quiet } })}><Icon n="at" size={14} />{t(reply.quiet ? 'ui.off' : 'ui.on')}</button>}
          <IconBtn n="close" size={16} label={t('ui.cancel')} onClick={() => { const r = { ...replying.peek() }; delete r[room]; replying.value = r; }} />
        </div>
      )}
      {files.length > 0 && (
        <div class="tray">
          {files.map((f) => (
            <div key={f.id} class={cx('tray-item', f.error && 'bad', f.spoil && 'spoil')}>
              {f.preview ? <img src={f.preview} alt="" /> : <Icon n="file" size={34} />}
              <b title={f.name}>{f.name}</b><small>{f.error ?? bytes(f.size)}</small>
              {f.p < 1 && !f.error && <i class="bar"><i style={{ width: f.p * 100 + '%' }} /></i>}
              <span class="tray-tools">
                {f.preview && <IconBtn n={f.spoil ? 'eye' : 'eyeOff'} size={16} label={t(f.spoil ? 'file.unspoil' : 'file.spoil')} onClick={() => spoilPending(room, f.id)} />}
                <IconBtn n="trash" size={16} danger label={t('ui.remove')} onClick={() => dropPending(room, f.id)} />
              </span>
            </div>
          ))}
        </div>
      )}
      <LinkTray text={text} />
      {rec ? <RecordBar rec={rec} cancel={() => { rec.cancel(); setRec(null); }} ok={() => void finishRecord()} /> : (
        <div class="composer-row">
          <IconBtn n="plus" label={t('chat.add')} class="plus" onClick={plus} />
          <textarea ref={box} rows={1} value={text} placeholder={place} aria-label={place} spellcheck onKeyDown={key} onPaste={paste}
            onInput={(e) => {
              const v = e.currentTarget.value;
              setText(v);
              save(v);
              setCaret(e.currentTarget.selectionStart);
              setPick(0);
              setClosed('');
              if (v && !v.startsWith('/') && Date.now() - lastTyping.current > 5000) { lastTyping.current = Date.now(); void api.typing(s.id, ch); }
            }}
            onSelect={(e) => setCaret(e.currentTarget.selectionStart)} />
          <div class="composer-side">
            {left < 400 && <span class={cx('remain', left < 0 && 'over')}>{num(left)}</span>}
            {wait > 0 && <span class="slow" data-tip={t('chat.slow')}><Icon n="timer" size={14} />{length(wait)}</span>}
            {(look.value === 'retro' || look.value === 'modern') && <span class="marks">{marks.map(([n, m, l]) => <IconBtn key={n} n={n} size={16} label={l} onPointerDown={(e) => e.preventDefault()} onClick={() => wrap(m)} />)}</span>}
            <IconBtn n="smile" label={t('emo.title')} onClick={(e) => openEmoji(e.currentTarget, s, (x) => writeIn(x, room), 'top', attach ? (d) => void send({ text: '', ...d }) : undefined)} />
            {empty && attach && <IconBtn n="mic" label={t('voice.record')} onClick={() => void record()} />}
            <button type="button" class="send" disabled={empty || busy || wait > 0} aria-label={t('msg.send')} data-tip={t('msg.send')}
              onMouseDown={(e) => { if (ios && document.activeElement === box.current) e.preventDefault(); }}
              onClick={() => void send()}><Icon n="send" size={look.value === 'retro' ? 30 : 19} /><b>{t('msg.send')}</b></button>
          </div>
        </div>
      )}
    </div>
  );
}

/** What the bots of a channel answer to. */
const botCommands = (s: Space, room: string) => (s.bots ?? []).filter((b) => b.chs.includes(splitRoom(room)[0])).flatMap((b) => (b.cmds ?? []).map((c) => ({ ...c, bot: b })));

function RecordBar({ rec, cancel, ok }: { rec: Recorder; cancel: () => void; ok: () => void }) {
  useTick(80);
  const sec = (Date.now() - rec.started) / 1000;
  useEffect(() => { if (sec > 600) ok(); }, [sec > 600]);
  return (
    <div class="composer-row recording">
      <IconBtn n="trash" danger label={t('voice.discard')} onClick={cancel} />
      <i class="rec-dot" /><time>{length(sec)}</time>
      <div class="wave live">{Array.from({ length: 64 }, (_, i) => rec.recent(64)[i - (64 - rec.recent(64).length)] ?? 0).map((h, i) => <i key={i} class="on" style={{ height: Math.max(6, h * 100) + '%' }} />)}</div>
      <button type="button" class="send" aria-label={t('msg.send')} onClick={ok} data-tip={t('msg.send')}><Icon n="send" size={19} /><b>{t('msg.send')}</b></button>
    </div>
  );
}

export function Typing({ s, ch }: { s: Space; ch: string }) {
  const list = Object.entries(typing.value[s.id + '/' + ch] ?? {}).filter(([u, x]) => x > Date.now() && u !== me.value && !isBlocked(u)).map(([u]) => u);
  return (
    <div class={cx('typing', list.length > 0 && 'on')} aria-live="polite">
      {list.length > 0 && <><i class="dots"><i /><i /><i /></i><span>{list.length > 3 ? t('chat.typingMany') : tn('chat.typing', list.length, { names: list.map((u) => nameOf(u, s)).join(', ') })}</span></>}
    </div>
  );
}
