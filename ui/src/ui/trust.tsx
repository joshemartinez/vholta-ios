import { signal } from '@preact/signals';
import { useEffect, useState } from 'preact/hooks';
import { api } from '../api';
import { ios } from '../phone';
import { ago, bytes, lang, num, shortDate, t, why } from '../i18n';
import { Icon, type IconName } from '../icons';
import { allSpaces, bootInfo, change, changeSettings, devices, friendOf, has, me, nameOf, net, nodes, on, online, settings, vault, versions } from '../store';
import { P, type Device, type Program, type Version } from '../types';
import { QR, scan } from './scan';
import { Area, Btn, Dialog, Empty, Field, Input, Note, Row, Spinner, SpaceIcon, attempt, confirmBox, copyText, cx, openModal, spaceName, toast } from './kit';

// Being sure: of who the others are, of our own devices, and of the program itself.

/** Long numbers in groups that can be read aloud. */
const Digits = ({ text, size }: { text: string; size: number }) => <div class="digits" data-size={size}>{(text.replace(/\s/g, '').match(new RegExp(`.{1,${size}}`, 'g')) ?? []).map((x, i) => <span key={i}>{x}</span>)}</div>;
export const SureMark = ({ id }: { id: string }) => (friendOf(id)?.sure ? <span class="sure" data-tip={t('sure.mark')} role="img" aria-label={t('sure.mark')}><Icon n="shieldOk" size={14} /></span> : null);

// Friends

export function openSafety(id: string) { openModal((close) => <Safety id={id} close={close} />); }
function Safety({ id, close }: { id: string; close: () => void }) {
  const [v, set] = useState<{ digits: string; code: string } | null>(null);
  const [err, setErr] = useState('');
  const f = friendOf(id);
  const name = nameOf(id);
  useEffect(() => { void api.safety(id).then(set, (e) => setErr(why(e))); }, []);
  const read = async () => {
    setErr('');
    const code = await scan(t('sure.scanText', { name }), (x) => x.startsWith('vholta:v.'));
    if (!code) return;
    try {
      const who = await api.checkSafety(code);
      if (who !== id) setErr(t('sure.other', { name: nameOf(who) }));
    } catch (e) { setErr(why(e)); }
  };
  return (
    <Dialog title={t('sure.title', { name })} sub={t('sure.text')} size="s" onClose={close} foot={
      f?.sure
        ? <><Btn kind="ghost" onClick={() => void attempt(api.setSure(id, false), why)}>{t('sure.undo')}</Btn><Btn kind="primary" onClick={close}>{t('ui.close')}</Btn></>
        : <><Btn icon="photo" onClick={() => void read()}>{t('sure.scan')}</Btn><Btn kind="primary" icon="check" disabled={!v} onClick={() => void attempt(api.setSure(id, true), why)}>{t('sure.same')}</Btn></>
    }>
      {f?.sure ? <Note kind="ok"><b>{t('sure.done', { name })}</b><br />{t('sure.when', { d: shortDate(f.sure) })}</Note> : err && <Note kind="bad">{err}</Note>}
      {v ? <><Digits text={v.digits} size={5} /><QR text={v.code} /></> : <div class="wait-line"><Spinner /></div>}
    </Dialog>
  );
}

// Devices of this account

const deviceIcon = (p: string): IconName => (p === 'android' || p === 'ios' ? 'mobile' : 'screen');
export function DevicesTab() {
  const here = (d: Device) => d.online || net.value.links.some((l) => l.user === me.value && l.device === d.id);
  const list = [...devices.value].sort((a, b) => Number(!!b.this) - Number(!!a.this) || b.added - a.added);
  const mine: Device = { id: '', name: bootInfo.value?.device ?? '', platform: bootInfo.value?.platform ?? '', added: 0, this: true, online: true };
  const rename = async (d: Device) => {
    const name = await confirmBox({ title: t('dev.name'), ok: t('ui.save'), field: { label: t('dev.name'), placeholder: d.name } });
    if (!name?.trim()) return;
    await changeSettings({ deviceName: name.trim() });
    if (bootInfo.peek()) bootInfo.value = { ...bootInfo.peek()!, device: name.trim() };
    if (d.id) await attempt(api.renameDevice(d.id, name.trim()), why);
  };
  const remove = async (d: Device) => {
    if ((await confirmBox({ title: t('dev.removeQ', { name: d.name }), text: t('dev.removeText'), ok: t('dev.remove'), danger: true })) !== null) await attempt(api.removeDevice(d.id), why);
  };
  return (
    <>
      <p class="page-text">{t('dev.about')}</p>
      <div class="btns"><Btn kind="primary" icon="plus" onClick={openPair}>{t('dev.link')}</Btn></div>
      <div class="lines">{(list.length ? list : [mine]).map((d) => (
        <div class="line" key={d.id}>
          <Icon n={deviceIcon(d.platform)} size={22} />
          <b>{d.name}<small>{d.this ? t('dev.this') : here(d) ? t('dev.online') : d.seen ? t('me.seen', { t: ago(d.seen) }) : t('dev.unseen')}</small></b>
          {d.this ? <Btn small onClick={() => void rename(d)}>{t('dev.rename')}</Btn> : <Btn small kind="danger" onClick={() => void remove(d)}>{t('dev.remove')}</Btn>}
        </div>
      ))}</div>
    </>
  );
}

