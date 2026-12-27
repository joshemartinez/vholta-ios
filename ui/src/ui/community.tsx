import { useEffect, useMemo, useState } from 'preact/hooks';
import { api } from '../api';
import { ago, fullDate, num, shortDate, t, tn, until, why, type Key } from '../i18n';
import { Icon, type IconName } from '../icons';
import { pickFiles, toBanner, toEmoji } from '../media';
import { ios } from '../phone';
import { above, channelOf, colorOf, has, me, nameOf, orderedChannels, rankOf, spaceOf, userOf } from '../store';
import { S } from '../strings';
import { P, type Admin, type Audit, type Role, type Space } from '../types';
import { Area, Avatar, Btn, Empty, Field, IconBtn, Input, Note, Pick, Row, attempt, confirmBox, cx, openModal, toast } from './kit';
import { spanName, userMenu } from './people';
import { IconPick, isOwner, openInvite } from './places';
import { ColorPick, SaveBar, Sheet } from './settings';
import { Assets, Bots, Filters, TemplateRow } from './extras';

export function openCommunity(id: string, at = '') { openModal((close) => <Community id={id} first={at || 'main'} deep={!!at} close={close} />); }
export const canManage = (s: Space) => has(s.perms, P.space) || has(s.perms, P.roles) || has(s.perms, P.ban) || has(s.perms, P.emoji) || has(s.perms, P.channels) || has(s.perms, P.kick);

function Community({ id, first, close, deep }: { id: string; first: string; close: () => void; deep: boolean }) {
  const s = spaceOf(id);
  const [at, set] = useState(first);
  useEffect(() => { if (!s) close(); }, [!s]);
  if (!s) return null;
  const items: { id: string; name: string; icon: IconName; on: boolean }[] = [
    { id: 'main', name: t('com.main'), icon: 'gear', on: has(s.perms, P.space) }, { id: 'roles', name: t('role.roles'), icon: 'shield', on: has(s.perms, P.roles) }, { id: 'emojis', name: t('com.emojis'), icon: 'smile', on: has(s.perms, P.emoji) },
    { id: 'assets', name: t('com.assets'), icon: 'sticker', on: has(s.perms, P.emoji) }, { id: 'filters', name: t('mod.title'), icon: 'filter', on: has(s.perms, P.space) }, { id: 'bots', name: 'Bots', icon: 'bot', on: has(s.perms, P.space) },
  ];
  const people: typeof items = [
    { id: 'members', name: t('chat.members'), icon: 'users', on: true }, { id: 'invites', name: t('com.invites'), icon: 'mesh', on: true }, { id: 'bans', name: t('com.bans'), icon: 'ban', on: has(s.perms, P.ban) }, { id: 'log', name: t('com.log'), icon: 'log', on: has(s.perms, P.space) || has(s.perms, P.roles) || has(s.perms, P.kick) || has(s.perms, P.ban) },
  ];
  const groups = [{ name: s.name, items: items.filter((x) => x.on) }, { name: t('com.people'), items: people.filter((x) => x.on) }].filter((g) => g.items.length);
  const all = groups.flatMap((g) => g.items);
  const now = all.some((x) => x.id === at) ? at : all[0].id;
  const pages: Record<string, (p: { s: Space }) => preact.JSX.Element> = { main: Main, roles: Roles, emojis: Emojis, assets: Assets, filters: Filters, bots: Bots, members: People, invites: Invites, bans: Bans, log: Log };
  const Page = pages[now];
  return <Sheet deep={deep} title={t('com.title')} groups={groups} at={now} set={set} close={close}><Page s={s} key={now} /></Sheet>;
}

