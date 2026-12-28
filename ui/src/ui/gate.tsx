import { useEffect, useRef, useState } from 'preact/hooks';
import { generateRandomAvatar } from '../avatar';
import { api } from '../api';
import { lang, languages, t, why, type Lang } from '../i18n';
import { Icon } from '../icons';
import { ios, phone } from '../phone';
import { bootInfo, change, changeSettings, fatal, profile, settings, vault } from '../store';
import type { Look, OldCopy } from '../types';
import { Btn, Check, Field, Input, Note, Pass, attempt, cx, toast } from './kit';
import { IconPick } from './places';
import { ColorChoices, LookCards, askRestore } from './settings';
import { BareBar } from './shell';
import { Foreign, LinkThis } from './trust';

const focusFirst = (el: HTMLElement | null) => el?.querySelector<HTMLElement>('[data-autofocus]')?.focus();
const Frame = ({ children, wide }: { children: preact.ComponentChildren; wide?: boolean }) => (
  <div class="shell gate" ref={focusFirst}><BareBar /><div class="gate-body"><div class={cx('gate-card', wide && 'wide')}>{children}</div></div></div>
);
const Langs = () => (
  <div class="langs" role="radiogroup" aria-label={t('look.lang')}>{languages.map((l) => <button type="button" key={l.id} role="radio" aria-checked={lang.value === l.id} class={cx(lang.value === l.id && 'on')} onClick={() => void changeSettings({ language: l.id as Lang })}>{l.name}</button>)}</div>
);
const Mark = () => <img class="gate-mark" src="./logos/vholta-buddy.png" alt="" width={84} height={84} draggable={false} />;

export function Gate() {
  if (fatal.value) return <Frame><Mark /><h1>{t('gate.broken')}</h1><p>{why(fatal.value)}</p><Btn kind="ghost" onClick={() => void api.quit()}>{t('set.quit')}</Btn></Frame>;
  if (vault.value.foreign) return <Frame><Mark /><Foreign /></Frame>;
  if (vault.value.new) return <Welcome />;
  return <Locked />;
}

function Welcome() {
  const old = bootInfo.value?.old;
  const [step, setStep] = useState<'start' | 'link' | 'you' | 'look'>('start');
  const [from, setFrom] = useState<OldCopy | null>(null);
  const [name, setName] = useState('');
  const [avatar, setAvatar] = useState('');
  const [pass, setPass] = useState('');
  const [again, setAgain] = useState('');
  const [lock, setLock] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const begin = (o: OldCopy | null) => {
    setFrom(o);
    setName(o?.name ?? '');
    setAvatar(o?.avatar || generateRandomAvatar(128));
    if (o) {
      const style = ({ industrial: 'retro', modern: 'modern', irc: 'irc', retro: 'retro' } as Record<string, Look>)[o.look.uiStyle ?? ''];
      void changeSettings({
        ...(!phone && style ? { style } : {}), ...(o.look.theme ? { theme: o.look.theme } : {}), ...(o.look.themeAppearance ? { appearance: o.look.themeAppearance } : {}),
        ...(o.look.language ? { language: o.look.language } : {}), ...(o.look.appIcon ? { appIcon: o.look.appIcon } : {}),
      });
    }
    setStep('you');
  };
  const create = async () => {
    setBusy(true);
    setErr('');
    try {
      await change(() => api.create({ name: name.trim(), avatar, color: from?.color ?? '', bio: from?.bio ?? '', password: lock ? pass : '', old: from?.dir ?? '' }));
    } catch (e) {
      setErr(why(e));
      setBusy(false);
      setStep('you');
    }
  };
  if (step === 'start') {
    return (
      <Frame>
        <Mark />
        <h1>{t('gate.hello')}</h1>
        <p>{t('gate.helloText')}</p>
        {old && <button type="button" class="first-row" onClick={() => begin(old)}>{old.avatar ? <img class="gate-old" src={old.avatar} alt="" /> : <Icon n="undo" size={24} />}<span><b>{t('gate.old', { name: old.name || '…' })}</b><small>{old.friends?.length ? t('gate.oldText', { n: old.friends.length }) : t('gate.oldAlone')}</small></span><Icon n="chevRight" size={18} /></button>}
        <Btn kind="primary" wide onClick={() => begin(null)}>{t('gate.new')}</Btn>
        <Btn wide icon="link" onClick={() => setStep('link')}>{t('gate.link')}</Btn>
        <Btn kind="ghost" wide icon="undo" onClick={askRestore}>{t('gate.restore')}</Btn>
        <Langs />
      </Frame>
    );
  }
  if (step === 'link') return <Frame key="link"><LinkThis back={() => setStep('start')} /></Frame>;
  if (step === 'you') {
    const bad = !name.trim() || (lock && (pass.length < 6 || pass !== again));
    return (
      <Frame key="you">
        <h1>{t('gate.you')}</h1>
        <p>{t('gate.youText')}</p>
        <form onSubmit={(e) => { e.preventDefault(); if (!bad) setStep('look'); }}>
          <div class="gate-face"><IconPick value={avatar} set={setAvatar} name={name || '?'} round /><Btn small icon="dice" onClick={() => setAvatar(generateRandomAvatar(128))}>{t('pic.random')}</Btn></div>
          <Field label={t('me.name')}><Input value={name} set={setName} maxLength={32} data-autofocus placeholder={t('gate.nameEx')} /></Field>
          <Check on={lock} set={setLock}><b>{t('gate.lock')}</b><small>{t('gate.lockText')}</small></Check>
          {lock && <><Field label={t('sec.newPassword')} hint={t('sec.passwordRule')}><Pass value={pass} set={setPass} /></Field><Field label={t('sec.repeat')} error={again && pass !== again ? t('sec.different') : ''}><Pass value={again} set={setAgain} /></Field><Note kind="warn">{t('gate.forget')}</Note></>}
          {err && <Note kind="bad">{err}</Note>}
          <div class="gate-foot"><Btn kind="ghost" onClick={() => setStep('start')}>{t('ui.back')}</Btn><Btn kind="primary" type="submit" disabled={bad}>{t('ui.next')}</Btn></div>
        </form>
      </Frame>
    );
  }
  return (
    <Frame wide>
      {phone ? <>
        <h1>{t('look.color')}</h1>
        <ColorChoices />
      </> : <>
        <h1>{t('gate.look')}</h1>
        <p>{t('gate.lookText')}</p>
        <LookCards value={settings.value.style} set={(style) => void changeSettings({ style })} />
      </>}
      <div class="gate-foot"><Btn kind="ghost" disabled={busy} onClick={() => setStep('you')}>{t('ui.back')}</Btn><Btn kind="primary" busy={busy} onClick={() => void create()}>{t('gate.go')}</Btn></div>
    </Frame>
  );
}

