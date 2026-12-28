import { signal } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { generateRandomAvatar, getDeterministicAvatar } from '../avatar';
import { ios, phone } from '../phone';
import { api } from '../api';
import { bytes, languages, t, tn, why, type Key, type Lang, lang } from '../i18n';
import { Icon, type IconName } from '../icons';
import { pickFiles, toBanner } from '../media';
import { KEYBOARD_PACKS, MOUSE_PACKS, sound, type KeySoundPack, type MouseSoundPack } from '../sound';
import {
  bootInfo, change, changeSettings, friends, me, nameOf, online, policy, profile, reach, settings, tor, userOf, vault,
} from '../store';
import { looks, moreThemes, ownThemes } from '../theme';
import type { Look, Settings, VaultState } from '../types';
import { call, refreshDevices } from '../voice';
import { keyLabel } from './calls';
import { Area, Avatar, Btn, Dialog, Field, IconBtn, Input, Note, Pass, Pick, Row, Seg, Slider, attempt, confirmBox, copyText, cx, openModal, toast } from './kit';
import { choosePicture } from './places';
import { shortcuts } from './shortcuts';
import { DevicesTab, NodeTab, Versions, openRescue } from './trust';

type Tab = 'profile' | 'privacy' | 'security' | 'devices' | 'node' | 'look' | 'notify' | 'voice' | 'network' | 'data' | 'keys' | 'about';
const allTabs: { id: Tab; key: Key; icon: IconName; group: Key }[] = [
  { id: 'profile', key: 'set.profile', icon: 'person', group: 'set.you' }, { id: 'privacy', key: 'set.privacy', icon: 'eyeOff', group: 'set.you' }, { id: 'security', key: 'set.security', icon: 'lock', group: 'set.you' }, { id: 'devices', key: 'set.devices', icon: 'mobile', group: 'set.you' },
  { id: 'look', key: 'set.look', icon: 'palette', group: 'set.app' }, { id: 'notify', key: 'set.notify', icon: 'bell', group: 'set.app' }, { id: 'voice', key: 'set.voice', icon: 'mic', group: 'set.app' },
  { id: 'network', key: 'set.network', icon: 'mesh', group: 'set.app' }, { id: 'node', key: 'set.node', icon: 'router', group: 'set.app' }, { id: 'data', key: 'set.data', icon: 'disk', group: 'set.app' }, { id: 'keys', key: 'set.keys', icon: 'keyboard', group: 'set.app' }, { id: 'about', key: 'set.about', icon: 'info', group: 'set.app' },
];
const tabs = allTabs.filter((x) => !phone || x.id !== 'keys');
const tab = signal<Tab>('profile');

export function openSettings(at = ''): void {
  tab.value = (at || 'profile') as Tab;
  openModal((close) => <SettingsBox close={close} deep={!!at} />);
}

/**
 * Settings and community settings share this frame: sections at the left, one page at the right. In a
 * narrow window it is one or the other, and `deep` goes straight to the page.
 */
export function Sheet({ title, groups, at, set, close, children, foot, deep }: {
  deep?: boolean;
  title: string; groups: { name: string; items: { id: string; name: string; icon: IconName }[] }[]; at: string; set: (id: string) => void; close: () => void; children: preact.ComponentChildren; foot?: preact.ComponentChildren;
}) {
  const body = useRef<HTMLDivElement>(null);
  const [list, setList] = useState(!deep);
  useEffect(() => body.current?.scrollTo(0, 0), [at, list]);
  const name = groups.flatMap((g) => g.items).find((x) => x.id === at)?.name;
  return (
    <div class={cx('sheet', list && 'list')} role="dialog" aria-modal="true" aria-label={title}>
      <nav class="sheet-nav">
        <div class="col-title"><span>{title}</span><IconBtn n="close" class="sheet-shut" label={t('ui.close')} size={22} onClick={close} /></div>
        {groups.map((g) => <div key={g.name}><h4>{g.name}</h4>{g.items.map((x) => <button type="button" key={x.id} class={cx('chan', x.id === at && 'on')} aria-current={x.id === at ? 'page' : undefined} onClick={() => { set(x.id); setList(false); }}><Icon n={x.icon} size={18} /><span>{x.name}</span></button>)}</div>)}
        {foot}
      </nav>
      <section class="sheet-main">
        <header><IconBtn n="back" class="sheet-back" label={t('ui.back')} size={20} onClick={() => setList(true)} /><h2>{name}</h2><IconBtn n="close" label={t('ui.close')} size={22} onClick={close} /></header>
        <div class="sheet-body" ref={body}>{children}</div>
      </section>
    </div>
  );
}

function SettingsBox({ close, deep }: { close: () => void; deep: boolean }) {
  const at = tab.value;
  useEffect(() => { if (!online.value) close(); }, [online.value]);
  const groups = [...new Set(tabs.map((x) => x.group))].map((g) => ({ name: t(g), items: tabs.filter((x) => x.group === g).map((x) => ({ id: x.id, name: t(x.key), icon: x.icon })) }));
  const pages: Record<Tab, () => preact.JSX.Element> = { profile: ProfileTab, privacy: PrivacyTab, security: SecurityTab, devices: DevicesTab, node: NodeTab, look: LookTab, notify: NotifyTab, voice: VoiceTab, network: NetworkTab, data: DataTab, keys: KeysTab, about: AboutTab };
  const Page = pages[at];
  const foot = ios ? undefined : <div class="sheet-foot"><button type="button" class="chan danger" onClick={() => void api.quit()}><Icon n="power" size={18} /><span>{t('set.quit')}</span></button></div>;
  return <Sheet deep={deep} title={t('set.title')} groups={groups} at={at} set={(x) => (tab.value = x as Tab)} close={close} foot={foot}><Page /></Sheet>;
}