function Main({ s }: { s: Space }) {
  const from = useMemo(() => ({ name: s.name, desc: s.desc ?? '', rules: s.rules ?? '', color: s.color ?? '', sys: s.sys ?? '', icon: s.icon ?? '', banner: s.banner ?? '' }), [s.name, s.desc, s.rules, s.color, s.sys, s.icon, s.banner]);
  const [v, setV] = useState(from);
  const [busy, setBusy] = useState(false);
  useEffect(() => setV(from), [from]);
  const patch = Object.fromEntries((Object.keys(v) as (keyof typeof v)[]).filter((k) => v[k] !== from[k]).map((k) => [k, v[k]]));
  const dirty = Object.keys(patch).length > 0;
  const texts = orderedChannels(s).filter((c) => c.type === 'text');
  const set = (p: Partial<typeof v>) => setV({ ...v, ...p });
  const save = async () => {
    setBusy(true);
    if (await attempt(api.updateMeta(s.id, patch).then(() => true), why)) toast(t('ui.saved'), 'ok');
    setBusy(false);
  };
  return (
    <>
      <div class="create-top"><IconPick value={v.icon} set={(icon) => set({ icon })} name={v.name} /><Field label={t('space.name')}><Input value={v.name} set={(name) => set({ name })} maxLength={60} /></Field></div>
      <Field label={t('com.desc')} right={`${v.desc.length}/300`}><Area value={v.desc} set={(desc) => set({ desc })} maxLength={300} rows={2} /></Field>
      <Field label={t('com.rules')} hint={t('com.rulesHint')}><Area value={v.rules} set={(rules) => set({ rules })} maxLength={2000} rows={5} /></Field>
      <div class="two">
        <Field label={t('com.sys')} hint={t('com.sysHint')}><Pick value={v.sys} set={(sys) => set({ sys })} options={[{ v: '', label: t('com.sysFirst') }, { v: '-', label: t('com.sysNone') }, ...texts.map((c) => ({ v: c.id, label: '#' + c.name }))]} /></Field>
        <div class="field"><span class="field-label">{t('me.banner')}</span><div class="banner-pick" style={v.banner ? { backgroundImage: `url(${v.banner})` } : undefined}><Btn small icon="image" onClick={() => void pickFiles('image/png,image/jpeg,image/webp', false).then(([f]) => f && toBanner(f, 150 << 10).then((banner) => set({ banner }), () => toast(t('err.bad_image'), 'bad')))}>{t('pic.choose')}</Btn>{v.banner && <Btn small kind="ghost" onClick={() => set({ banner: '' })}>{t('ui.remove')}</Btn>}</div></div>
      </div>
      <Row title={t('com.public')} hint={t('com.publicHint')} on={!!s.public} set={(on) => void attempt(api.setPublic(s.id, on), why)} />
      <TemplateRow s={s} />
      {isOwner(s) && (
        <>
          <h3 class="danger">{t('sec.danger')}</h3>
          <Row title={t('com.transfer')} hint={t('com.transferHint')}><Pick value="" set={(u) => u && void askTransfer(s, u)} options={[{ v: '', label: t('ui.choose') }, ...s.members.filter((m) => m.id !== me.value).map((m) => ({ v: m.id, label: nameOf(m.id, s) }))]} /></Row>
          <Row title={t('space.close')} hint={t('space.closeText')}><Btn kind="danger" onClick={() => void askClose(s)}>{t('space.close')}</Btn></Row>
        </>
      )}
      {dirty && <SaveBar busy={busy} ok={() => void save()} undo={() => setV(from)} off={!v.name.trim()} />}
    </>
  );
}
async function askTransfer(s: Space, u: string) {
  if ((await confirmBox({ title: t('com.transferQ', { name: nameOf(u, s) }), text: t('com.transferText'), ok: t('com.transfer'), danger: true })) !== null) await attempt(api.transfer(s.id, u), why);
}
async function askClose(s: Space) {
  const x = await confirmBox({ title: t('space.closeQ', { name: s.name }), text: t('space.closeText'), ok: t('space.close'), danger: true, field: { label: t('sec.typeWipe', { w: s.name }) } });
  if (x === null) return;
  if (x.trim() !== s.name) return toast(t('sec.wipeNot'), 'bad');
  await attempt(api.closeCommunity(s.id), why);
}