function Locked() {
  const v = vault.value;
  const [pin, setPin] = useState(!!v.pin && !v.pinDead);
  const [text, set] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const box = useRef<HTMLInputElement>(null);
  const usePin = pin && !!vault.value.pin && !vault.value.pinDead;
  const biometric = v.biometric && v.biometry ? t('lock.biometric', { method: v.biometry }) : '';
  const go = async (x?: string) => {
    if (x === '' || busy) return;
    setBusy(true);
    setErr('');
    try {
      await change(() => x === undefined ? api.unlockBiometric() : api.unlock(x, usePin));
    } catch (e) {
      setErr(why(e));
      set('');
      const b = await attempt(api.boot(), why); // it may be the last try with the PIN
      if (b) vault.value = b.vault;
    }
    setBusy(false);
    if (!ios) box.current?.focus();
  };
  useEffect(() => { if (!ios) box.current?.focus(); }, [usePin]);
  const press = (d: string) => {
    if (busy) return;
    const next = d === '<' ? text.slice(0, -1) : (text + d).slice(0, 8);
    set(next);
    setErr('');
    if (d !== '<' && next.length === v.pin) void go(next);
  };
  return (
    <Frame>
      {!ios && <><Mark /><h1>{t('lock.title')}</h1></>}
      {biometric && !(ios && usePin) && <Btn wide busy={busy} onClick={() => void go()}>{biometric}</Btn>}
      {!ios && <p>{t(usePin ? 'lock.pin' : 'lock.password')}</p>}
      {v.pinDead && <Note kind="warn">{t('lock.pinDead')}</Note>}
      {usePin ? (
        <div class="pinpad">
          <input ref={box} class="pin-hide" type="password" inputMode="numeric" aria-label={t('sec.pin')} value={text} onInput={(e) => { const x = e.currentTarget.value.replace(/\D/g, '').slice(0, 8); set(x); setErr(''); if (x.length === v.pin) void go(x); }} onKeyDown={(e) => e.key === 'Enter' && void go(text)} />
          <div class={cx('pin-dots', err && 'bad')} aria-hidden="true">{Array.from({ length: Math.max(v.pin, text.length) }, (_, i) => <i key={i} class={cx(i < text.length && 'on')} />)}</div>
          <div class="pin-keys">
            {['1', '2', '3', '4', '5', '6', '7', '8', '9'].map((d) => (
              <button type="button" key={d} disabled={busy} onClick={() => press(d)}>{d}</button>
            ))}
            {ios && biometric ? (
              <button type="button" class="pin-biometric" disabled={busy} aria-label={biometric} onClick={() => void go()}>
                <Icon n={v.biometry === 'Touch ID' ? 'fingerprint' : 'face'} size={30} />
              </button>
            ) : <span />}
            <button type="button" disabled={busy} onClick={() => press('0')}>0</button>
            <button type="button" disabled={busy} aria-label={t('ui.delete')} onClick={() => press('<')}><Icon n="back" size={20} /></button>
          </div>
          <p class="field-err" role="alert">{err}</p>
          <Btn kind="ghost" onClick={() => { setPin(false); set(''); setErr(''); }}>{t('lock.usePassword')}</Btn>
        </div>
      ) : (
        <form onSubmit={(e) => { e.preventDefault(); void go(text); }}>
          <Field error={err}><Pass value={text} set={(x) => { set(x); setErr(''); }} data-autofocus aria-label={t('sec.password')} /></Field>
          <Btn kind="primary" wide type="submit" busy={busy} disabled={!text}>{t('lock.open')}</Btn>
          {!!v.pin && !v.pinDead && <Btn kind="ghost" wide onClick={() => { setPin(true); set(''); setErr(''); }}>{t('lock.usePin')}</Btn>}
        </form>
      )}
      <button type="button" class="linkish" onClick={askRestore}>{t('gate.restore')}</button>
    </Frame>
  );
}

/** A copy without a name: it is asked before going in. */
export function NeedName() {
  const [name, setName] = useState('');
  const ok = async () => {
    if (await attempt(api.setProfile({ ...profile.peek(), name: name.trim() }).then(() => true), why)) { profile.value = { ...profile.peek(), name: name.trim() }; toast(t('ui.saved'), 'ok'); }
  };
  return <Frame><Mark /><h1>{t('gate.you')}</h1><p>{t('gate.youText')}</p><form onSubmit={(e) => { e.preventDefault(); void ok(); }}><Field label={t('me.name')}><Input value={name} set={setName} maxLength={32} data-autofocus /></Field><Btn kind="primary" wide type="submit" disabled={!name.trim()}>{t('ui.next')}</Btn></form></Frame>;
}