const put = (p: Partial<Settings>) => void changeSettings(p);
const colors = ['#d9a441', '#e5585e', '#e8794a', '#e6c34a', '#5fc27e', '#3fc1c9', '#5b9cf5', '#8b7cf6', '#c778dd', '#ec6fa8', '#9aa3ad'];

export function ColorPick({ value, set, none }: { value: string; set: (v: string) => void; none?: string }) {
  return (
    <div class="colors" role="radiogroup">
      {none !== undefined && <button type="button" role="radio" aria-checked={!value} aria-label={none} data-tip={none} class={cx('color none', !value && 'on')} onClick={() => set('')}><Icon n="ban" size={16} /></button>}
      {colors.map((c) => <button type="button" key={c} role="radio" aria-checked={value === c} aria-label={c} class={cx('color', value === c && 'on')} style={{ background: c }} onClick={() => set(c)}>{value === c && <Icon n="check" size={15} />}</button>)}
      <label class={cx('color custom', !!value && !colors.includes(value) && 'on')} style={value && !colors.includes(value) ? { background: value } : undefined} data-tip={t('ui.otherColor')}><Icon n="palette" size={15} /><input type="color" value={value || '#888888'} aria-label={t('ui.otherColor')} onChange={(e) => set(e.currentTarget.value)} /></label>
    </div>
  );
}

function ProfileTab() {
  const [p, set] = useState({ ...profile.value });
  const [busy, setBusy] = useState(false);
  const now = profile.value;
  const dirty = (['name', 'avatar', 'banner', 'bio', 'color', 'pronouns'] as const).some((k) => (p[k] ?? '') !== (now[k] ?? ''));
  const save = async () => {
    setBusy(true);
    if (await attempt(api.setProfile({ ...p, name: p.name.trim() }).then(() => true), why)) { profile.value = { ...p, name: p.name.trim() }; toast(t('ui.saved'), 'ok'); }
    setBusy(false);
  };
  const banner = async () => {
    const [f] = await pickFiles('image/png,image/jpeg,image/webp', false);
    if (f) await toBanner(f).then((b) => set({ ...p, banner: b }), () => toast(t('err.bad_image'), 'bad'));
  };
  return (
    <div class="two-cols">
      <div>
        <Field label={t('me.name')}><Input value={p.name} set={(name) => set({ ...p, name })} maxLength={32} /></Field>
        <Field label={t('me.pronouns')}><Input value={p.pronouns ?? ''} set={(pronouns) => set({ ...p, pronouns })} maxLength={30} placeholder={t('me.pronounsEx')} /></Field>
        <div class="field"><span class="field-label">{t('me.avatar')}</span><div class="btns"><Btn icon="photo" onClick={() => void choosePicture().then((a) => a && set({ ...p, avatar: a }))}>{t('pic.choose')}</Btn><Btn icon="dice" onClick={() => set({ ...p, avatar: generateRandomAvatar(128) })}>{t('pic.random')}</Btn>{p.avatar && <Btn kind="ghost" onClick={() => set({ ...p, avatar: '' })}>{t('ui.remove')}</Btn>}</div></div>
        <div class="field"><span class="field-label">{t('me.banner')}</span><div class="btns"><Btn icon="image" onClick={() => void banner()}>{t('pic.choose')}</Btn>{p.banner && <Btn kind="ghost" onClick={() => set({ ...p, banner: '' })}>{t('ui.remove')}</Btn>}</div></div>
        <div class="field"><span class="field-label">{t('me.color')}</span><ColorPick value={p.color ?? ''} set={(color) => set({ ...p, color })} none={t('ui.none')} /></div>
        <Field label={t('me.bio')} right={`${(p.bio ?? '').length}/300`} hint={t('me.bioHint')}><Area value={p.bio ?? ''} set={(bio) => set({ ...p, bio })} maxLength={300} rows={4} /></Field>
      </div>
      <div>
        <span class="field-label">{t('me.preview')}</span>
        <div class="pcard flat">
          <div class="pcard-banner" style={{ background: p.banner ? undefined : p.color || undefined, backgroundImage: p.banner ? `url(${p.banner})` : undefined }} />
          <div class="pcard-av"><span class="av" style={{ width: 76, height: 76 }}><img src={p.avatar || getDeterministicAvatar(me.value, 96)} alt="" /><i class="st online" /></span></div>
          <div class="pcard-body"><h3>{p.name || '…'}</h3><p class="pcard-sub"><span>{userOf(me.value).tag}</span>{p.pronouns && <span>{p.pronouns}</span>}</p>{p.bio && <p class="pcard-bio">{p.bio}</p>}</div>
        </div>
      </div>
      {dirty && <SaveBar busy={busy} ok={() => void save()} undo={() => set({ ...now })} off={!p.name.trim()} />}
    </div>
  );
}
export const SaveBar = ({ busy, ok, undo, off }: { busy: boolean; ok: () => void; undo: () => void; off?: boolean }) => (
  <div class="savebar" role="status"><span>{t('ui.unsaved')}</span><Btn kind="ghost" onClick={undo}>{t('ui.undo')}</Btn><Btn kind="ok" busy={busy} disabled={off} onClick={ok}>{t('ui.save')}</Btn></div>
);