type Ask = { state: 'ask' | 'failed'; name?: string; platform?: string; digits?: string };
const ask = signal<Ask | null>(null);
on('pair', (d: Ask) => void (ask.value = d));
function openPair() { openModal((close) => <Pair close={close} />); }
function Pair({ close }: { close: () => void }) {
  const [code, set] = useState('');
  const [busy, setBusy] = useState(false);
  const begin = () => { ask.value = null; set(''); void attempt(api.pairStart(), why).then((c) => c && set(c)); };
  useEffect(() => { begin(); return () => { if (ask.peek()?.state !== 'failed') void api.pairStop(); ask.value = null; }; }, []);
  const a = ask.value;
  const answer = async (yes: boolean) => {
    setBusy(true);
    const ok = await attempt(api.pairAnswer(yes).then(() => true), why);
    if (ok && yes) toast(t('dev.linked', { name: a?.name ?? '' }), 'ok');
    close();
  };
  if (a?.state === 'ask') {
    return (
      <Dialog title={t('dev.askTitle', { name: a.name ?? '' })} sub={t('dev.askText')} size="s" onClose={() => void answer(false)} foot={<><Btn kind="danger" disabled={busy} onClick={() => void answer(false)}>{t('dev.no')}</Btn><Btn kind="primary" busy={busy} onClick={() => void answer(true)}>{t('dev.yes')}</Btn></>}>
        <Digits text={a.digits ?? ''} size={3} />
      </Dialog>
    );
  }
  return (
    <Dialog title={t('dev.link')} sub={t('dev.linkText')} size="s" onClose={close}>
      {a?.state === 'failed' ? <><Note kind="bad">{t('dev.failed')}</Note><Btn wide icon="refresh" onClick={begin}>{t('dev.again')}</Btn></> : (
        <>
          <QR text={code} />
          <div class="code-line"><code>{code || '…'}</code><Btn kind="primary" icon="copy" disabled={!code} onClick={() => void copyText(code)}>{t('ui.copy')}</Btn></div>
          <Note kind="warn">{t('dev.secret')}</Note>
          <p class="wait-line"><Spinner size={16} />{t('dev.waiting')}</p>
        </>
      )}
    </Dialog>
  );
}

const digits = signal('');
on('pair.digits', (d: string) => void (digits.value = d));
/** The other side of it: this device has no account yet. */
export function LinkThis({ back }: { back: () => void }) {
  const [code, set] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  useEffect(() => () => void api.linkCancel(), []);
  const go = async (x: string) => {
    if (!x.trim() || busy) return;
    digits.value = '';
    setBusy(true);
    setErr('');
    try {
      await change(() => api.linkDevice(x));
    } catch (e) { setErr(why(e)); }
    setBusy(false);
  };
  const read = async () => {
    const x = await scan(t('gate.linkText'), (c) => c.startsWith('vholta:d.'));
    if (x) { set(x); void go(x); }
  };
  if (busy) {
    return (
      <>
        <h1>{t('gate.link')}</h1>
        {digits.value ? <><p>{t('gate.digits')}</p><Digits text={digits.value} size={3} /></> : <p class="wait-line"><Spinner size={18} />{t('gate.linking')}</p>}
        <Btn kind="ghost" wide onClick={() => void api.linkCancel()}>{t('ui.cancel')}</Btn>
      </>
    );
  }
  return (
    <>
      <h1>{t('gate.link')}</h1>
      <p>{t('gate.linkText')}</p>
      <form onSubmit={(e) => { e.preventDefault(); void go(code); }}>
        <Btn icon="photo" wide onClick={() => void read()}>{t('scan.do')}</Btn>
        <Field label={t('gate.linkCode')} error={err}><Area value={code} set={(x) => { set(x); setErr(''); }} code rows={3} class="input mono" placeholder="vholta:d.…" spellcheck={false} /></Field>
        <div class="gate-foot"><Btn kind="ghost" onClick={back}>{t('ui.back')}</Btn><Btn kind="primary" type="submit" disabled={!code.trim()}>{t('gate.linkGo')}</Btn></div>
      </form>
    </>
  );
}