const permGroups: { name: Key; keys: (keyof typeof P)[] }[] = [
  { name: 'perm.gGeneral', keys: ['view', 'invite', 'nick', 'nicks', 'emoji', 'events', 'channels', 'roles', 'space'] },
  { name: 'perm.gText', keys: ['send', 'attach', 'react', 'all', 'messages', 'pin'] },
  { name: 'perm.gVoice', keys: ['connect', 'speak', 'video', 'mute'] },
  { name: 'perm.gPeople', keys: ['timeout', 'kick', 'ban', 'admin'] },
];
function Roles({ s }: { s: Space }) {
  const list = [...s.roles].filter((r) => r.id !== 'everyone').sort((a, b) => b.pos - a.pos);
  const all = [...list, ...s.roles.filter((r) => r.id === 'everyone')];
  const [id, setId] = useState(all[0]?.id ?? 'everyone');
  const r = s.roles.find((x) => x.id === id) ?? all[0];
  const top = rankOf(s, me.value);
  const [drag, setDrag] = useState('');
  const add = async () => {
    const x = await attempt(api.putRole(s.id, { name: t('role.new'), perms: 0 }), why);
    if (x) setId(x);
  };
  const move = (from: number, to: number) => {
    if (from < 0 || to < 0 || from === to) return;
    const next = list.slice();
    next.splice(to, 0, ...next.splice(from, 1));
    void attempt(api.orderRoles(s.id, next.map((x, i) => ({ id: x.id, p: '', o: next.length - i }))), why);
  };
  const at = list.findIndex((x) => x.id === id);
  const drop = (on: Role) => {
    move(list.findIndex((x) => x.id === drag), list.indexOf(on));
    setDrag('');
  };
  return (
    <div class="roles">
      <div class="roles-list">
        <Btn small icon="plus" wide onClick={() => void add()}>{t('role.add')}</Btn>
        {all.map((x) => <button type="button" key={x.id} class={cx('chan', x.id === r?.id && 'on')} draggable={!ios && x.id !== 'everyone' && x.pos < top} onDragStart={() => setDrag(x.id)} onDragOver={(e) => drag && e.preventDefault()} onDrop={() => drop(x)} onClick={() => setId(x.id)}><i class="dot" style={{ background: x.color || 'var(--tx3)' }} /><span>{x.id === 'everyone' ? '@everyone' : x.name}</span>{x.id !== 'everyone' && <small>{s.members.filter((m) => m.roles?.includes(x.id)).length}</small>}</button>)}
        {ios ? at >= 0 && r.pos < top && <div class="btns">
          <Btn icon="chevUp" disabled={at === 0 || list[at - 1].pos >= top} onClick={() => move(at, at - 1)}>{t('ui.up')}</Btn>
          <Btn icon="chevDown" disabled={at === list.length - 1} onClick={() => move(at, at + 1)}>{t('ui.down')}</Btn>
        </div> : <p class="dimmed">{t('role.order')}</p>}
      </div>
      {r && <RoleEdit key={r.id} s={s} r={r} locked={r.id !== 'everyone' && r.pos >= top} />}
    </div>
  );
}
function RoleEdit({ s, r, locked }: { s: Space; r: Role; locked: boolean }) {
  const [v, setV] = useState<Role>({ ...r });
  const [busy, setBusy] = useState(false);
  const set = (p: Partial<Role>) => setV({ ...v, ...p });
  const same = v.name === r.name && (v.color ?? '') === (r.color ?? '') && v.perms === r.perms && !!v.hoist === !!r.hoist && !!v.mention === !!r.mention;
  const every = r.id === 'everyone';
  const save = async () => {
    setBusy(true);
    if (await attempt(api.putRole(s.id, { ...r, ...v, perms: v.perms >>> 0 }), why)) toast(t('ui.saved'), 'ok');
    setBusy(false);
  };
  const del = async () => { if ((await confirmBox({ title: t('role.deleteQ', { name: r.name }), ok: t('ui.delete'), danger: true })) !== null) await attempt(api.deleteRole(s.id, r.id), why); };
  const members = s.members.filter((m) => m.roles?.includes(r.id));
  return (
    <div class="role-edit">
      {locked && <Note kind="warn">{t('role.above')}</Note>}
      {!every && (
        <>
          <Field label={t('role.name')}><Input value={v.name} set={(name) => set({ name })} maxLength={40} disabled={locked} /></Field>
          <div class="field"><span class="field-label">{t('role.color')}</span><ColorPick value={v.color ?? ''} set={(color) => !locked && set({ color })} none={t('ui.none')} /></div>
          <Row title={t('role.hoist')} on={!!v.hoist} disabled={locked} set={(hoist) => set({ hoist })} />
          <Row title={t('role.mention')} on={!!v.mention} disabled={locked} set={(mention) => set({ mention })} />
        </>
      )}
      {permGroups.map((g) => <div key={g.name}><h3>{t(g.name)}</h3>{g.keys.map((k) => <Row key={k} title={t(('perm.' + k) as Key)} hint={k === 'admin' || k === 'view' || k === 'all' ? t(('perm.' + k + 'Hint') as Key) : undefined} disabled={locked || (!has(s.perms, P[k]))} on={(v.perms & P[k]) !== 0} set={(on) => set({ perms: (on ? v.perms | P[k] : v.perms & ~P[k]) >>> 0 })} />)}</div>)}
      {!every && members.length > 0 && <><h3>{tn('chat.people', members.length)}</h3><div class="lines">{members.slice(0, 50).map((m) => <div class="line" key={m.id}><Avatar id={m.id} size={28} /><b>{nameOf(m.id, s)}</b>{(above(s, m.id) || m.id === me.value) && <IconBtn n="close" size={16} label={t('ui.remove')} onClick={() => void attempt(api.setRoles(s.id, m.id, (m.roles ?? []).filter((x) => x !== r.id)), why)} />}</div>)}</div></>}
      {!every && !locked && <><h3 class="danger">{t('sec.danger')}</h3><Btn kind="danger" icon="trash" onClick={() => void del()}>{t('role.delete')}</Btn></>}
      {!same && <SaveBar busy={busy} ok={() => void save()} undo={() => setV({ ...r })} off={!v.name.trim()} />}
    </div>
  );
}

