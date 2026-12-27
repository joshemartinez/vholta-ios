import { useEffect, useMemo, useState } from 'preact/hooks';
import { api } from '../api';
import { ago, shortDate, t, tn, until, why, type Key } from '../i18n';
import { Icon, type IconName } from '../icons';
import { Markdown } from '../md';
import { ios } from '../phone';
import {
  above, allSpaces, colorOf, friendOf, go, has, isBlocked, linkOf, me, memberOf, nameOf, profile, rolesOf, spaceOf, ui, userOf, vault, patchUI, toggleMembers,
} from '../store';
import { P, type Member, type Role, type Space } from '../types';
import { voiceVolume } from '../voice';
import { startCall } from './calls';
import { QR, scan, scanPhoto } from './scan';
import { openSettings } from './settings';
import { SureMark, openSafety } from './trust';
import { Area, Avatar, Btn, Dialog, Field, IconBtn, Input, Slider, SpaceIcon, Status, attempt, confirmBox, copyText, cx, openMenu, openModal, openPop, toast, type MenuItem } from './kit';

export const linkName: Record<string, { key: Key; icon: IconName }> = {
  lan: { key: 'link.lan', icon: 'wifi' }, net: { key: 'link.net', icon: 'globe' }, tor: { key: 'link.tor', icon: 'tor' }, bt: { key: 'link.bt', icon: 'bt' }, mesh: { key: 'link.mesh', icon: 'mesh' },
};
export function LinkChip({ user, long }: { user: string; long?: boolean }) {
  const u = userOf(user);
  if (!u.link || user === me.value) return null;
  const l = linkName[u.link] ?? linkName.mesh;
  const rtt = linkOf(user)?.rtt;
  return <span class={cx('chip', 'link-' + u.link)} data-tip={long ? undefined : t(l.key)}><Icon n={l.icon} size={13} />{long && t(l.key)}{long && !!rtt && <small>{rtt} ms</small>}</span>;
}
export const statusText = (s: string) => t(('status.' + s) as Key);

export async function messageUser(id: string): Promise<void> {
  const dm = await attempt(api.openDM(id), why);
  if (dm) go({ space: dm, ch: 'dm' });
}
export async function addFriend(id: string): Promise<void> {
  if (friendOf(id)?.state === 'in') return void attempt(api.acceptFriend(id), why);
  await attempt(api.addFriend(id, ''), why);
  toast(t('friend.sent', { name: nameOf(id) }), 'ok');
}

export function openProfile(id: string, at: Element | DOMRect, s?: Space | null, side: 'left' | 'right' = 'right') {
  openPop(at, (close) => <ProfileCard id={id} sid={s?.id ?? ''} close={close} />, side, 'start');
}