function PrivacyTab() {
  const s = settings.value;
  const blocked = friends.value.filter((f) => f.state === 'blocked');
  return (
    <>
      <h3>{t('priv.who')}</h3>
      <div class="radios" role="radiogroup">{(['all', 'members', 'friends'] as const).map((x) => <button type="button" key={x} role="radio" aria-checked={policy.value === x} class={cx('radio', policy.value === x && 'on')} onClick={() => { policy.value = x; void api.setPolicy(x); }}><i class={cx('tick radio', policy.value === x && 'on')} /><span><b>{t(('priv.' + x) as Key)}</b><small>{t(('priv.' + x + 'Hint') as Key)}</small></span></button>)}</div>
      <h3>{t('priv.address')}</h3>
      <Row title={t('priv.torOnly')} hint={t('priv.torOnlyHint')} on={s.torOnly} set={(torOnly) => put(torOnly ? { torOnly, tor: true } : { torOnly })} />
      <Row title={t('priv.call')} hint={t('priv.callHint')} on={s.privateCall || s.torOnly} disabled={s.torOnly} set={(privateCall) => put({ privateCall })} />
      <Row title={t('priv.middle')} hint={t(('priv.middle.' + s.callRelay) as Key)}><Pick value={s.callRelay} set={(callRelay) => put({ callRelay })} options={(['auto', 'always', 'off'] as const).map((v) => ({ v, label: t(('priv.middleName.' + v) as Key) }))} /></Row>
      <Row title={t('priv.lend')} hint={t('priv.lendHint')} on={s.lendRelay && s.callRelay !== 'off'} disabled={s.callRelay === 'off'} set={(lendRelay) => put({ lendRelay })} />
      <Row title={t('priv.links')} hint={t('priv.linksHint')}><Pick value={s.linkPreview} set={(linkPreview) => put({ linkPreview })} options={(['ask', 'auto', 'off'] as const).map((v) => ({ v, label: t(('priv.links.' + v) as Key) }))} /></Row>
      <Row title={t('priv.relay')} hint={t('priv.relayHint')} on={s.relay} set={(relay) => put({ relay })} />
      <Row title={t('priv.keep')} hint={t('priv.keepHint')} on={s.keepFiles} set={(keepFiles) => put({ keepFiles })} />
      <Row title={t('nearby.visible')} hint={t('nearby.visibleText')} on={s.visible} set={(visible) => put({ visible })} />
      <h3>{t('friends.blocked')}</h3>
      {blocked.length ? <div class="lines">{blocked.map((f) => <div class="line" key={f.id}><Avatar id={f.id} size={32} /><b>{nameOf(f.id)}</b><Btn small onClick={() => void api.block(f.id, false)}>{t('friend.unblock')}</Btn></div>)}</div> : <p class="dimmed">{t('friends.noneBlocked')}</p>}
    </>
  );
}

