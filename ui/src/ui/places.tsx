import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { api } from '../api';
import { num, t, tn, why, type Key } from '../i18n';
import { Icon, type IconName } from '../icons';
import { loadImage, pickFiles, toAvatar, type Crop } from '../media';
import {
  allSpaces, boards, channelOf, dmCh, friends, go, has, me, memberOf, nameOf, orderedChannels, spaceOf, userOf,
} from '../store';
import { P, type Channel, type ChannelView, type Msg, type Override, type Space, type Template } from '../types';
import {
  Area, Avatar, Btn, Check, Dialog, Empty, Field, IconBtn, Input, Note, Pick, Row, Seg, SpaceIcon, attempt, confirmBox, copyText, cx, initials, openModal, spaceName, toast,
} from './kit';

// Pictures for people and places

/** Choose a picture and the part of it that will be shown. */
export async function choosePicture(max = 62 << 10): Promise<string | null> {
  const [f] = await pickFiles('image/png,image/jpeg,image/gif,image/webp', false);
  return f ? cropPicture(f, max) : null;
}
async function cropPicture(f: File, max: number): Promise<string | null> {
  let img: HTMLImageElement;
  try {
    img = await loadImage(f);
  } catch {
    toast(t('err.bad_image'), 'bad');
    return null;
  }
  const url = URL.createObjectURL(f);
  return new Promise((done) => {
    let out: string | null = null;
    const Box = ({ close }: { close: () => void }) => {
      const [c, set] = useState<Crop>({ x: 0.5, y: 0.5, zoom: 1 });
      const [busy, setBusy] = useState(false);
      useEffect(() => () => { URL.revokeObjectURL(url); done(out); }, []);
      // Work in fractions of the crop square so the preview follows the available width.
      const k = c.zoom / Math.min(img.naturalWidth, img.naturalHeight);
      const [w, h] = [img.naturalWidth * k, img.naturalHeight * k];
      const lim = (v: number, len: number) => Math.min(1 - 0.5 / len, Math.max(0.5 / len, v));
      const [x, y] = [lim(c.x, w), lim(c.y, h)];
      const drag = (e: PointerEvent) => {
        const el = e.currentTarget as HTMLElement;
        el.setPointerCapture(e.pointerId);
        const scale = el.clientWidth;
        let [px, py, cx0, cy0] = [e.clientX, e.clientY, x, y];
        const move = (ev: PointerEvent) => {
          cx0 = lim(cx0 - (ev.clientX - px) / (w * scale), w);
          cy0 = lim(cy0 - (ev.clientY - py) / (h * scale), h);
          [px, py] = [ev.clientX, ev.clientY];
          set((v) => ({ ...v, x: cx0, y: cy0 }));
        };
        el.addEventListener('pointermove', move);
        el.addEventListener('pointerup', () => el.removeEventListener('pointermove', move), { once: true });
      };
      const ok = async () => {
        setBusy(true);
        out = (await attempt(toAvatar(f, { ...c, x, y }, 256, max), () => t('err.bad_image'))) ?? null;
        close();
      };
      return (
        <Dialog title={t('pic.crop')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit" busy={busy}>{t('ui.use')}</Btn></>}>
          <div class="crop" onPointerDown={drag} onWheel={(e) => { e.preventDefault(); set((v) => ({ ...v, zoom: Math.min(6, Math.max(1, v.zoom * (e.deltaY > 0 ? 0.92 : 1.08))) })); }}>
            <img src={url} alt="" draggable={false} style={{ width: w * 100 + '%', height: h * 100 + '%', left: (0.5 - x * w) * 100 + '%', top: (0.5 - y * h) * 100 + '%' }} />
          </div>
          <input type="range" min={1} max={6} step={0.01} value={c.zoom} aria-label={t('pic.zoom')} style={{ '--p': ((c.zoom - 1) / 5) * 100 + '%' }} onInput={(e) => set({ ...c, zoom: +e.currentTarget.value })} />
          {f.type === 'image/gif' && <p class="dimmed">{t('pic.gif')}</p>}
        </Dialog>
      );
    };
    openModal((close) => <Box close={close} />);
  });
}
export function IconPick({ value, set, name, round }: { value: string; set: (v: string) => void; name: string; round?: boolean }) {
  return (
    <div class="iconpick">
      <button type="button" class={cx('iconpick-face', round && 'round')} aria-label={t('pic.choose')} onClick={() => void choosePicture(round ? 62 << 10 : 90 << 10).then((x) => x && set(x))}>{value ? <img src={value} alt="" /> : <b>{name ? initials(name) : <Icon n="photo" size={26} />}</b>}<span><Icon n="edit" size={14} /></span></button>
      {value && <button type="button" class="link" onClick={() => set('')}>{t('ui.remove')}</button>}
    </div>
  );
}

// Communities

const templates: { id: string; icon: IconName; cats: [Key | '', Key[], Key[], Key[]?][] }[] = [
  { id: 'friends', icon: 'smile', cats: [['', ['tpl.general', 'tpl.photos'], ['tpl.lounge']]] },
  { id: 'games', icon: 'zap', cats: [['tpl.info', ['tpl.rules', 'tpl.news'], []], ['tpl.chat', ['tpl.general', 'tpl.clips', 'tpl.offtopic'], []], ['tpl.voice', [], ['tpl.lobby', 'tpl.team1', 'tpl.team2']]] },
  { id: 'study', icon: 'fileText', cats: [['tpl.info', ['tpl.welcome', 'tpl.resources'], []], ['tpl.chat', ['tpl.general', 'tpl.homework'], [], ['tpl.questions']], ['tpl.voice', [], ['tpl.studyRoom']]] },
  { id: 'work', icon: 'folder', cats: [['', ['tpl.general', 'tpl.news'], []], ['tpl.projects', ['tpl.progress'], [], ['tpl.ideas']], ['tpl.voice', [], ['tpl.meeting']]] },
  { id: 'open', icon: 'forum', cats: [['tpl.info', ['tpl.welcome', 'tpl.rules', 'tpl.news'], []], ['tpl.chat', ['tpl.general', 'tpl.introduce'], [], ['tpl.help', 'tpl.ideas']], ['tpl.voice', [], ['tpl.lobby']]] },
  { id: 'empty', icon: 'square', cats: [['', ['tpl.general'], []]] },
];

export function askCreate() { openModal((close) => <Create close={close} />); }
function Create({ close }: { close: () => void }) {
  const [tpl, setTpl] = useState('friends');
  const [name, setName] = useState('');
  const [icon, setIcon] = useState('');
  const [busy, setBusy] = useState(false);
  const [own, setOwn] = useState<Template | null>(null);
  const [code, setCode] = useState('');
  const [err, setErr] = useState('');
  const [from, setFrom] = useState('');
  const mine = allSpaces().filter((s) => s.kind === 'community' && !s.joining && has(s.perms, P.space));
  const read = async (x: string) => {
    setCode(x);
    setErr('');
    setOwn(null);
    if (x.trim()) try { setOwn(await api.readTemplate(x)); } catch (e) { setErr(why(e)); }
  };
  const copyOf = async (id: string) => { setFrom(id); setCode(''); setErr(''); setOwn(id ? (await attempt(api.templateOf(id), why)) ?? null : null); };
  const ok = async () => {
    setBusy(true);
    const cats = tpl === 'own' ? undefined : templates.find((x) => x.id === tpl)!.cats.map(([n, text, voice, forum]) => ({ name: n ? t(n) : '', text: text.map((k) => t(k)), forum: (forum ?? []).map((k) => t(k)), voice: voice.map((k) => t(k)) }));
    const id = await attempt(api.createCommunity(name.trim(), icon, cats ? { categories: cats } : own!), why);
    setBusy(false);
    if (!id) return;
    close();
    go({ space: id });
  };
  return (
    <Dialog title={t('space.create')} sub={t('space.createText')} onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={() => { close(); askJoin(''); }}>{t('space.haveCode')}</Btn><Btn kind="primary" type="submit" busy={busy} disabled={!name.trim() || (tpl === 'own' && !own)}>{t('space.createGo')}</Btn></>}>
      <div class="create-top"><IconPick value={icon} set={setIcon} name={name} /><Field label={t('space.name')}><Input value={name} set={setName} maxLength={60} placeholder={t('space.nameEx')} data-autofocus /></Field></div>
      <div class="field"><span class="field-label">{t('space.start')}</span>
        <div class="tpls" role="radiogroup">{templates.map((x) => <button type="button" key={x.id} role="radio" aria-checked={x.id === tpl} class={cx('tpl', x.id === tpl && 'on')} onClick={() => setTpl(x.id)}><Icon n={x.icon} size={20} /><b>{t(('tpl.' + x.id) as Key)}</b></button>)}
          <button type="button" role="radio" aria-checked={tpl === 'own'} class={cx('tpl', tpl === 'own' && 'on')} onClick={() => setTpl('own')}><Icon n="copy" size={20} /><b>{t('tpl.own')}</b></button></div>
        {tpl === 'own' ? (
          <>
            {mine.length > 0 && <Field label={t('tpl.from')}><Pick value={from} set={(id) => void copyOf(id)} options={[{ v: '', label: t('ui.choose') }, ...mine.map((s) => ({ v: s.id, label: s.name }))]} /></Field>}
            <Field label={t('tpl.code')} error={err}><Area value={code} set={(x) => { setFrom(''); void read(x); }} rows={2} class="input mono" placeholder="vholta:t.…" spellcheck={false} /></Field>
            {own && <OwnPreview tpl={own} />}
          </>
        ) : <TplPreview id={tpl} />}
      </div>
    </Dialog>
  );
}
const TplPreview = ({ id }: { id: string }) => (
  <div class="tpl-preview">{templates.find((x) => x.id === id)!.cats.map(([n, a, b, f], i) => <div key={i}>{n && <h5>{t(n)}</h5>}{a.map((k) => <span key={k}><Icon n="hash" size={14} />{t(k)}</span>)}{f?.map((k) => <span key={k}><Icon n="forum" size={14} />{t(k)}</span>)}{b.map((k) => <span key={k}><Icon n="volume" size={14} />{t(k)}</span>)}</div>)}</div>
);
/** What a template made from a community has inside. */
function OwnPreview({ tpl }: { tpl: Template }) {
  const all = tpl.channels ?? [];
  const row = (c: Channel) => <span key={c.id}><Icon n={c.type === 'voice' ? 'volume' : c.type === 'forum' ? 'forum' : 'hash'} size={14} />{c.name}</span>;
  const loose = all.filter((c) => c.type !== 'category' && !all.some((x) => x.id === c.parent));
  const roles = (tpl.roles ?? []).filter((r) => r.id !== 'everyone').length;
  return (
    <>
      <div class="tpl-preview">{loose.length > 0 && <div>{loose.map(row)}</div>}{all.filter((c) => c.type === 'category').map((k) => <div key={k.id}><h5>{k.name}</h5>{all.filter((c) => c.parent === k.id).map(row)}</div>)}</div>
      <p class="field-hint">{[tn('tpl.roles', roles), tpl.auto && t('mod.title'), tpl.rules && t('com.rules')].filter(Boolean).join(' · ')}</p>
    </>
  );
}