// Nodes of our own

on('node.added', (d: { name: string }) => toast(t('node.added', { name: d.name }), 'ok'));
on('node.failed', (d: { why: string }) => toast(t(d.why === 'taken' ? 'node.taken' : 'node.unreachable'), 'bad'));
function askNode() {
  const Box = ({ close }: { close: () => void }) => {
    const [v, set] = useState('');
    const [err, setErr] = useState('');
    const ok = async () => {
      try { await api.addNode(v); toast(t('node.adding')); close(); } catch (e) { setErr(why(e)); }
    };
    return <Dialog title={t('node.add')} sub={t('node.how')} size="s" onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit" disabled={!v.trim()}>{t('ui.add')}</Btn></>}><Field label={t('node.code')} error={err}><Area value={v} set={(x) => { set(x); setErr(''); }} code rows={4} class="input mono" placeholder="vholta:n.…" spellcheck={false} /></Field></Dialog>;
  };
  openModal((close) => <Box close={close} />);
}
export function NodeTab() {
  const list = nodes.value;
  const places = allSpaces().filter((s) => !s.joining && (s.kind === 'group' || (s.kind === 'community' && has(s.perms, P.space))));
  const remove = async (id: string, name: string) => {
    if ((await confirmBox({ title: t('node.removeQ', { name }), text: t('node.removeText'), ok: t('dev.remove'), danger: true })) !== null) await attempt(api.removeNode(id), why);
  };
  return (
    <>
      <p class="page-text">{t('node.about')}</p>
      {!list.length && <Empty icon="router" title={t('node.none')} text={t('node.noneText')} />}
      <div class={cx('btns', !list.length && 'middle')}><Btn kind="primary" icon="plus" onClick={askNode}>{t('node.add')}</Btn></div>
      {list.map((n) => (
        <section key={n.id} class="node">
          <div class="line"><Icon n="router" size={22} /><b>{n.name}<small>{n.info ? t('node.keeps', { m: num(n.info.mail), f: num(n.info.files), b: bytes(n.info.bytes) }) : t(n.online ? 'dev.online' : 'node.off')}</small></b><span class={cx('chip', n.online && 'on')}>{t(n.online ? 'dev.online' : 'node.off')}</span><Btn small kind="danger" onClick={() => void remove(n.id, n.name)}>{t('dev.remove')}</Btn></div>
          {places.length > 0 && <><h3>{t('node.spaces')}</h3><p class="page-text">{t('node.spacesText')}</p>{places.map((s) => <Row key={s.id} title={<span class="row-place"><SpaceIcon id={s.id} size={24} />{spaceName(s)}</span>} on={!!s.nodes?.includes(n.id)} set={(x) => void attempt(api.useNode(s.id, n.id, x), why)} />)}</>}
        </section>
      ))}
    </>
  );
}

// The recovery code

export function openRescue() { openModal((close) => <Rescue close={close} />); }
function Rescue({ close }: { close: () => void }) {
  const [code, set] = useState('');
  useEffect(() => { void attempt(api.rescue(), why).then((c) => c && set(c)); }, []);
  const noted = async () => {
    const v = await attempt(api.rescueNoted(), why);
    if (v) vault.value = v;
    close();
  };
  return (
    <Dialog title={t('sec.rescue')} sub={t('sec.rescueText')} size="s" onClose={close} foot={<><Btn icon="copy" disabled={!code} onClick={() => void copyText(code)}>{t('ui.copy')}</Btn><Btn kind="primary" icon="check" disabled={!code} onClick={() => void noted()}>{t('sec.rescueNoted')}</Btn></>}>
      <Digits text={code.replace(/[^0-9A-Z]/gi, '')} size={4} />
    </Dialog>
  );
}
/** Whether the person still has to write the code down. */
export const rescuePending = () => !vault.value.password && !vault.value.noted && !!vault.value.guard && vault.value.guard !== 'none';

/** A folder brought from another computer. */
export function Foreign() {
  const [code, set] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const go = async () => {
    setBusy(true);
    try { await change(() => api.openRescue(code)); } catch (e) { setErr(why(e)); }
    setBusy(false);
  };
  const over = async () => {
    if ((await confirmBox({ title: t('sec.wipeQ'), text: t('sec.wipeSure'), ok: t('sec.wipeGo'), danger: true })) !== null) await attempt(change(() => api.wipe('')), why);
  };
  return (
    <>
      <h1>{t('gate.foreign')}</h1>
      <p>{t('gate.foreignText')}</p>
      <form onSubmit={(e) => { e.preventDefault(); void go(); }}>
        <Field label={t('sec.rescue')} error={err}><Input value={code} set={(x) => { set(x.toUpperCase()); setErr(''); }} class="input mono" placeholder="XXXX-XXXX-XXXX-XXXX-XXXX-XXXX" data-autofocus maxLength={40} /></Field>
        <Note>{t('gate.foreignNote')}</Note>
        <Btn kind="primary" wide type="submit" busy={busy} disabled={code.replace(/[^0-9A-Z]/gi, '').length < 24}>{t('lock.open')}</Btn>
      </form>
      <button type="button" class="linkish" onClick={() => void over()}>{t('gate.over')}</button>
    </>
  );
}