function SecurityTab() {
  const v = vault.value;
  const s = settings.value;
  const ask = (o: { title: string; text?: string; ok: string; danger?: boolean; now?: boolean; next?: 'password' | 'pin'; run: (now: string, next: string) => Promise<VaultState | void> }) => {
    const Box = ({ close }: { close: () => void }) => {
      const [now, setNow] = useState('');
      const [next, setNext] = useState('');
      const [again, setAgain] = useState('');
      const [err, setErr] = useState('');
      const [busy, setBusy] = useState(false);
      const pin = o.next === 'pin';
      const ok = async () => {
        if (o.next && next !== again) return setErr(t('sec.different'));
        setBusy(true);
        try {
          const r = await o.run(now, next);
          if (r) vault.value = r;
          close();
          toast(t('ui.saved'), 'ok');
        } catch (e) { setErr(why(e)); setBusy(false); }
      };
      const digits = (x: string) => (pin ? x.replace(/\D/g, '').slice(0, 8) : x);
      return (
        <Dialog title={o.title} sub={o.text} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind={o.danger ? 'danger' : 'primary'} type="submit" busy={busy} disabled={(o.now && !now) || (o.next && (!next || !again))}>{o.ok}</Btn></>}>
          {o.now && <Field label={t('sec.current')} error={!o.next ? err : ''}><Pass value={now} set={setNow} /></Field>}
          {o.next && <><Field label={t(pin ? 'sec.newPin' : 'sec.newPassword')} hint={t(pin ? 'sec.pinRule' : 'sec.passwordRule')}><Pass value={next} set={(x) => setNext(digits(x))} inputMode={pin ? 'numeric' : undefined} /></Field><Field label={t('sec.repeat')} error={err}><Pass value={again} set={(x) => setAgain(digits(x))} inputMode={pin ? 'numeric' : undefined} /></Field></>}
        </Dialog>
      );
    };
    openModal((close) => <Box close={close} />);
  };
  const setPassword = () => ask({ title: t(v.password ? 'sec.changePassword' : 'sec.addPassword'), text: t('sec.passwordText'), ok: t('ui.save'), now: v.password, next: 'password', run: (a, b) => api.setPassword(a, b) });
  const biometric = v.biometry || 'Face ID / Touch ID';
  const toggleBiometric = () => ask({
    title: biometric, text: t('sec.biometric', { method: biometric }), now: true,
    ok: t(v.biometric ? 'sec.biometricOff' : 'sec.biometricOn'), run: (password) => api.setBiometric(password, !v.biometric),
  });
  return (
    <>
      <p class="page-text">{t('sec.about')}</p>
      <h3>{t('sec.lock')}</h3>
      {ios && v.password && <Btn wide icon="lock" onClick={() => void api.lock()}>{t('lock.now')}</Btn>}
      {ios && (v.biometry || v.biometric) && <Row title={biometric} hint={t(v.password ? 'sec.biometric' : 'sec.biometricPassword', { method: biometric })} disabled={!v.password}>
        <Btn disabled={!v.password} onClick={toggleBiometric}>{t(v.biometric ? 'sec.biometricOff' : 'sec.biometricOn')}</Btn>
      </Row>}
      <Row title={t('sec.password')} hint={t(v.password ? 'sec.passwordOn' : 'sec.passwordOff')}><Btn kind={v.password ? 'plain' : 'primary'} onClick={setPassword}>{t(v.password ? 'ui.change' : 'ui.create')}</Btn>{v.password && <Btn kind="ghost" onClick={() => ask({ title: t('sec.removePassword'), text: t('sec.removeText'), ok: t('ui.remove'), danger: true, now: true, run: (a) => api.removePassword(a) })}>{t('ui.remove')}</Btn>}</Row>
      <Row title={t('sec.pin')} hint={t('sec.pinText')} disabled={!v.password}><Btn disabled={!v.password} onClick={() => ask({ title: t('sec.pin'), text: t('sec.pinText'), ok: t('ui.save'), now: true, next: 'pin', run: (a, b) => api.setPin(a, b) })}>{t(v.pin ? 'ui.change' : 'ui.create')}</Btn>{!!v.pin && <Btn kind="ghost" onClick={() => ask({ title: t('sec.removePin'), ok: t('ui.remove'), danger: true, now: true, run: (a) => api.setPin(a, '') })}>{t('ui.remove')}</Btn>}</Row>
      <Row title={t('sec.panic')} hint={t('sec.panicText')} disabled={!v.password}><Btn disabled={!v.password} onClick={() => ask({ title: t('sec.panic'), text: t('sec.panicText'), ok: t('ui.save'), now: true, next: 'pin', run: (a, b) => api.setPanic(a, b) })}>{t(v.panic ? 'ui.change' : 'ui.create')}</Btn>{v.panic && <Btn kind="ghost" onClick={() => ask({ title: t('sec.removePanic'), ok: t('ui.remove'), danger: true, now: true, run: (a) => api.setPanic(a, '') })}>{t('ui.remove')}</Btn>}</Row>
      <Row title={t('sec.auto')} hint={t('sec.autoText')} disabled={!v.password}><Pick disabled={!v.password} value={s.autoLock} set={(autoLock) => put({ autoLock })} options={[0, 1, 5, 15, 30, 60, 240].map((n) => ({ v: n, label: n ? (n < 60 ? tn('time.minutes', n) : tn('time.hours', n / 60)) : t('ui.never') }))} /></Row>
      {!v.password && <Note kind={v.guard === 'none' ? 'bad' : 'info'}>{t(v.guard === 'none' ? 'sec.unguarded' : 'sec.noPassword')}</Note>}
      <h3>{t('sec.identity')}</h3>
      <Row title={t('sec.rescue')} hint={t(v.password ? 'sec.rescuePass' : 'sec.rescueText')} disabled={v.password}><Btn kind={!v.password && !v.noted ? 'primary' : 'plain'} disabled={v.password} onClick={openRescue}>{t('sec.rescueShow')}</Btn></Row>
      <Row title={t('me.id')} hint={t('sec.idText')}><Btn icon="copy" onClick={() => void copyText(me.value)}>{t('ui.copy')}</Btn></Row>
      <h3 class="danger">{t('sec.danger')}</h3>
      <Row title={t('sec.wipe')} hint={t('sec.wipeText')}><Btn kind="danger" icon="trash" onClick={() => void askWipe()}>{t('sec.wipeGo')}</Btn></Row>
    </>
  );
}
async function askWipe() {
  const pass = vault.peek().password;
  const x = await confirmBox({ title: t('sec.wipeQ'), text: t('sec.wipeSure'), ok: t('sec.wipeGo'), danger: true, field: pass ? { label: t('sec.current'), type: 'password' } : { label: t('sec.typeWipe', { w: t('sec.wipeWord') }) } });
  if (x === null) return;
  if (!pass && x.trim().toLowerCase() !== t('sec.wipeWord').toLowerCase()) return toast(t('sec.wipeNot'), 'bad');
  await attempt(change(() => api.wipe(x)), why);
}

const lookAccent: Record<Look, string[]> = { vholta: ['#17171c', '#101014', '#6d78f0'], modern: ['#1b1b24', '#121217', '#f2f2f5'], retro: ['#1c1c1c', '#000000', '#d9a441'], irc: ['#000000', '#000000', '#efbb8d'] };
export function ColorChoices() {
  const s = settings.value;
  return (
    <div class="themes">
      {ownThemes.map((x) => (
        <button type="button" key={x.id} class={cx('theme own', 't-' + x.id, s.theme === x.id && 'on')}
          data-look={s.style} aria-pressed={s.theme === x.id} onClick={() => put({ theme: x.id })}>
          <i /><span>{t(('color.' + x.id) as Key)}</span>
        </button>
      ))}
    </div>
  );
}

export function LookCards({ value, set }: { value: Look; set: (l: Look) => void }) {
  return (
    <div class="looks" role="radiogroup">
      {looks.map((l) => (
        <button type="button" key={l} role="radio" aria-checked={value === l} class={cx('look', 'mini-' + l, value === l && 'on')} onClick={() => set(l)}>
          <span class="mini" style={{ '--a': lookAccent[l][0], '--b': lookAccent[l][1], '--c': lookAccent[l][2] }} aria-hidden="true"><i class="m-rail"><i /><i /><i /></i><i class="m-side"><i /><i /><i /></i><i class="m-main"><i /><i /><i /><i class="m-box" /></i></span>
          <b>{t(('look.' + l) as Key)}</b><small>{t(('look.' + l + 'Hint') as Key)}</small>
        </button>
      ))}
    </div>
  );
}
const icons = ['split-ring', 'vholta-buddy', 'twin-brackets', 'acoustic-core', 'irc-terminal'];
const iconFile = (id: string, theme: string) => './logos/' + (id === 'irc-terminal' ? { amber: 'irc-amber', green: 'irc-green', crimson: 'irc-crimson' }[theme] ?? 'irc-copper' : id) + '.png';