function Emojis({ s }: { s: Space }) {
  const list = s.emojis ?? [];
  const add = async () => {
    for (const f of (await pickFiles('image/png,image/jpeg,image/gif,image/webp')).slice(0, 20)) {
      const base = f.name.replace(/\.\w+$/, '').replace(/\W+/g, '_').replace(/^_+|_+$/g, '').slice(0, 30) || 'emoji';
      let name = base.length < 2 ? base + '_1' : base;
      for (let i = 2; spaceOf(s.id)?.emojis?.some((e) => e.name === name); i++) name = base.slice(0, 27) + '_' + i;
      const data = await toEmoji(f).catch(() => '');
      if (!data) { toast(t('err.bad_image'), 'bad'); continue; }
      if (!(await attempt(api.putEmoji(s.id, name, data).then(() => true), why))) break;
    }
  };
  return (
    <>
      <p class="page-text">{t('com.emojisText')}</p>
      <div class="btns"><Btn kind="primary" icon="upload" onClick={() => void add()}>{t('com.addEmoji')}</Btn><span class="dimmed">{num(list.length)}</span></div>
      {list.length ? <div class="emoji-list">{list.map((e) => <div key={e.id} class="line"><img src={e.url} alt="" /><b>:{e.name}:</b><span class="dimmed">{nameOf(e.by, s)}</span><IconBtn n="trash" danger size={17} label={t('ui.delete')} onClick={() => void confirmBox({ title: t('com.delEmoji', { name: e.name }), ok: t('ui.delete'), danger: true }).then((x) => { if (x !== null) void attempt(api.deleteEmoji(s.id, e.id), why); })} /></div>)}</div> : <Empty icon="smile" title={t('com.noEmojis')} />}
    </>
  );
}