export function askJoin(code: string) { openModal((close) => <Join close={close} code={code} />); }
function Join({ close, code }: { close: () => void; code: string }) {
  const [v, set] = useState(code);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const board = boards.value.find((b) => b.code === v.trim());
  const ok = async () => {
    setBusy(true);
    try {
      const id = await api.join(v.trim());
      close();
      const s = spaceOf(id);
      if (s && !s.joining) go({ space: id });
      else toast(t('join.asked'), 'info', () => go({ space: id }));
    } catch (e) { setErr(why(e)); } finally { setBusy(false); }
  };
  return (
    <Dialog title={board ? t('join.to', { name: board.name }) : t('space.join')} sub={t('space.joinText')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit" busy={busy} disabled={!v.trim()}>{t('space.join')}</Btn></>}>
      <Field label={t('space.code')} error={err}><Area value={v} set={(x) => { set(x); setErr(''); }} code rows={4} class="input mono" placeholder="vholta:j.…" spellcheck={false} /></Field>
    </Dialog>
  );
}

export function openInvite(s: Space) { openModal((close) => <Invite close={close} s={s} />); }
function Invite({ close, s }: { close: () => void; s: Space }) {
  const [hours, setHours] = useState(168);
  const [uses, setUses] = useState(0);
  const [code, setCode] = useState('');
  const [sent, setSent] = useState<string[]>([]);
  const [q, setQ] = useState('');
  useEffect(() => {
    let live = true;
    setCode('');
    void attempt(api.createInvite(s.id, hours, uses), why).then((c) => live && c && setCode(c));
    return () => { live = false; };
  }, [hours, uses]);
  const mates = friends.value.filter((f) => f.state === 'friend' && !memberOf(spaceOf(s.id), f.id)).map((f) => f.id).filter((id) => nameOf(id).toLowerCase().includes(q.toLowerCase()));
  const send = async (id: string) => {
    const dm = await attempt(api.openDM(id), why);
    if (dm && (await attempt(api.send(dm, dmCh, { text: t('invite.message', { name: s.name }) + '\n' + code }), why))) setSent([...sent, id]);
  };
  return (
    <Dialog title={t('invite.title', { name: s.name })} sub={t('invite.text')} onClose={close}>
      <div class="code-line"><code>{code || '…'}</code><Btn kind="primary" icon="copy" disabled={!code} onClick={() => void copyText(code, 'invite.copied')}>{t('ui.copy')}</Btn></div>
      <div class="two">
        <Field label={t('invite.expires')}><Pick value={hours} set={setHours} options={[{ v: 1, label: tn('time.hours', 1) }, { v: 24, label: tn('time.days', 1) }, { v: 168, label: tn('time.days', 7) }, { v: 720, label: tn('time.days', 30) }, { v: 0, label: t('invite.never') }]} /></Field>
        <Field label={t('invite.uses')}><Pick value={uses} set={setUses} options={[{ v: 0, label: t('invite.noLimit') }, ...[1, 5, 10, 25, 100].map((n) => ({ v: n, label: num(n) }))]} /></Field>
      </div>
      {friends.value.some((f) => f.state === 'friend') && (
        <div class="field"><span class="field-label">{t('invite.friends')}</span>
          {mates.length > 6 && <Input value={q} set={setQ} placeholder={t('ui.filter')} />}
          <div class="lines">{mates.length ? mates.slice(0, 60).map((id) => <div class="line" key={id}><Avatar id={id} size={32} status /><b>{nameOf(id)}</b><Btn small kind={sent.includes(id) ? 'ghost' : 'plain'} disabled={!code || sent.includes(id)} onClick={() => void send(id)}>{t(sent.includes(id) ? 'invite.sent' : 'invite.send')}</Btn></div>) : <p class="dimmed">{t('invite.allIn')}</p>}</div>
        </div>
      )}
      <Note>{t('invite.note')}</Note>
    </Dialog>
  );
}

export async function askLeave(s: Space) {
  if (s.kind === 'community' && isOwner(s) && s.members.length > 1) {
    const x = await confirmBox({ title: t('space.closeQ', { name: s.name }), text: t('space.closeText'), ok: t('space.close'), danger: true });
    if (x !== null) await attempt(api.closeCommunity(s.id), why);
    return;
  }
  const x = await confirmBox({ title: t('space.leaveQ', { name: spaceName(s) }), text: t(s.kind === 'group' ? 'dm.leaveText' : 'space.leaveText'), ok: t('space.leave'), danger: true });
  if (x !== null) await attempt(api.leave(s.id), why);
}
export const isOwner = (s: Space) => s.owner === me.value;

// Channels

export function newChannel(s: Space, parent = '', type: 'text' | 'forum' | 'voice' | 'category' = 'text') {
  const Box = ({ close }: { close: () => void }) => {
    const [kind, setKind] = useState(type);
    const [name, setName] = useState('');
    const [priv, setPriv] = useState(false);
    const [busy, setBusy] = useState(false);
    const ok = async () => {
      setBusy(true);
      const id = await attempt(api.putChannel(s.id, { type: kind, name: tidy(name, kind), parent: kind === 'category' ? '' : parent, ov: priv ? { everyone: { d: P.view }, ['u:' + me.peek()]: { a: P.view } } : kind === 'category' ? {} : null }), why);
      setBusy(false);
      if (id) { close(); if (kind === 'text' || kind === 'forum') go({ space: s.id, ch: id }); }
    };
    return (
      <Dialog title={t(type === 'category' ? 'ch.newCategory' : 'ch.new')} sub={parent ? channelOf(s, parent)?.name : undefined} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit" busy={busy} disabled={!name.trim()}>{t('ui.create')}</Btn></>}>
        {type !== 'category' && <div class="kinds" role="radiogroup">{(['text', 'forum', 'voice'] as const).map((k) => <button type="button" key={k} role="radio" aria-checked={kind === k} class={cx('kind', kind === k && 'on')} onClick={() => setKind(k)}><Icon n={k === 'text' ? 'hash' : k === 'forum' ? 'forum' : 'volume'} size={22} /><span><b>{t(`ch.${k}`)}</b><small>{t(`ch.${k}Hint`)}</small></span></button>)}</div>}
        <Field label={t(type === 'category' ? 'ch.categoryName' : 'ch.name')}><Input value={name} set={setName} maxLength={60} placeholder={t(type === 'category' ? 'ch.categoryEx' : 'ch.nameEx')} data-autofocus /></Field>
        <Row title={t('ch.private')} hint={t('ch.privateHint')} on={priv} set={setPriv} />
      </Dialog>
    );
  };
  openModal((close) => <Box close={close} />);
}
const tidy = (name: string, kind: string) => (kind === 'text' || kind === 'forum' ? name.trim().toLowerCase().replace(/\s+/g, '-') : name.trim());

export function editChannel(s: Space, c: ChannelView) { openModal((close) => <EditChannel s={s} c={c} close={close} />); }
function EditChannel({ s, c, close }: { s: Space; c: ChannelView; close: () => void }) {
  const [tab, setTab] = useState<'main' | 'who'>('main');
  const [v, setV] = useState({ name: c.name, topic: c.topic ?? '', slow: c.slow ?? 0, ttl: c.ttl ?? 0, limit: c.limit ?? 0, ov: c.ov });
  const set = (p: Partial<typeof v>) => setV({ ...v, ...p });
  const cat = c.type === 'category';
  const ok = async () => {
    const done = await attempt(api.putChannel(s.id, { ...c, ...v, name: tidy(v.name, c.type) }), why);
    if (done) close();
  };
  const del = async () => {
    if ((await confirmBox({ title: t('ch.deleteQ', { name: c.name }), text: t(cat ? 'ch.deleteCategory' : 'ch.deleteText'), ok: t('ui.delete'), danger: true })) === null) return;
    if ((await attempt(api.deleteChannel(s.id, c.id).then(() => true), why))) close();
  };
  return (
    <Dialog title={t(cat ? 'ch.editCategory' : 'ch.edit')} sub={(c.type === 'text' || c.type === 'forum' ? '#' : '') + c.name} onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="danger" icon="trash" onClick={() => void del()}>{t('ui.delete')}</Btn><span class="grow" /><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit" disabled={!v.name.trim()}>{t('ui.save')}</Btn></>}>
      <Seg value={tab} set={setTab} options={[{ v: 'main', label: t('ch.general') }, { v: 'who', label: t('ch.who') }]} />
      {tab === 'main' ? (
        <>
          <Field label={t(cat ? 'ch.categoryName' : 'ch.name')}><Input value={v.name} set={(name) => set({ name })} maxLength={60} /></Field>
          {!cat && <Field label={t('ch.topic')} right={`${v.topic.length}/1000`}><Area value={v.topic} set={(topic) => set({ topic })} maxLength={1000} rows={3} placeholder={t('ch.topicEx')} /></Field>}
          {(c.type === 'text' || c.type === 'forum') && (
            <div class="two">
              <Field label={t('ch.slow')} hint={t('ch.slowHint')}><Pick value={v.slow} set={(slow) => set({ slow })} options={[0, 5, 10, 30, 60, 300, 900, 3600, 21600].map((n) => ({ v: n, label: n ? (n < 60 ? tn('time.seconds', n) : n < 3600 ? tn('time.minutes', n / 60) : tn('time.hours', n / 3600)) : t('ui.off') }))} /></Field>
              <Field label={t('burn.title')} hint={t('burn.hint')}><Pick value={v.ttl} set={(ttl) => set({ ttl })} options={[...new Set([0, 300, 3600, 86400, 604800, 2592000, v.ttl])].sort((a, b) => a - b).map((n) => ({ v: n, label: n ? (n < 3600 ? tn('time.minutes', n / 60) : n < 86400 ? tn('time.hours', n / 3600) : tn('time.days', Math.round(n / 86400))) : t('ui.off') }))} /></Field>
            </div>
          )}
          {c.type === 'voice' && <Field label={t('ch.limit')} hint={t('ch.limitHint')}><Input type="number" min={0} max={99} value={String(v.limit)} set={(x) => set({ limit: Math.min(99, Math.max(0, parseInt(x, 10) || 0)) })} /></Field>}
        </>
      ) : <WhoCan s={s} c={c} ov={v.ov} set={(ov) => set({ ov })} />}
    </Dialog>
  );
}

const textPerms = ['view', 'send', 'attach', 'react', 'all', 'messages', 'pin', 'channels'] as const;
const voicePerms = ['view', 'connect', 'speak', 'video', 'mute', 'send', 'channels'] as const;
/** Exceptions of a channel for each role or person: allow, deny or the usual. */
function WhoCan({ s, c, ov, set }: { s: Space; c: ChannelView; ov: Record<string, Override> | null; set: (v: Record<string, Override> | null) => void }) {
  const parent = c.parent ? channelOf(s, c.parent) : undefined;
  const inherit = ov === null;
  const now = ov ?? parent?.ov ?? {};
  const [who, setWho] = useState('everyone');
  const [add, setAdd] = useState('');
  const keys = ['everyone', ...Object.keys(now).filter((k) => k !== 'everyone')];
  const label = (k: string) => (k === 'everyone' ? '@everyone' : k.startsWith('u:') ? nameOf(k.slice(2), s) : '@' + (s.roles.find((r) => r.id === k)?.name ?? '?'));
  const put = (k: string, o: Override) => {
    const next = { ...now, [k]: o };
    if (!o.a && !o.d && k === 'everyone') delete next[k];
    set(next);
  };
  const change = (bit: number, v: 'a' | 'd' | '') => {
    const o = now[who] ?? {};
    put(who, { a: (v === 'a' ? (o.a ?? 0) | bit : (o.a ?? 0) & ~bit) >>> 0, d: (v === 'd' ? (o.d ?? 0) | bit : (o.d ?? 0) & ~bit) >>> 0 });
  };
  const priv = !!((now.everyone?.d ?? 0) & P.view);
  const perms = c.type === 'voice' ? voicePerms : textPerms;
  const options = [...s.roles.filter((r) => r.id !== 'everyone' && !keys.includes(r.id)).map((r) => ({ v: r.id, label: '@' + r.name })), ...s.members.filter((m) => !keys.includes('u:' + m.id)).map((m) => ({ v: 'u:' + m.id, label: nameOf(m.id, s) }))];
  return (
    <div class="whocan">
      {parent && <Row title={t('ch.sync', { name: parent.name })} hint={t('ch.syncHint')} on={inherit} set={(v) => set(v ? null : { ...(parent.ov ?? {}) })} />}
      <Row title={t('ch.private')} hint={t('ch.privateHint')} on={priv} disabled={inherit && !!parent} set={(v) => {
        const e = now.everyone ?? {};
        const next: Record<string, Override> = { ...now, everyone: { a: (e.a ?? 0) & ~P.view, d: v ? (e.d ?? 0) | P.view : (e.d ?? 0) & ~P.view } };
        if (v && !next['u:' + me.peek()]) next['u:' + me.peek()] = { a: P.view };
        set(next);
      }} />
      <div class={cx('whocan-grid', inherit && !!parent && 'off')}>
        <div class="whocan-list">
          {keys.map((k) => <button type="button" key={k} class={cx(k === who && 'on')} onClick={() => setWho(k)}><span>{label(k)}</span>{k !== 'everyone' && k === who && <span class="x" role="button" aria-label={t('ui.remove')} onClick={(e) => { e.stopPropagation(); const n = { ...now }; delete n[k]; set(n); setWho('everyone'); }}><Icon n="close" size={14} /></span>}</button>)}
          <Pick value={add} set={(k) => { if (k) { put(k, { a: priv ? P.view : 0 }); setWho(k); setAdd(''); } }} options={[{ v: '', label: t('ch.addWho') }, ...options]} />
        </div>
        <div class="whocan-perms">
          {perms.map((p) => {
            const o = now[who] ?? {};
            const v = (o.a ?? 0) & P[p] ? 'a' : (o.d ?? 0) & P[p] ? 'd' : '';
            return <div class="tri" key={p}><span>{t(('perm.' + p) as Key)}</span><div role="radiogroup">{(['d', '', 'a'] as const).map((x) => <button type="button" key={x} role="radio" aria-checked={v === x} aria-label={t(x === 'a' ? 'perm.allow' : x === 'd' ? 'perm.deny' : 'perm.same')} class={cx(x === 'a' ? 'yes' : x === 'd' ? 'no' : 'mid', v === x && 'on')} onClick={() => change(P[p], x)}><Icon n={x === 'a' ? 'check' : x === 'd' ? 'close' : 'min'} size={14} /></button>)}</div></div>;
          })}
        </div>
      </div>
    </div>
  );
}

// Polls

export function askPoll(s: Space, ch: string, question = '') {
  const Box = ({ close }: { close: () => void }) => {
    const [q, setQ] = useState(question);
    const [opts, setOpts] = useState(['', '']);
    const [many, setMany] = useState(false);
    const [hours, setHours] = useState(24);
    const [busy, setBusy] = useState(false);
    const list = useRef<HTMLDivElement>(null);
    const good = opts.map((x) => x.trim()).filter(Boolean);
    const ok = async () => {
      setBusy(true);
      const done = await attempt(api.send(s.id, ch, { text: '', poll: { q: q.trim(), o: good, m: many, u: hours ? Date.now() + hours * 3600_000 : 0 } }), why);
      setBusy(false);
      if (done) close();
    };
    return (
      <Dialog title={t('poll.make')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit" busy={busy} disabled={!q.trim() || new Set(good).size < 2}>{t('poll.publish')}</Btn></>}>
        <Field label={t('poll.question')}><Input value={q} set={setQ} maxLength={300} placeholder={t('poll.questionEx')} /></Field>
        <div class="field" ref={list}><span class="field-label">{t('poll.answers')}</span>
          {opts.map((o, i) => <span class="poll-line" key={i}><Input value={o} maxLength={100} placeholder={t('poll.answerN', { n: i + 1 })} set={(x) => setOpts(opts.map((y, j) => (j === i ? x : y)))} onKeyDown={(e) => { if (e.key === 'Enter' && opts.length < 10 && o.trim()) { e.preventDefault(); if (i === opts.length - 1) setOpts([...opts, '']); setTimeout(() => list.current?.querySelectorAll('input')[i + 1]?.focus(), 0); } }} />{opts.length > 2 && <IconBtn n="close" size={16} label={t('ui.remove')} onClick={() => setOpts(opts.filter((_, j) => j !== i))} />}</span>)}
          {opts.length < 10 && <Btn small kind="ghost" icon="plus" onClick={() => setOpts([...opts, ''])}>{t('poll.add')}</Btn>}
        </div>
        <Field label={t('poll.length')}><Pick value={hours} set={setHours} options={[{ v: 1, label: tn('time.hours', 1) }, { v: 8, label: tn('time.hours', 8) }, { v: 24, label: tn('time.days', 1) }, { v: 72, label: tn('time.days', 3) }, { v: 168, label: tn('time.days', 7) }, { v: 0, label: t('poll.noEnd') }]} /></Field>
        <Check on={many} set={setMany}>{t('poll.allowMany')}</Check>
      </Dialog>
    );
  };
  openModal((close) => <Box close={close} />);
}

// Forwarding

export function askForward(m: Msg, from: Space) {
  const Box = ({ close }: { close: () => void }) => {
    const [q, setQ] = useState('');
    const [note, setNote] = useState('');
    const [to, setTo] = useState<string[]>([]);
    const [busy, setBusy] = useState(false);
    const all = useMemo(() => {
      const out: { key: string; s: Space; ch: string; name: string; sub: string }[] = [];
      for (const s of allSpaces()) {
        if (s.joining || s.request) continue;
        if (s.kind !== 'community') out.push({ key: s.id + '/' + dmCh, s, ch: dmCh, name: spaceName(s), sub: '' });
        else for (const c of orderedChannels(s)) if (c.type === 'text' && !c.locked && has(c.perms, P.send)) out.push({ key: s.id + '/' + c.id, s, ch: c.id, name: '#' + c.name, sub: s.name });
      }
      return out.sort((a, b) => (b.s.last || 0) - (a.s.last || 0));
    }, []);
    const shown = all.filter((x) => (x.name + ' ' + x.sub).toLowerCase().includes(q.toLowerCase())).slice(0, 60);
    const ok = async () => {
      setBusy(true);
      for (const k of to) {
        const x = all.find((y) => y.key === k)!;
        const quoted = m.text ? `> ${t('msg.forwarded', { name: nameOf(m.from, from) })}\n${m.text.split('\n').map((l) => '> ' + l).join('\n')}` : '';
        const text = [quoted, note.trim()].filter(Boolean).join('\n').slice(0, 4000);
        await attempt(api.send(x.s.id, x.ch, { text, files: m.files }), why);
      }
      setBusy(false);
      toast(t('msg.forwardDone'), 'ok');
      close();
    };
    return (
      <Dialog title={t('msg.forward')} size="s" onClose={close} onSubmit={() => void ok()} foot={<Btn kind="primary" type="submit" wide busy={busy} disabled={!to.length}>{to.length > 1 ? t('msg.sendTo', { n: to.length }) : t('msg.send')}</Btn>}>
        <Input value={q} set={setQ} placeholder={t('ui.filter')} />
        <div class="lines tall">{shown.map((x) => { const on = to.includes(x.key); return <button type="button" class="line" key={x.key} role="checkbox" aria-checked={on} onClick={() => setTo(on ? to.filter((y) => y !== x.key) : [...to, x.key].slice(-5))}><SpaceIcon id={x.s.id} size={30} /><b>{x.name}{x.sub && <small>{x.sub}</small>}</b><i class={cx('tick', on && 'on')}>{on && <Icon n="check" size={12} />}</i></button>; })}</div>
        <Input value={note} set={setNote} maxLength={1000} placeholder={t('msg.forwardNote')} />
      </Dialog>
    );
  };
  openModal((close) => <Box close={close} />);
}

// Groups

function FriendPick({ to, set, not = [] }: { to: string[]; set: (v: string[]) => void; not?: string[] }) {
  const [q, setQ] = useState('');
  const list = friends.value.filter((f) => f.state === 'friend' && !not.includes(f.id)).map((f) => f.id).filter((id) => nameOf(id).toLowerCase().includes(q.toLowerCase())).sort((a, b) => nameOf(a).localeCompare(nameOf(b)));
  if (!friends.value.some((f) => f.state === 'friend' && !not.includes(f.id))) return <Empty icon="users" title={t('dm.noFriends')} text={t('dm.noFriendsText')} />;
  return (
    <>
      <Input value={q} set={setQ} placeholder={t('ui.filter')} />
      <div class="lines tall">{list.map((id) => { const on = to.includes(id); return <button type="button" class="line" key={id} role="checkbox" aria-checked={on} onClick={() => set(on ? to.filter((x) => x !== id) : [...to, id])}><Avatar id={id} size={32} status /><b>{nameOf(id)}<small>{userOf(id).tag}</small></b><i class={cx('tick', on && 'on')}>{on && <Icon n="check" size={12} />}</i></button>; })}</div>
    </>
  );
}
export function askNewDM() {
  const Box = ({ close }: { close: () => void }) => {
    const [to, set] = useState<string[]>([]);
    const ok = async () => {
      const id = await attempt(to.length === 1 ? api.openDM(to[0]) : api.createGroup('', to), why);
      if (id) { close(); go({ space: id, ch: dmCh }); }
    };
    return <Dialog title={t('dm.new')} sub={t('dm.newText')} size="s" onClose={close} onSubmit={() => void ok()} foot={<Btn kind="primary" wide type="submit" disabled={!to.length}>{t(to.length > 1 ? 'dm.newGroup' : 'dm.open')}</Btn>}><FriendPick to={to} set={set} /></Dialog>;
  };
  openModal((close) => <Box close={close} />);
}
export function askAddPeople(s: Space) {
  const Box = ({ close }: { close: () => void }) => {
    const [to, set] = useState<string[]>([]);
    return <Dialog title={t('dm.addPeople')} sub={spaceName(s)} size="s" onClose={close} onSubmit={() => void attempt(api.addToGroup(s.id, to).then(() => true), why).then((x) => x && close())} foot={<Btn kind="primary" wide type="submit" disabled={!to.length}>{t('ui.add')}</Btn>}><FriendPick to={to} set={set} not={s.members.map((m) => m.id)} /></Dialog>;
  };
  openModal((close) => <Box close={close} />);
}
export function askGroup(s: Space) {
  const Box = ({ close }: { close: () => void }) => {
    const [name, setName] = useState(s.name);
    const [icon, setIcon] = useState(s.icon ?? '');
    const ok = async () => {
      const patch: Record<string, string> = {};
      if (name.trim() !== s.name) patch.name = name.trim();
      if (icon !== (s.icon ?? '')) patch.icon = icon;
      if (!Object.keys(patch).length || (await attempt(api.updateMeta(s.id, patch).then(() => true), why))) close();
    };
    return <Dialog title={t('dm.edit')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit">{t('ui.save')}</Btn></>}><div class="create-top"><IconPick value={icon} set={setIcon} name={name} /><Field label={t('dm.name')}><Input value={name} set={setName} maxLength={60} placeholder={spaceName({ ...s, name: '' })} /></Field></div></Dialog>;
  };
  openModal((close) => <Box close={close} />);
}