function LookTab() {
  const s = settings.value;
  const mode = moreThemes.find((x) => x.id === s.theme);
  const [q, setQ] = useState('');
  return (
    <>
      {!phone && <>
        <h3>{t('look.style')}</h3>
        <LookCards value={s.style} set={(style) => put({ style })} />
      </>}
      <h3>{t('look.color')}</h3>
      <ColorChoices />
      <details class="more" open={!!mode}><summary>{t('look.more', { n: moreThemes.length })}</summary>
        <Input value={q} set={setQ} placeholder={t('ui.filter')} />
        <div class="themes">{moreThemes.filter((x) => x.name.toLowerCase().includes(q.toLowerCase())).map((x) => <button type="button" key={x.id} class={cx('theme', s.theme === x.id && 'on')} aria-pressed={s.theme === x.id} onClick={() => put({ theme: x.id })}><i style={{ background: `linear-gradient(135deg, ${x.dark} 0 46%, ${x.card} 46% 62%, ${x.accent} 62%)` }} /><span>{x.name}</span></button>)}</div>
      </details>
      {(mode || s.style === 'vholta' || s.style === 'modern') && <Row title={t('look.mode')}><Seg value={s.appearance} set={(appearance) => put({ appearance })} options={(['dark', 'light', ...(mode ? ['soft'] : []), 'system'] as string[]).filter((m) => m !== 'light' || !mode || mode.modes.includes('light')).map((m) => ({ v: m, label: t(('mode.' + m) as Key) }))} /></Row>}
      <h3>{t('look.text')}</h3>
      <Row title={t('look.size')}><Slider value={s.fontSize} min={12} max={20} show={(v) => v + ' px'} label={t('look.size')} set={(fontSize) => (settings.value = { ...settings.peek(), fontSize })} done={(fontSize) => put({ fontSize })} /></Row>
      <Row title={t('look.compact')} hint={t('look.compactHint')} on={s.compact} set={(compact) => put({ compact })} />
      <Row title={t('look.motion')} hint={t('look.motionHint')} on={s.motion} set={(motion) => put({ motion })} />
      <Row title={t('look.scan')} hint={t('look.scanHint')}><Seg value={s.scanlines} set={(scanlines) => put({ scanlines })} options={[{ v: 'off', label: t('ui.off') }, { v: 'subtle', label: t('scan.subtle') }, { v: 'crt', label: 'CRT' }]} /></Row>
      {!phone && <h3>{t('look.window')}</h3>}
      <Row title={t('look.lang')}><Pick<string> value={lang.value} set={(language) => put({ language: language as Lang })} options={languages.map((l) => ({ v: l.id as string, label: l.name }))} /></Row>
      {!phone && <>
        <Row title={t('look.top')} on={s.onTop} set={(onTop) => put({ onTop })} />
        <Row title={t('look.opacity')}><Slider value={Math.round(s.opacity * 100)} min={45} max={100} show={(v) => v + '%'} label={t('look.opacity')} set={(v) => (settings.value = { ...settings.peek(), opacity: v / 100 })} done={(v) => put({ opacity: v / 100 })} /></Row>
        <Row title={t('look.tray')} hint={t('look.trayHint')} on={s.tray} set={(tray) => put({ tray })} />
        <div class="field"><span class="field-label">{t('look.icon')}</span><div class="appicons" role="radiogroup">{icons.map((i) => <button type="button" key={i} role="radio" aria-checked={s.appIcon === i} aria-label={i} class={cx(s.appIcon === i && 'on')} onClick={() => put({ appIcon: i })}><img src={iconFile(i, s.theme)} alt="" /></button>)}</div></div>
      </>}
    </>
  );
}

function NotifyTab() {
  const s = settings.value;
  const [allowed, setAllowed] = useState(() => phone?.allowed('notices'));
  useEffect(() => {
    if (!ios) return;
    const refresh = () => setAllowed(phone?.allowed('notices'));
    window.addEventListener('focus', refresh);
    return () => window.removeEventListener('focus', refresh);
  }, []);
  return (
    <>
      <Row title={t('ntf.on')} hint={t('ntf.onHint')} on={s.notify} set={(notify) => put({ notify })} />
      {ios && s.notify && !allowed && <Row title={t('ntf.permission')}><Btn onClick={() => phone?.allow('noticeSettings')}>{t('ntf.settings')}</Btn></Row>}
      <Row title={t('ntf.text')} hint={t('ntf.textHint')} on={s.notifyText} disabled={!s.notify} set={(notifyText) => put({ notifyText })} />
      <Row title={t('ntf.sound')} hint={t('ntf.soundHint')} on={s.sound} set={(v) => { put({ sound: v }); if (v) setTimeout(() => sound.playMention(), 60); }} />
      <Row title={t('ntf.volume')}><Slider value={Math.round(s.volume * 100)} min={0} max={100} show={(v) => v + '%'} label={t('ntf.volume')} set={(v) => (settings.value = { ...settings.peek(), volume: v / 100 })} done={(v) => { put({ volume: v / 100 }); sound.playMention(); }} /></Row>
      <Row title={t('ntf.away')} hint={t('ntf.awayHint')}><Pick value={s.autoAway} set={(autoAway) => put({ autoAway })} options={[0, 5, 10, 30, 60].map((n) => ({ v: n, label: n ? tn('time.minutes', n) : t('ui.never') }))} /></Row>
      {!ios && <>
      <h3>{t('ntf.touch')}</h3>
      <Row title={t('ntf.keys')} on={s.keySound} set={(keySound) => { put({ keySound }); if (keySound) setTimeout(() => sound.testKeyboard(), 60); }} />
      {s.keySound && <Row title={t('ntf.keyPack')}><Pick value={s.keyPack} set={(keyPack) => { put({ keyPack }); sound.testKeyboard(keyPack as KeySoundPack); }} options={Object.entries(KEYBOARD_PACKS).map(([v, p]) => ({ v, label: p.label }))} /></Row>}
      <Row title={t('ntf.clicks')} on={s.clicks} set={(clicks) => { put({ clicks }); if (clicks) setTimeout(() => sound.testMouse(), 60); }} />
      {s.clicks && <Row title={t('ntf.clickPack')}><Pick value={s.clickPack} set={(clickPack) => { put({ clickPack }); sound.testMouse(clickPack as MouseSoundPack); }} options={MOUSE_PACKS.map((p) => ({ v: p.id as string, label: p.label }))} /></Row>}
      {(s.keySound || s.clicks) && <Row title={t('ntf.lofi')} on={s.lofi} set={(lofi) => put({ lofi })} />}
      </>}
    </>
  );
}