function ProfileCard({ id, sid, close }: { id: string; sid: string; close: () => void }) {
  const u = userOf(id);
  const s = sid ? spaceOf(sid) : null;
  const mine = id === me.value;
  const f = friendOf(id);
  const m = s?.kind === 'community' ? memberOf(s, id) : undefined;
  const roles = s && m ? rolesOf(s, m) : [];
  const [text, setText] = useState('');
  const shared = allSpaces().filter((x) => x.kind === 'community' && !mine && memberOf(x, id));
  const send = async () => {
    const dm = await attempt(api.openDM(id), why);
    if (!dm) return;
    if (text.trim() && !(await attempt(api.send(dm, 'dm', { text: text.trim() }), why))) return;
    close();
    go({ space: dm, ch: 'dm' });
  };
  return (
    <div class="pcard">
      <div class="pcard-banner" style={{ background: u.banner ? undefined : u.color || undefined, backgroundImage: u.banner ? `url(${u.banner})` : undefined }}>
        <span class="pcard-tools">
          {!mine && !f && !isBlocked(id) && <IconBtn n="userAdd" size={17} label={t('friend.add')} onClick={() => void addFriend(id)} />}
          {!mine && <IconBtn n="more" size={17} label={t('ui.more')} onClick={(e) => userMenu(e, id, s)} />}
          {mine && <IconBtn n="edit" size={17} label={t('me.edit')} onClick={() => { close(); openSettings('profile'); }} />}
        </span>
      </div>
      <div class="pcard-av"><Avatar id={id} size={76} status /></div>
      <div class="pcard-body">
        <h3>{m?.nick || u.name || u.tag}<SureMark id={id} /></h3>
        <p class="pcard-sub">
          {m?.nick && <span>{u.name}</span>}<button type="button" data-tip={t('me.copyId')} onClick={() => void copyText(id)}>{u.tag}</button>{u.pronouns && <span>{u.pronouns}</span>}
        </p>
        <div class="pcard-chips">
          <span class="chip"><Status s={u.status} />{statusText(u.status)}</span>
          <LinkChip user={id} long />
          {f?.state === 'friend' && <button type="button" class={cx('chip', !!f.sure && 'on')} onClick={() => { close(); openSafety(id); }}><Icon n={f.sure ? 'shieldOk' : 'shield'} size={13} />{t(f.sure ? 'sure.mark' : 'sure.do')}</button>}
        </div>
        {u.text && <p class="pcard-status">{u.text}</p>}
        {u.status === 'offline' && !!u.seen && !mine && <p class="dimmed">{t('me.seen', { t: ago(u.seen) })}</p>}
        {u.bio && <div class="pcard-bio"><Markdown text={u.bio} c={{}} /></div>}
        {s && m && (
          <div class="pcard-roles">
            {id === s.owner && <span class="role"><Icon n="crown" size={13} />{t('role.owner')}</span>}
            {roles.map((r) => <span class="role" key={r.id}><i style={{ background: r.color || 'var(--tx3)' }} />{r.name}</span>)}
            {has(s.perms, P.roles) && (above(s, id) || mine) && <button type="button" class="role add" aria-label={t('role.manage')} onClick={(e) => openMenu(e.currentTarget, roleItems(s, id))}><Icon n="plus" size={13} /></button>}
          </div>
        )}
        {m && <p class="dimmed">{t('me.joined', { d: shortDate(m.joined) })}</p>}
        {shared.length > 0 && <div class="pcard-shared"><span class="dimmed">{tn('me.shared', shared.length)}</span>{shared.slice(0, 6).map((x) => <button type="button" key={x.id} data-tip={x.name} aria-label={x.name} onClick={() => { close(); go({ space: x.id }); }}><SpaceIcon id={x.id} size={24} /></button>)}</div>}
        {!mine && f && f.state !== 'blocked' && <NoteBox id={id} note={f.note ?? ''} />}
        {!mine && !isBlocked(id) && (
          <form class="pcard-send" onSubmit={(e) => { e.preventDefault(); void send(); }}>
            <input class="input" value={text} maxLength={2000} placeholder={t('chat.writeTo', { name: u.name || u.tag })} onInput={(e) => setText(e.currentTarget.value)} />
            <IconBtn n="send" label={t('msg.send')} type="submit" />
          </form>
        )}
        {isBlocked(id) && <Btn wide onClick={() => void api.block(id, false)}>{t('friend.unblock')}</Btn>}
      </div>
    </div>
  );
}
function NoteBox({ id, note }: { id: string; note: string }) {
  const [v, set] = useState(note);
  return <textarea class="note-box" rows={1} value={v} maxLength={500} placeholder={t('me.note')} aria-label={t('me.note')} onInput={(e) => set(e.currentTarget.value)} onBlur={() => v !== note && void api.setNote(id, v)} />;
}

function roleItems(s: Space, id: string): MenuItem[] {
  const m = memberOf(s, id);
  const mineTop = s.owner === me.value ? 1e9 : rolesOf(s, memberOf(s, me.value))[0]?.pos ?? 0;
  const list = s.roles.filter((r) => r.id !== 'everyone').sort((a, b) => b.pos - a.pos);
  if (!list.length) return [{ label: t('role.none'), off: true }];
  return list.map((r: Role) => ({
    el: <RoleLine s={s} id={id} r={r} on={!!m?.roles?.includes(r.id)} off={r.pos >= mineTop} />,
  }));
}
function RoleLine({ s, id, r, off, on: first }: { s: Space; id: string; r: Role; on: boolean; off: boolean }) {
  const live = spaceOf(s.id);
  const on = live ? !!memberOf(live, id)?.roles?.includes(r.id) : first;
  return (
    <button type="button" role="menuitemcheckbox" aria-checked={on} disabled={off} onClick={() => {
      const now = memberOf(live, id)?.roles ?? [];
      void attempt(api.setRoles(s.id, id, on ? now.filter((x) => x !== r.id) : [...now, r.id]), why);
    }}><span class="menu-label"><i class="dot" style={{ background: r.color || 'var(--tx3)' }} />{r.name}</span><i class={cx('tick', on && 'on')}>{on && <Icon n="check" size={12} />}</i></button>
  );
}