function People({ s }: { s: Space }) {
  const [q, setQ] = useState('');
  const [role, setRole] = useState('');
  const list = s.members.filter((m) => (!role || m.roles?.includes(role)) && (nameOf(m.id, s) + ' ' + userOf(m.id).name + ' ' + userOf(m.id).tag).toLowerCase().includes(q.toLowerCase())).sort((a, b) => rankOf(s, b.id) - rankOf(s, a.id) || nameOf(a.id, s).localeCompare(nameOf(b.id, s)));
  return (
    <>
      <div class="two"><Input value={q} set={setQ} placeholder={t('ui.filter')} /><Pick value={role} set={setRole} label={t('role.roles')} options={[{ v: '', label: t('role.any') }, ...s.roles.filter((r) => r.id !== 'everyone').map((r) => ({ v: r.id, label: r.name }))]} /></div>
      <div class="lines">{list.slice(0, 200).map((m) => (
        <div class="line person" key={m.id} onContextMenu={(e) => userMenu(e, m.id, s)}>
          <Avatar id={m.id} size={36} status /><b style={{ color: colorOf(m.id, s) }}>{nameOf(m.id, s)}{s.owner === m.id && <Icon n="crown" size={14} class="crown" />}<small>{userOf(m.id).tag} · {t('me.joined', { d: shortDate(m.joined) })}</small></b>
          <span class="line-roles">{(m.roles ?? []).map((x) => s.roles.find((r) => r.id === x)).filter((r) => !!r).slice(0, 3).map((r) => <span class="role" key={r!.id}><i style={{ background: r!.color || 'var(--tx3)' }} />{r!.name}</span>)}</span>
          <IconBtn n="more" label={t('ui.more')} onClick={(e) => userMenu(e, m.id, s)} />
        </div>
      ))}</div>
      <p class="dimmed">{tn('chat.people', list.length)}</p>
    </>
  );
}

function useAdmin(s: Space): [Admin | null, () => void] {
  const [a, set] = useState<Admin | null>(null);
  const load = () => void attempt(api.admin(s.id), why).then((x) => x && set(x));
  useEffect(load, [s]);
  return [a, load];
}
function Invites({ s }: { s: Space }) {
  const [a, load] = useAdmin(s);
  return (
    <>
      <p class="page-text">{t('com.invitesText')}</p>
      {has(s.perms, P.invite) && <div class="btns"><Btn kind="primary" icon="plus" onClick={() => openInvite(s)}>{t('com.newInvite')}</Btn></div>}
      {a && (a.invites.length ? <div class="lines">{a.invites.map((i) => (
        <div class="line" key={i.key}><Avatar id={i.by} size={32} /><b>{nameOf(i.by, s)}<small>{t('com.inviteMade', { t: ago(i.at) })} · {i.exp ? (i.exp > Date.now() ? t('com.inviteEnds', { t: until(i.exp) }) : t('com.inviteOver')) : t('com.inviteNever')}</small></b><span class="dimmed">{i.max ? `${i.uses}/${i.max}` : tn('com.uses', i.uses)}</span><Btn small kind="danger" onClick={() => void attempt(api.revokeInvite(s.id, i.key), why).then(load)}>{t('com.revoke')}</Btn></div>
      ))}</div> : <Empty icon="mesh" title={t('com.noInvites')} />)}
    </>
  );
}
function Bans({ s }: { s: Space }) {
  const [a, load] = useAdmin(s);
  return a ? (a.bans.length ? <div class="lines">{a.bans.map((b) => <div class="line" key={b.id}><Avatar id={b.id} size={32} /><b>{nameOf(b.id)}<small>{b.reason || t('com.noReason')} · {nameOf(b.by, s)} · {shortDate(b.at)}</small></b><Btn small onClick={() => void attempt(api.unban(s.id, b.id), why).then(load)}>{t('com.unban')}</Btn></div>)}</div> : <Empty icon="ban" title={t('com.noBans')} />) : <></>;
}