function VoiceTab() {
  const s = settings.value;
  const [devs, setDevs] = useState<MediaDeviceInfo[]>([]);
  const [level, setLevel] = useState<number | null>(null);
  const [key, setKey] = useState<'' | 'pushToTalk' | 'muteKey'>('');
  const stop = useRef<(() => void) | null>(null);
  const list = () => void navigator.mediaDevices?.enumerateDevices().then(setDevs, () => undefined);
  useEffect(() => { list(); navigator.mediaDevices?.addEventListener('devicechange', list); return () => { navigator.mediaDevices?.removeEventListener('devicechange', list); stop.current?.(); }; }, []);
  const pick = (kind: MediaDeviceKind) => [{ v: '', label: t('voice.default') }, ...devs.filter((d) => d.kind === kind && d.deviceId && d.deviceId !== 'default' && d.deviceId !== 'communications').map((d, i) => ({ v: d.deviceId, label: d.label || `${t('voice.device')} ${i + 1}` }))];
  const change = (p: Partial<Settings>) => { put(p); setTimeout(() => void refreshDevices(), 50); };
  const test = async () => {
    if (stop.current) return stop.current();
    try {
      const m = await navigator.mediaDevices.getUserMedia({ audio: { deviceId: s.mic ? { ideal: s.mic } : undefined, noiseSuppression: s.noiseFilter && !s.deepFilter, echoCancellation: false, autoGainControl: s.autoGain } });
      list();
      const c = new AudioContext({ sampleRate: 48000 });
      const a = c.createAnalyser();
      const raw = c.createMediaStreamSource(m);
      const deep = s.deepFilter ? await import('../filter').then((x) => x.noiseFilter(c)).catch(() => null) : null;
      const src = deep ? raw.connect(deep) : raw;
      src.connect(a);
      const late = c.createDelay(1);
      late.delayTime.value = 0.35;
      src.connect(late).connect(c.destination);
      const buf = new Float32Array(new ArrayBuffer(a.fftSize * 4));
      const i = window.setInterval(() => { a.getFloatTimeDomainData(buf); setLevel(Math.min(1, Math.max(...buf.map(Math.abs)) * 1.6)); }, 60);
      stop.current = () => { clearInterval(i); m.getTracks().forEach((x) => x.stop()); deep?.destroy(); void c.close(); stop.current = null; setLevel(null); };
    } catch { toast(t('call.noMic'), 'bad'); }
  };
  useEffect(() => {
    if (!key) return;
    const take = (e: KeyboardEvent) => { e.preventDefault(); e.stopImmediatePropagation(); setKey(''); if (e.code !== 'Escape') put({ [key]: e.code }); };
    window.addEventListener('keydown', take, true);
    return () => window.removeEventListener('keydown', take, true);
  }, [key]);
  return (
    <>
      <div class="two">
        <Field label={t('voice.mic')}><Pick value={s.mic} set={(mic) => change({ mic })} options={pick('audioinput')} /></Field>
        <Field label={t('voice.speaker')}><Pick value={s.speaker} set={(speaker) => change({ speaker })} options={pick('audiooutput')} /></Field>
      </div>
      <Row title={t('voice.test')} hint={t('voice.testHint')}><Btn onClick={() => void test()} icon={level === null ? 'mic' : 'square'} disabled={!!call.value}>{t(level === null ? 'voice.start' : 'voice.stop')}</Btn></Row>
      <div class="meter" aria-hidden="true"><i style={{ width: (level ?? 0) * 100 + '%' }} /></div>
      <Row title={t('voice.noise')} hint={t('voice.noiseHint')}><Pick value={s.deepFilter ? 'deep' : s.noiseFilter ? 'soft' : 'off'} set={(v) => change({ deepFilter: v === 'deep', noiseFilter: v !== 'off' })} options={(['deep', 'soft', 'off'] as const).map((v) => ({ v, label: t(('voice.noise.' + v) as Key) }))} /></Row>
      <Row title={t('voice.echo')} on={s.echoFilter} set={(echoFilter) => change({ echoFilter })} />
      <Row title={t('voice.gain')} on={s.autoGain} set={(autoGain) => change({ autoGain })} />
      {!phone && (
        <>
          <h3>{t('voice.keys')}</h3>
          {(['pushToTalk', 'muteKey'] as const).map((k) => <Row key={k} title={t(k === 'muteKey' ? 'voice.muteKey' : 'voice.ptt')} hint={t(k === 'muteKey' ? 'voice.muteKeyHint' : 'voice.pttHint')}><Btn onClick={() => setKey(k)}>{key === k ? t('voice.press') : s[k] ? keyLabel(s[k]) : t('voice.pick')}</Btn>{s[k] && <Btn kind="ghost" onClick={() => put({ [k]: '' })}>{t('ui.remove')}</Btn>}</Row>)}
          {bootInfo.value?.keys && <Row title={t('voice.global')} hint={t('voice.globalHint')} on={s.globalKeys} set={(globalKeys) => put({ globalKeys })} />}
        </>
      )}
      <h3>{t('voice.video')}</h3>
      <Field label={t('voice.camera')}><Pick value={s.camera} set={(camera) => put({ camera })} options={pick('videoinput')} /></Field>
      <Row title={t('voice.auto')} hint={t('voice.autoHint')} on={s.autoPlayVoice} set={(autoPlayVoice) => put({ autoPlayVoice })} />
    </>
  );
}