export function userMenu(e: MouseEvent | Element, id: string, s?: Space | null, mention?: () => void): void {
  const mine = id === me.value;
  const f = friendOf(id);
  const community = s?.kind === 'community' ? s : null;
  const can = (p: number) => !!community && has(community.perms, p) && !!memberOf(community, id) && above(community, id);
  const m = community ? memberOf(community, id) : undefined;
  const late = !!m?.timeout && m.timeout > Date.now();
  const rect = e instanceof Element ? e.getBoundingClientRect() : new DOMRect(e.clientX, e.clientY, 0, 0);
  openMenu(e, [
    { label: t('me.profile'), icon: 'user', run: () => openProfile(id, rect, s) },
    mention && { label: t('chat.mention'), icon: 'at', run: mention },
    !mine && !isBlocked(id) && { label: t('chat.message'), icon: 'chat', run: () => void messageUser(id) },
    !mine && !isBlocked(id) && { label: t('call.call'), icon: 'phone', run: () => void startCall(id) },
    !mine && voiceVolume.has(id) && { el: <VolumeLine id={id} /> },
    { sep: true },
    !mine && f?.state === 'friend' && { label: t('sure.do'), icon: f.sure ? 'shieldOk' : 'shield', run: () => openSafety(id) },
    !mine && f?.state === 'friend' && { label: t('friend.remove'), icon: 'userMinus', run: () => void confirmBox({ title: t('friend.removeQ', { name: nameOf(id) }), text: t('friend.removeText'), ok: t('friend.remove'), danger: true }).then((x) => { if (x !== null) void api.removeFriend(id); }) },
    !mine && !f && { label: t('friend.add'), icon: 'userAdd', run: () => void addFriend(id) },
    !mine && f?.state === 'in' && { label: t('friend.accept'), icon: 'userOk', run: () => void addFriend(id) },
    !mine && f?.state === 'out' && { label: t('friend.cancel'), icon: 'userX', run: () => void api.removeFriend(id) },
    { sep: true },
    community && (can(P.nicks) || (mine && has(community.perms, P.nick))) && { label: t('member.nick'), icon: 'edit', run: () => askNick(community, id) },
    community && has(community.perms, P.roles) && (mine || above(community, id)) && { label: t('role.roles'), icon: 'shield', sub: roleItems(community, id) },
    can(P.timeout) && (late
      ? { label: t('member.untimeout'), icon: 'timer', run: () => void attempt(api.timeout(community!.id, id, 0), why) }
      : { label: t('member.timeout'), icon: 'timer', sub: [5, 60, 1440, 10080].map((n) => ({ label: spanName(n), run: () => void attempt(api.timeout(community!.id, id, n), why) })) }),
    can(P.mute) && { label: t(m?.hush ? 'member.unhush' : 'member.hush'), icon: m?.hush ? 'mic' : 'micOff', run: () => void attempt(api.hush(community!.id, id, !m?.hush), why) },
    can(P.kick) && { label: t('member.kick'), icon: 'leave', danger: true, run: () => void askRemove(community!, id, false) },
    can(P.ban) && { label: t('member.ban'), icon: 'ban', danger: true, run: () => void askRemove(community!, id, true) },
    { sep: true },
    !mine && (isBlocked(id) ? { label: t('friend.unblock'), icon: 'userOk', run: () => void api.block(id, false) } : { label: t('friend.block'), icon: 'ban', danger: true, run: () => void askBlock(id) }),
    { label: t('me.copyId'), icon: 'copy', run: () => void copyText(id) },
  ]);
}
export const spanName = (min: number) => (min < 60 ? tn('time.minutes', min) : min < 1440 ? tn('time.hours', min / 60) : tn('time.days', min / 1440));
function VolumeLine({ id }: { id: string }) {
  const [v, set] = useState(ui.value.volumes[id] ?? 1);
  return <div class="menu-slider"><span>{t('call.volume')}</span><Slider value={Math.round(v * 100)} min={0} max={200} show={(x) => x + '%'} label={t('call.volume')} set={(x) => { set(x / 100); voiceVolume.set(id, x / 100); patchUI({ volumes: { ...ui.peek().volumes, [id]: x / 100 } }); }} /></div>;
}
async function askBlock(id: string) {
  if ((await confirmBox({ title: t('friend.blockQ', { name: nameOf(id) }), text: t('friend.blockText'), ok: t('friend.block'), danger: true })) !== null) await api.block(id, true);
}
export async function askRemove(s: Space, id: string, ban: boolean) {
  const why2 = await confirmBox({ title: t(ban ? 'member.banQ' : 'member.kickQ', { name: nameOf(id, s) }), text: t(ban ? 'member.banText' : 'member.kickText'), ok: t(ban ? 'member.ban' : 'member.kick'), danger: true, field: { label: t('member.reason') } });
  if (why2 !== null) await attempt(ban ? api.ban(s.id, id, why2) : api.kick(s.id, id, why2), why);
}
function askNick(s: Space, id: string) {
  const Box = ({ close }: { close: () => void }) => {
    const [v, set] = useState(memberOf(s, id)?.nick ?? '');
    const ok = async () => { await attempt(api.setNick(s.id, id, v.trim()), why); close(); };
    return <Dialog title={t('member.nick')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit">{t('ui.save')}</Btn></>}><Field label={t('member.nickIn', { name: s.name })} hint={t('member.nickHint')}><Input value={v} set={set} maxLength={32} placeholder={userOf(id).name} /></Field></Dialog>;
  };
  openModal((close) => <Box close={close} />);
}

// The people of a place, on the right

export function Members({ s }: { s: Space }) {
  const groups = useMemo(() => grouped(s), [s, ...s.members.map((m) => userOf(m.id))]);
  const [max, setMax] = useState(120);
  let left = max;
  return (
    <aside class="members" aria-label={t('chat.members')} onScroll={(e) => { const el = e.currentTarget; if (el.scrollHeight - el.scrollTop - el.clientHeight < 600 && max < s.members.length) setMax(max + 120); }}>
      <div class="col-title">{t('chat.members')}{ios && <IconBtn n="close" label={t('ui.close')} onClick={toggleMembers} />}</div>
      {groups.map((g) => {
        if (left <= 0) return null;
        const list = g.list.slice(0, left);
        left -= list.length;
        return <section key={g.id}><h4>{g.name}<span>{g.list.length}</span></h4>{list.map((m) => <MemberLine key={m.id} s={s} m={m} off={g.id === 'off'} />)}</section>;
      })}
      <div class="members-foot">{tn('chat.people', s.members.length)}</div>
    </aside>
  );
}
function grouped(s: Space): { id: string; name: string; list: Member[] }[] {
  const byName = (a: Member, b: Member) => nameOf(a.id, s).localeCompare(nameOf(b.id, s));
  const on = s.members.filter((m) => !['offline', 'invisible'].includes(userOf(m.id).status));
  const off = s.members.filter((m) => ['offline', 'invisible'].includes(userOf(m.id).status));
  const out: { id: string; name: string; list: Member[] }[] = [];
  const used = new Set<string>();
  for (const r of s.roles.filter((x) => x.hoist && x.id !== 'everyone').sort((a, b) => b.pos - a.pos)) {
    const list = on.filter((m) => !used.has(m.id) && m.roles?.includes(r.id)).sort(byName);
    list.forEach((m) => used.add(m.id));
    if (list.length) out.push({ id: r.id, name: r.name, list });
  }
  const rest = on.filter((m) => !used.has(m.id)).sort(byName);
  if (rest.length) out.push({ id: 'on', name: t('status.online'), list: rest });
  if (off.length) out.push({ id: 'off', name: t('status.offline'), list: off.sort(byName) });
  return out;
}
function MemberLine({ s, m, off }: { s: Space; m: Member; off: boolean }) {
  const u = userOf(m.id);
  const late = !!m.timeout && m.timeout > Date.now();
  return (
    <button type="button" class={cx('member', off && 'off')} onClick={(e) => openProfile(m.id, e.currentTarget, s, 'left')} onContextMenu={(e) => userMenu(e, m.id, s)}>
      <Avatar id={m.id} size={32} status />
      <span class="member-text">
        <b style={{ color: colorOf(m.id, s) }}>{nameOf(m.id, s)}{s.owner === m.id && s.kind === 'community' && <Icon n="crown" size={13} class="crown" />}{late && <span data-tip={t('member.late', { t: until(m.timeout!) })}><Icon n="timer" size={13} /></span>}</b>
        {u.text && !off && <span>{u.text}</span>}
      </span>
      {!off && <LinkChip user={m.id} />}
    </button>
  );
}

/** Our own card at the bottom left: status, note, copying the code. */
export function openMe(at: Element) {
  const u = userOf(me.value);
  openMenu(at, [
    { el: <div class="me-head"><Avatar id={me.value} size={40} status /><div><b>{u.name}</b><span>{u.tag}</span></div></div> },
    ...(['online', 'idle', 'dnd', 'invisible'] as const).map((x) => ({ label: statusText(x), hint: x === 'online' || x === 'idle' ? undefined : t(('status.' + x + 'Hint') as Key), radio: true, on: u.status === x, run: () => void api.setStatus(x, u.text ?? '') })),
    { sep: true },
    { label: u.text ? t('status.change') : t('status.set'), icon: 'smile', run: askStatus },
    { label: t('me.edit'), icon: 'edit', run: () => openSettings('profile') },
    { label: t('friend.myCode'), icon: 'userAdd', run: openMyCode },
    vault.value.password && { sep: true },
    vault.value.password && { label: t('lock.now'), icon: 'lock', hint: ios ? undefined : 'Ctrl+Shift+L', run: () => void api.lock() },
  ], 'top', 'start');
}
function askStatus() {
  const Box = ({ close }: { close: () => void }) => {
    const u = userOf(me.value);
    const [v, set] = useState(u.text ?? '');
    const done = async (x: string) => { await api.setStatus(u.status === 'offline' ? 'online' : u.status, x.trim()).catch(() => undefined); close(); };
    return <Dialog title={t('status.set')} size="s" onClose={close} onSubmit={() => void done(v)} foot={<>{u.text && <Btn kind="ghost" onClick={() => void done('')}>{t('status.clear')}</Btn>}<Btn kind="primary" type="submit">{t('ui.save')}</Btn></>}><Field label={t('status.text')}><Input value={v} set={set} maxLength={100} placeholder={t('status.example')} /></Field></Dialog>;
  };
  openModal((close) => <Box close={close} />);
}

export function openMyCode() {
  openModal((close) => <MyCode close={close} />);
}
function MyCode({ close }: { close: () => void }) {
  const [code, set] = useState('');
  useEffect(() => { void attempt(api.myCode(), why).then((c) => c && set(c)); }, []);
  return (
    <Dialog title={t('friend.myCode')} sub={t('friend.myCodeText')} size="s" onClose={close}>
      <QR text={code} />
      <div class="code-line"><code>{code || '…'}</code><Btn kind="primary" icon="copy" disabled={!code} onClick={() => void copyText(code, 'friend.codeCopied')}>{t('ui.copy')}</Btn></div>
      <p class="dimmed">{t('friend.myCodeHint', { name: profile.value.name })}</p>
    </Dialog>
  );
}
export function askAddFriend(code = '') {
  const Box = ({ close }: { close: () => void }) => {
    const [v, set] = useState(code);
    const [msg, setMsg] = useState('');
    const [err, setErr] = useState('');
    const ok = async () => {
      try {
        const id = await api.addFriend(v, msg);
        toast(t('friend.sent', { name: nameOf(id) }), 'ok');
        close();
      } catch (e) { setErr(why(e)); }
    };
    const read = async (photo: boolean) => {
      setErr('');
      try {
        const x = photo ? await scanPhoto('vholta:f.') : await scan(t('friend.scanText'), 'vholta:f.');
        if (x) set(x);
      } catch (e) { setErr(e instanceof Error ? e.message : t('scan.missing')); }
    };
    return (
      <Dialog title={t('friend.add')} sub={t('friend.addText')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={openMyCode}>{t('friend.myCode')}</Btn><Btn kind="primary" type="submit" disabled={!v.trim()}>{t('friend.send')}</Btn></>}>
        <Field label={t('friend.code')} error={err}><Area value={v} set={(x) => { set(x); setErr(''); }} code rows={3} class="input mono" placeholder="vholta:f.…" spellcheck={false} /></Field>
        <div class="btns">
          <Btn small icon="photo" onClick={() => void read(false)}>{t('scan.do')}</Btn>
          {ios && <Btn small icon="image" onClick={() => void read(true)}>{t('scan.photo')}</Btn>}
        </div>
        <Field label={t('friend.hello')}><Input value={msg} set={setMsg} maxLength={200} placeholder={t('friend.helloEx')} /></Field>
      </Dialog>
    );
  };
  openModal((close) => <Box close={close} />);
}