const logIcon: Record<string, IconName> = { join: 'forward', leave: 'back', kick: 'leave', ban: 'ban', unban: 'userOk', meta: 'gear', 'ch.put': 'hash', 'ch.del': 'trash', 'ch.order': 'list', 'role.put': 'shield', 'role.del': 'trash', 'role.order': 'list', roles: 'shield', nick: 'edit', timeout: 'timer', hush: 'micOff', 'inv.put': 'mesh', 'inv.del': 'unlink', del: 'trash', pin: 'pin', 'emoji.put': 'smile', 'emoji.del': 'trash', owner: 'crown', close: 'power', genesis: 'sparkles', 'asset.put': 'sticker', 'asset.del': 'trash', automod: 'filter', 'plan.put': 'plan', 'plan.del': 'plan', 'bot.put': 'bot', 'bot.del': 'bot', thread: 'thread', filter: 'filter' };
const logKinds: Record<string, (type: string) => boolean> = {
  '': () => true,
  people: (x) => ['join', 'leave', 'add', 'kick', 'ban', 'unban', 'timeout', 'hush', 'roles', 'nick', 'owner'].includes(x),
  msgs: (x) => ['del', 'pin', 'thread'].includes(x),
  filter: (x) => x === 'filter' || x === 'automod',
  place: (x) => /^(ch|role|emoji|asset|plan|bot|inv)\.|^(meta|genesis|close|automod)$/.test(x),
};
function Log({ s }: { s: Space }) {
  const [a] = useAdmin(s);
  const [kind, setKind] = useState('');
  const [who, setWho] = useState('');
  const [many, setMany] = useState(100);
  const line = (x: Audit) => {
    const b = (x.body ?? {}) as Record<string, any>;
    const k = ('log.' + (x.type === 'timeout' && !(b.until > x.at) ? 'untimeout' : x.type === 'hush' && !b.until ? 'unhush' : x.type === 'pin' && !b.on ? 'unpin' : x.type)) as Key;
    const who = typeof b.u === 'string' ? nameOf(b.u, s) : '';
    const what = b.name ?? b.title ?? b.n ?? channelOf(s, b.id)?.name ?? s.roles.find((r) => r.id === b.id)?.name ?? '';
    if (x.type === 'filter') return { text: t('log.filter', { rule: t(('mod.r.' + b.rule) as Key), name: channelOf(s, b.ch)?.name ?? '…' }), reason: '' };
    const names: Record<string, string> = { user: who, name: String(what), t: b.until ? spanName(Math.max(1, Math.round((b.until - x.at) / 60000))) : '' };
    return { text: t(k in S ? k : 'log.other', names), reason: typeof b.r === 'string' ? b.r : '' };
  };
  // whoever did it or whoever it was done to
  const all = (a?.audit ?? []).filter((x) => logKinds[kind](x.type) && (!who || x.by === who || (x.body as any)?.u === who));
  const people = [...new Set((a?.audit ?? []).flatMap((x) => [x.by, (x.body as any)?.u]).filter((x): x is string => typeof x === 'string' && !!x))].map((id) => ({ v: id, label: nameOf(id, s) })).sort((x, y) => x.label.localeCompare(y.label));
  return a ? (
    <>
    <div class="two"><Pick value={kind} set={setKind} label={t('log.kind')} options={Object.keys(logKinds).map((k) => ({ v: k, label: t(('log.k.' + (k || 'all')) as Key) }))} /><Pick value={who} set={setWho} label={t('search.from')} options={[{ v: '', label: t('search.anyone') }, ...people]} /></div>
    <div class="lines log">{all.slice(0, many).map((x) => { const l = line(x); return <div class="line" key={x.id}><Icon n={logIcon[x.type] ?? 'info'} size={18} /><b><span>{nameOf(x.by, s)} {l.text}</span><small title={fullDate(x.at)}>{ago(x.at)}{l.reason && ' · ' + l.reason}</small></b></div>; })}{!all.length && <Empty icon="log" title={t(a.audit.length ? 'search.none' : 'com.noLog')} />}{all.length > many && <Btn wide onClick={() => setMany(many + 100)}>{t('ui.more')}</Btn>}</div>
    </>
  ) : <></>;
}