function NetworkTab() {
  const s = settings.value;
  const o = tor.value;
  const r = reach.value;
  const [custom, setCustom] = useState(s.torCustom);
  const [addr, setAddr] = useState(s.publicAddr);
  const [port, setPort] = useState(String(s.port));
  return (
    <>
      <p class="page-text">{t('net.about')}</p>
      <h3>Tor</h3>
      <Row title={t('tor.use')} hint={!o.binaryFound ? t('tor.missing') : !s.tor ? t('tor.useHint') : o.bootstrapped ? t(o.published ? 'tor.ready' : 'tor.almost') : o.error || t('tor.starting', { p: o.progress })} on={s.tor} disabled={s.torOnly} set={(x) => put({ tor: x })} />
      {s.tor && !o.bootstrapped && o.running && <div class="meter"><i style={{ width: o.progress + '%' }} /></div>}
      {s.tor && (
        <>
          <Row title={t('tor.bridges')} hint={t('tor.bridgesHint')}><Pick value={s.torBridges} set={(torBridges) => put({ torBridges })} options={(ios ? ['auto', 'none', 'snowflake', 'custom'] : ['auto', 'none', 'snowflake', 'obfs4', 'meek', 'conjure', 'custom']).map((v) => ({ v, label: v === 'auto' || v === 'none' || v === 'custom' ? t(('tor.' + v) as Key) : v }))} /></Row>
          {s.torBridges === 'custom' && <Field label={t('tor.lines')}><Area class="input mono" rows={4} value={custom} set={setCustom} placeholder={ios ? 'webtunnel …' : 'obfs4 1.2.3.4:443 …'} onBlur={() => custom !== s.torCustom && put({ torCustom: custom })} /></Field>}
          <Row title={t('tor.keep')} hint={t('tor.keepHint')} on={s.torKeep} set={(torKeep) => put({ torKeep })} />
          {o.onionAddr && <Row title={t('tor.address')} hint={<span class="mono break">{o.onionAddr}</span>}><Btn onClick={() => void askOnion()}>{t('tor.new')}</Btn></Row>}
          <div class="btns"><Btn small icon="refresh" onClick={() => void attempt(api.restartTor(), why)}>{t('tor.restart')}</Btn>{o.transport && o.transport !== 'direct' && <span class="chip">{o.transport}</span>}</div>
        </>
      )}
      <h3>{t('link.net')}</h3>
      <Row title={t('net.use')} hint={t(s.torOnly ? 'net.hidden' : 'net.useHint')} on={s.direct && !s.torOnly} disabled={s.torOnly} set={(direct) => put({ direct, directAsked: true })} />
      {s.direct && !s.torOnly && (
        <>
          <Note kind={r.publicPort ? 'ok' : 'info'}>{r.publicPort ? t('net.open', { addr: `${r.publicIp}:${r.publicPort}` }) : r.probing ? t('net.checking') : t(r.cgnat ? 'net.cgnat' : 'net.closed')}</Note>
          <div class="two">
            <Field label={t('net.manual')} hint={t('net.manualHint')}><Input value={addr} set={setAddr} placeholder="203.0.113.7:7745" onBlur={() => addr !== s.publicAddr && put({ publicAddr: addr })} /></Field>
            <Field label={t('net.port')} hint={t('net.portHint')}><Input value={port} set={(x) => setPort(x.replace(/\D/g, '').slice(0, 5))} inputMode="numeric" onBlur={() => { const n = +port; if (n >= 1024 && n <= 65535) { if (n !== s.port) put({ port: n }); } else setPort(String(s.port)); }} /></Field>
          </div>
        </>
      )}
      <h3>{t('net.near')}</h3>
      <Row title={t('link.lan')} hint={t('net.lanHint')} on={s.lan} set={(x) => put({ lan: x })} />
      {s.lan && <Row title={t('net.lanAuto')} hint={t('net.autoHint')} on={s.lanAuto} set={(lanAuto) => put({ lanAuto })} />}
      <Row title={t('link.bt')} hint={t('net.btHint')} on={s.bluetooth} set={(bluetooth) => put({ bluetooth })} />
      {s.bluetooth && <Row title={t('net.btAuto')} hint={t('net.autoHint')} on={s.btAuto} set={(btAuto) => put({ btAuto })} />}
      {phone && <Awake />}
    </>
  );
}
/** Phones put apps to sleep to save battery, and with them the messages. */
function Awake() {
  const [ok, set] = useState(() => phone!.allowed('battery'));
  useEffect(() => { const look = () => set(phone!.allowed('battery')); window.addEventListener('focus', look); return () => window.removeEventListener('focus', look); }, []);
  if (ios) return <><h3>{t('phone.title')}</h3><Note kind="info">{t('phone.sleeps')}</Note></>;
  return <><h3>{t('phone.title')}</h3><Row title={t('phone.awake')} hint={t('phone.awakeHint')}>{ok ? <span class="tag-ok"><Icon n="check" size={15} />{t('phone.allowed')}</span> : <Btn small onClick={() => phone!.allow('battery')}>{t('phone.allow')}</Btn>}</Row></>;
}
async function askOnion() {
  if ((await confirmBox({ title: t('tor.newQ'), text: t('tor.newText'), ok: t('tor.new'), danger: true })) === null) return;
  const r = await attempt(api.newOnion(), why);
  if (r) { tor.value = r; toast(t('ui.saved'), 'ok'); }
}