// How to be reached: asked once

on('wiped', () => toast(t('dev.gone'), 'bad'));
let askedNow = false;
/** Nobody outside hears from us until this is answered. */
export function askWays(): void {
  if (askedNow || !online.peek() || settings.peek().directAsked) return;
  askedNow = true;
  const Box = ({ close }: { close: () => void }) => {
    const [direct, set] = useState(false);
    const option = (v: boolean, icon: IconName, title: string, text: string) => (
      <button type="button" role="radio" aria-checked={direct === v} class={cx('kind', direct === v && 'on')} onClick={() => set(v)}><Icon n={icon} size={24} /><span><b>{title}</b><small>{text}</small></span></button>
    );
    return (
      <Dialog title={t('net.askTitle')} sub={t('net.askText')} onClose={close} foot={<Btn kind="primary" onClick={() => { void changeSettings({ direct, directAsked: true }); close(); }}>{t('ui.save')}</Btn>}>
        <div class="kinds" role="radiogroup" aria-label={t('net.askTitle')}>{option(false, 'shieldOk', t('net.askTor'), t('net.askTorText'))}{option(true, 'zap', t('net.askDirect'), t('net.askDirectText'))}</div>
      </Dialog>
    );
  };
  openModal((close) => <Box close={close} />);
}

// The program

export const nextVersion = (): Version | undefined => versions.value.find((v) => v.fits);
export async function installVersion(v: Version): Promise<void> {
  const notes = v.notes?.[lang.peek()] ?? v.notes?.en;
  if ((await confirmBox({ title: t('ver.installQ', { v: v.version }), text: <>{notes && <>{notes}<br /><br /></>}{t('ver.installText')}</>, ok: t('ver.install') })) !== null) await attempt(api.installVersion(v.version), why);
}
let told = '';
on('versions', () => {
  const v = nextVersion();
  if (v && v.version !== told) {
    told = v.version;
    toast(t('ver.new', { v: v.version }), 'info', () => void installVersion(v));
  }
});
const systems: Record<string, string> = { 'windows-amd64': 'Windows', 'linux-amd64': 'Linux', android: 'Android', ios: 'iPhone' };
export function Versions() {
  const [p, set] = useState<Program | null>(null);
  const [busy, setBusy] = useState(false);
  const now = bootInfo.value?.version;
  const check = async () => {
    setBusy(true);
    set((await attempt(api.checkProgram(), why)) ?? null);
    setBusy(false);
  };
  if (ios) return <><h3>{t('ver.title')}</h3><p class="page-text">Vholta {now}. {t('ver.ios')}</p></>;
  return (
    <>
      <h3>{t('ver.title')}</h3>
      <p class="page-text">{t('ver.text')}</p>
      <div class="btns"><Btn icon="shieldOk" busy={busy} onClick={() => void check()}>{t('ver.check')}</Btn><Btn icon="folder" onClick={() => void attempt(api.importVersion(), why).then((v) => v && toast(t('ver.added', { v: v.version }), 'ok'))}>{t('ver.file')}</Btn></div>
      {p && <Note kind={p.signed ? 'ok' : p.error === 'system' ? 'info' : 'bad'}>{p.signed ? t('ver.good', { v: p.version ?? '', d: p.date ?? '' }) : t(p.error === 'system' ? 'ver.system' : 'ver.bad')}<br /><small>{t('ver.hash')}</small><br /><code class="mono break">{p.sha256}</code></Note>}
      <div class="lines">{versions.value.map((v) => <div class="line" key={v.version + v.platform}><Icon n="download" size={20} /><b>Vholta {v.version} · {systems[v.platform] ?? v.platform}<small>{v.date} · {bytes(v.size)}</small></b>{v.fits ? <Btn small kind="primary" onClick={() => void installVersion(v)}>{t('ver.install')}</Btn> : <span class="dimmed">{t(v.version === now && v.platform === bootInfo.value?.platform ? 'ver.now' : 'ver.pass')}</span>}</div>)}</div>
      <Row title={t('ver.share')} hint={t('ver.shareText')} on={settings.value.updates} set={(updates) => void changeSettings({ updates })} />
    </>
  );
}