function DataTab() {
  const s = settings.value;
  const [use, setUse] = useState<{ mine: number; cached: number; count: number } | null>(null);
  const load = () => void api.storage().then(setUse, () => undefined);
  useEffect(load, []);
  return (
    <>
      <h3>{t('data.backup')}</h3>
      <p class="page-text">{t('data.backupText')}</p>
      <div class="btns"><Btn kind="primary" icon="save" onClick={() => openModal((close) => <Export close={close} />)}>{t('data.export')}</Btn><Btn icon="undo" onClick={askRestore}>{t('data.import')}</Btn></div>
      <h3>{t('data.files')}</h3>
      {use && <dl class="facts"><div><dt>{t('data.mine')}</dt><dd>{bytes(use.mine)}</dd></div><div><dt>{t('data.cached')}</dt><dd>{bytes(use.cached)}</dd></div><div><dt>{t('data.count')}</dt><dd>{use.count}</dd></div></dl>}
      <Row title={t('data.clear')} hint={t('data.clearHint')}><Btn icon="trash" disabled={!use?.cached} onClick={() => void attempt(api.clearCache(), why).then((n) => { if (n !== undefined) { toast(t('data.cleared', { n: bytes(n) }), 'ok'); load(); } })}>{t('data.clearGo')}</Btn></Row>
      <Row title={t('data.auto')} hint={t('data.autoHint')}><Pick value={s.autoDownload} set={(autoDownload) => put({ autoDownload })} options={[...new Set([0, 2, 8, 25, 100, s.autoDownload])].sort((a, b) => a - b).map((n) => ({ v: n, label: n ? `${n} MB` : t('ui.never') }))} /></Row>
      <Row title={t('data.folder')} hint={<span class="mono break">{bootInfo.value?.dataDir}</span>}><Btn icon="copy" onClick={() => void copyText(bootInfo.peek()?.dataDir ?? '')}>{t('ui.copy')}</Btn></Row>
    </>
  );
}
function Export({ close }: { close: () => void }) {
  const [a, setA] = useState('');
  const [b, setB] = useState('');
  const [files, setFiles] = useState(true);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const ok = async () => {
    if (a !== b) return setErr(t('sec.different'));
    setBusy(true);
    try {
      const path = await api.exportBackup(a, files);
      if (path) toast(t('file.saved', { path }), 'ok');
      close();
    } catch (e) { setErr(why(e)); setBusy(false); }
  };
  return (
    <Dialog title={t('data.export')} sub={t('data.exportText')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit" busy={busy} disabled={a.length < 6 || !b}>{t('ui.save')}</Btn></>}>
      <Field label={t('data.password')} hint={t('sec.passwordRule')}><Pass value={a} set={setA} /></Field>
      <Field label={t('sec.repeat')} error={err}><Pass value={b} set={(x) => { setB(x); setErr(''); }} /></Field>
      <Row title={t('data.withFiles')} on={files} set={setFiles} />
    </Dialog>
  );
}
export function askRestore() {
  const Box = ({ close }: { close: () => void }) => {
    const [v, set] = useState('');
    const [err, setErr] = useState('');
    const [busy, setBusy] = useState(false);
    const ok = async () => {
      setBusy(true);
      setErr('');
      try {
        if (await change(() => api.importBackup(v))) { close(); toast(t('data.restored'), 'ok'); } else setBusy(false);
      } catch (e) { setErr(why(e)); setBusy(false); }
    };
    return (
      <Dialog title={t('data.import')} sub={t('data.importText')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind={online.value ? 'danger' : 'primary'} type="submit" busy={busy} disabled={!v}>{t('data.choose')}</Btn></>}>
        {online.value && <Note kind="warn">{t('data.importWarn')}</Note>}
        <Field label={t('data.password')} error={err}><Pass value={v} set={(x) => { set(x); setErr(''); }} /></Field>
      </Dialog>
    );
  };
  openModal((close) => <Box close={close} />);
}

const KeysTab = () => (
  <div class="keys">{shortcuts.map((g) => <section key={g.name}><h3>{t(g.name)}</h3>{g.keys.map((k) => <div key={k.text}><span>{t(k.text)}</span><span>{k.keys.split(' ').map((x) => <kbd key={x}>{x}</kbd>)}</span></div>)}</section>)}</div>
);

function AboutTab() {
  const b = bootInfo.value;
  return (
    <div class="about">
      <img src="./logos/vholta-buddy.png" alt="" width={88} height={88} />
      <h3>Vholta {b?.version}</h3>
      <p>{t('about.text')}</p>
      <ul>{(['about.p2p', 'about.crypto', 'about.tor', 'about.mesh'] as Key[]).map((k) => <li key={k}><Icon n="check" size={16} />{t(k)}</li>)}</ul>
      <p class="dimmed">{t('about.credits')}</p>
      <Versions />
    </div>
  );
}
