import { signal } from '@preact/signals';
import { ios, phone } from '../phone';
import type { ComponentChildren, JSX, RefObject } from 'preact';
import { createPortal } from 'preact/compat';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { getDeterministicAvatar } from '../avatar';
import { t, type Key } from '../i18n';
import { Icon, type IconName } from '../icons';
import { settings, spaceOf, userOf } from '../store';
import { look } from '../theme';
import type { Space } from '../types';

export const cx = (...a: (string | false | null | undefined)[]) => a.filter(Boolean).join(' ');
export const copyText = (s: string, done: Key = 'ui.copied') => navigator.clipboard.writeText(s).then(() => toast(t(done), 'ok'), () => toast(t('ui.copyFailed'), 'bad'));

// Buttons

type BtnKind = 'primary' | 'plain' | 'danger' | 'ghost' | 'ok' | 'link';
export function Btn({ kind = 'plain', icon, busy, small, wide, children, class: cls, disabled, ...rest }: {
  kind?: BtnKind; icon?: IconName; busy?: boolean; small?: boolean; wide?: boolean; children?: ComponentChildren;
} & Omit<JSX.IntrinsicElements['button'], 'icon'>) {
  return (
    <button type="button" class={cx('btn', kind, small && 'small', wide && 'wide', busy && 'busy', cls as string)} disabled={(disabled as boolean) || busy} {...rest}>
      {busy ? <Icon n="load" size={16} class="spin" /> : icon && <Icon n={icon} size={16} />}
      {children && <span>{children}</span>}
    </button>
  );
}

export function IconBtn({ n, label, active, danger, size = 20, badge, side, class: cls, ...rest }: {
  n: IconName; label: string; active?: boolean; danger?: boolean; size?: number; badge?: number; side?: 'top' | 'bottom' | 'left' | 'right';
} & Omit<JSX.IntrinsicElements['button'], 'size' | 'label'>) {
  return (
    <button type="button" class={cx('ibtn', active && 'on', danger && 'danger', cls as string)} aria-label={label} aria-pressed={active} data-tip={label} data-side={side} {...rest}>
      <Icon n={n} size={size} />
      {!!badge && <Badge n={badge} />}
    </button>
  );
}

export const Badge = ({ n }: { n: number }) => <b class="badge">{n > 99 ? '99+' : n}</b>;
export const Spinner = ({ size = 20 }: { size?: number }) => <Icon n="load" size={size} class="spin" />;

// Tooltips: anything with data-tip

const tip = signal<{ text: string; r: DOMRect; side: string } | null>(null);
let tipTimer = 0;
document.addEventListener('pointerover', (e) => {
  if (e.pointerType === 'touch') return; // a finger covers what it points at
  const el = (e.target as Element).closest?.('[data-tip]') as HTMLElement | null;
  clearTimeout(tipTimer);
  if (!el || !el.dataset.tip) {
    tip.value = null;
    return;
  }
  const show = () => el.isConnected && (tip.value = { text: el.dataset.tip!, r: el.getBoundingClientRect(), side: el.dataset.side ?? 'top' });
  if (tip.peek()) show();
  else tipTimer = window.setTimeout(show, 380);
});
for (const ev of ['pointerdown', 'wheel', 'keydown'] as const) {
  document.addEventListener(ev, () => {
    clearTimeout(tipTimer);
    tip.value = null;
  }, { passive: true });
}

function Tip() {
  const v = tip.value;
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (v && ref.current) place(ref.current, v.r, v.side as Side, 'center', 7);
  }, [v]);
  return v && <div class="tip" ref={ref} role="tooltip">{v.text}</div>;
}

type Side = 'top' | 'bottom' | 'left' | 'right';
/** Puts something next to a rectangle, inside the window. */
function place(el: HTMLElement, r: { left: number; top: number; right: number; bottom: number; width: number; height: number }, side: Side, align: 'start' | 'center' | 'end', gap = 8) {
  const w = el.offsetWidth;
  const h = el.offsetHeight;
  const W = window.innerWidth;
  const H = window.innerHeight;
  if (side === 'top' && r.top - h - gap < 4 && r.bottom + h + gap < H) side = 'bottom';
  else if (side === 'bottom' && r.bottom + h + gap > H - 4 && r.top - h - gap > 4) side = 'top';
  else if (side === 'right' && r.right + w + gap > W - 4 && r.left - w - gap > 4) side = 'left';
  else if (side === 'left' && r.left - w - gap < 4 && r.right + w + gap < W) side = 'right';
  const at = (a: number, len: number, size: number) => (align === 'start' ? a : align === 'end' ? a + len - size : a + len / 2 - size / 2);
  let x = side === 'left' ? r.left - w - gap : side === 'right' ? r.right + gap : at(r.left, r.width, w);
  let y = side === 'top' ? r.top - h - gap : side === 'bottom' ? r.bottom + gap : at(r.top, r.height, h);
  x = Math.max(6, Math.min(x, W - w - 6));
  y = Math.max(6, Math.min(y, H - h - 6));
  el.style.left = Math.round(x) + 'px';
  el.style.top = Math.round(y) + 'px';
}

// Layers: dialogs, popouts and menus

interface Layer { id: number; kind: 'modal' | 'pop'; el: ComponentChildren; close: () => void; anchor?: DOMRect; side?: Side; align?: 'start' | 'center' | 'end'; from?: Element | null }
const layers = signal<Layer[]>([]);
let nextLayer = 1;

function push(l: Omit<Layer, 'id' | 'close' | 'el'>, make: (close: () => void) => ComponentChildren): () => void {
  const id = nextLayer++;
  const close = () => {
    const gone = layers.peek().find((x) => x.id === id);
    layers.value = layers.peek().filter((x) => x.id !== id);
    if (!ios && gone?.from instanceof HTMLElement && gone.from.isConnected && gone.kind === 'modal') gone.from.focus({ preventScroll: true });
  };
  layers.value = [...layers.peek(), { ...l, id, close, el: make(close), from: document.activeElement }];
  return close;
}
export const openModal = (make: (close: () => void) => ComponentChildren) => push({ kind: 'modal' }, make);
export function openPop(at: Element | DOMRect, make: (close: () => void) => ComponentChildren, side: Side = 'bottom', align: 'start' | 'center' | 'end' = 'start') {
  for (const l of layers.peek()) if (l.kind === 'pop') l.close();
  return push({ kind: 'pop', anchor: at instanceof Element ? at.getBoundingClientRect() : at, side, align }, make);
}
export const anyLayer = () => layers.peek().length > 0 || !!menu.peek();
export function closeLayers(): void {
  layers.value = [];
  menu.value = null;
}

export interface MenuItem {
  label?: string; icon?: IconName; danger?: boolean; on?: boolean; check?: boolean; radio?: boolean; hint?: string; sub?: MenuItem[]; sep?: boolean; off?: boolean;
  run?: () => void; el?: ComponentChildren;
}
const menu = signal<{ r: DOMRect; items: MenuItem[]; side: Side; align: 'start' | 'end' } | null>(null);
/** Opens a menu where the pointer is, or under a button. False items are skipped. */
export function openMenu(at: MouseEvent | Element, items: (MenuItem | false | null | undefined | '' | 0)[], side: Side = 'bottom', align: 'start' | 'end' = 'start'): void {
  const list: MenuItem[] = [];
  for (const it of items) {
    if (!it) continue;
    if (it.sep && (!list.length || list[list.length - 1].sep)) continue;
    list.push(it);
  }
  while (list[list.length - 1]?.sep) list.pop();
  if (!list.length) return;
  let r: DOMRect;
  if (at instanceof Element) r = at.getBoundingClientRect();
  else {
    at.preventDefault();
    at.stopPropagation();
    r = at.clientX || at.clientY ? new DOMRect(at.clientX, at.clientY, 0, 0) : (at.target as Element).getBoundingClientRect();
  }
  tip.value = null;
  menu.value = { r, items: list, side, align };
}

function MenuList({ items, r, side, align, done, root }: { items: MenuItem[]; r: DOMRect; side: Side; align: 'start' | 'end'; done: () => void; root?: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState<{ i: number; r: DOMRect } | null>(null);
  const [pages, setPages] = useState<MenuItem[]>([]);
  const page = pages.at(-1);
  const visible = page?.sub ?? items;
  useLayoutEffect(() => {
    if (ios) {
      ref.current!.scrollTop = 0;
      return;
    }
    const put = () => place(ref.current!, r, side, align, root ? 4 : 2);
    put();
    if (root) (ref.current!.querySelector('button:not(:disabled)') as HTMLElement | null)?.focus({ preventScroll: true });
  }, [r, page]);
  const key = (e: KeyboardEvent) => {
    const all = [...ref.current!.querySelectorAll<HTMLElement>(':scope > button:not(:disabled)')];
    const i = all.indexOf(document.activeElement as HTMLElement);
    if (e.key === 'ArrowDown') all[(i + 1) % all.length]?.focus();
    else if (e.key === 'ArrowUp') all[(i - 1 + all.length) % all.length]?.focus();
    else if (e.key === 'ArrowRight' && all[i]?.dataset.sub) all[i].click();
    else return;
    e.preventDefault();
    e.stopPropagation();
  };
  return (
    <>
      <div class="menu" role="menu" ref={ref} onKeyDown={key}>
        {ios && <header class="menu-head">
          {page && <IconBtn n="back" label={t('ui.back')} onClick={() => setPages(pages.slice(0, -1))} />}
          <b>{page?.label}</b>
          <IconBtn n="close" label={t('ui.close')} onClick={done} />
        </header>}
        {visible.map((it, i) =>
          it.sep ? <hr key={i} /> : it.el ? <div key={i} class="menu-el">{it.el}</div> : (
            <button
              key={i} type="button" role={it.check || it.radio ? 'menuitemcheckbox' : 'menuitem'} aria-checked={it.check || it.radio ? !!it.on : undefined}
              class={cx(it.danger && 'danger', open?.i === i && 'open')} disabled={it.off} data-sub={it.sub ? '1' : undefined}
              onPointerEnter={ios ? undefined : (e) => (it.sub ? setOpen({ i, r: (e.currentTarget as Element).getBoundingClientRect() }) : setOpen(null))}
              onClick={(e) => {
                if (ios && it.sub) return setPages([...pages, it]);
                if (it.sub) return setOpen({ i, r: (e.currentTarget as Element).getBoundingClientRect() });
                if (!it.check) done();
                it.run?.();
              }}
            >
              <span class="menu-label">{it.label}{it.hint && <small>{it.hint}</small>}</span>
              {it.check || it.radio ? <i class={cx('tick', it.radio && 'radio', it.on && 'on')}>{it.on && <Icon n="check" size={12} />}</i> : it.sub ? <Icon n="chevRight" size={16} /> : it.icon && <Icon n={it.icon} size={17} />}
            </button>
          ),
        )}
      </div>
      {open && items[open.i]?.sub && <MenuList items={items[open.i].sub!} r={open.r} side="right" align="start" done={done} />}
    </>
  );
}

function trap(e: KeyboardEvent, el: HTMLElement): void {
  if (e.key !== 'Tab') return;
  const all = [...el.querySelectorAll<HTMLElement>('button:not(:disabled),input:not(:disabled),textarea:not(:disabled),select:not(:disabled),a[href],[tabindex="0"]')].filter((x) => x.offsetParent);
  if (!all.length) return;
  const first = all[0];
  const last = all[all.length - 1];
  if (e.shiftKey && (document.activeElement === first || !el.contains(document.activeElement))) {
    last.focus();
    e.preventDefault();
  } else if (!e.shiftKey && document.activeElement === last) {
    first.focus();
    e.preventDefault();
  }
}

function LayerBox({ l, top }: { l: Layer; top: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = ref.current!;
    if (l.kind === 'pop') {
      const put = () => place(el, l.anchor!, l.side!, l.align!);
      put();
      const ro = new ResizeObserver(put);
      ro.observe(el);
      if (ios) window.addEventListener('resize', put);
      return () => {
        ro.disconnect();
        if (ios) window.removeEventListener('resize', put);
      };
    }
    // On a phone a field that nobody touched would bring the keyboard up over everything.
    if (!el.contains(document.activeElement)) (phone ? el : el.querySelector<HTMLElement>('[data-autofocus]') ?? el.querySelector<HTMLElement>('input:not([type=file]):not([type=color]),textarea') ?? el).focus({ preventScroll: true });
  }, []);
  if (l.kind === 'pop') {
    return (
      <div class="pop-back" onPointerDown={(e) => e.target === e.currentTarget && l.close()} onContextMenu={(e) => e.target === e.currentTarget && (e.preventDefault(), l.close())}>
        <div class="pop" ref={ref} role="dialog">{l.el}</div>
      </div>
    );
  }
  return (
    <div class="modal-back" data-top={top} onPointerDown={(e) => e.target === e.currentTarget && l.close()}>
      <div class="modal-slot" ref={ref} tabIndex={-1} onKeyDown={(e) => trap(e, e.currentTarget)} onPointerDown={(e) => e.target === e.currentTarget && l.close()}>{l.el}</div>
    </div>
  );
}

/** Closes the menu, popout or dialog in front. It tells whether there was one. */
export function closeTop(): boolean {
  const l = layers.peek();
  const back = document.querySelector<HTMLElement>('.modal-back[data-top=true] .sheet-back'); // a page inside of the settings
  if (menu.peek()) menu.value = null;
  else if (back?.offsetParent) back.click();
  else if (l.length) l[l.length - 1].close();
  else return false;
  return true;
}

export function Layers() {
  const all = layers.value;
  const m = menu.value;
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      if (!closeTop()) return;
      e.preventDefault();
      e.stopImmediatePropagation();
    };
    window.addEventListener('keydown', key);
    return () => window.removeEventListener('keydown', key);
  }, []);
  return createPortal(
    <>
      {all.map((l, i) => <LayerBox key={l.id} l={l} top={i === all.length - 1} />)}
      {m && (
        <div class="menu-back" onPointerDown={(e) => e.target === e.currentTarget && (menu.value = null)} onContextMenu={(e) => { e.preventDefault(); if (e.target === e.currentTarget) menu.value = null; }}>
          <MenuList key={m.r.x + ':' + m.r.y} items={m.items} r={m.r} side={m.side} align={m.align} done={() => (menu.value = null)} root />
        </div>
      )}
      <Toasts />
      <Tip />
    </>, document.body,
  );
}

export function Dialog({ title, sub, onClose, children, foot, size = 'm', class: cls, onSubmit }: {
  title: ComponentChildren; sub?: ComponentChildren; onClose: () => void; children?: ComponentChildren; foot?: ComponentChildren; size?: 's' | 'm' | 'l'; class?: string; onSubmit?: () => void;
}) {
  const body = (
    <>
      <header class="dlg-head">
        <div><h2>{title}</h2>{sub && <p>{sub}</p>}</div>
        <IconBtn n="close" label={t('ui.close')} onClick={onClose} />
      </header>
      {children && <div class="dlg-body">{children}</div>}
      {foot && <footer class="dlg-foot">{foot}</footer>}
    </>
  );
  return onSubmit
    ? <form class={cx('dlg', size, cls)} role="dialog" aria-modal="true" onSubmit={(e) => { e.preventDefault(); onSubmit(); }}>{body}</form>
    : <div class={cx('dlg', size, cls)} role="dialog" aria-modal="true">{body}</div>;
}

export function confirmBox(o: { title: string; text?: ComponentChildren; ok: string; danger?: boolean; field?: { label: string; placeholder?: string; type?: string } }): Promise<string | null> {
  return new Promise((done) => {
    let answered = false;
    const end = (v: string | null) => { if (!answered) { answered = true; done(v); } };
    const Box = ({ close }: { close: () => void }) => {
      const [v, set] = useState('');
      useEffect(() => () => end(null), []);
      return (
        <Dialog title={o.title} size="s" onClose={close} onSubmit={() => { end(v); close(); }} foot={
          <><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind={o.danger ? 'danger' : 'primary'} type="submit" data-autofocus={o.field ? undefined : ''}>{o.ok}</Btn></>
        }>
          {o.text && <p class="dlg-text">{o.text}</p>}
          {o.field && <Field label={o.field.label}><input class="input" type={o.field.type ?? 'text'} placeholder={o.field.placeholder} value={v} onInput={(e) => set(e.currentTarget.value)} maxLength={200} /></Field>}
        </Dialog>
      );
    };
    openModal((close) => <Box close={close} />);
  });
}

// Toasts

interface ToastItem { id: number; text: string; kind: 'info' | 'ok' | 'bad'; run?: () => void }
const toasts = signal<ToastItem[]>([]);
let nextToast = 1;
export function toast(text: string, kind: ToastItem['kind'] = 'info', run?: () => void): void {
  const id = nextToast++;
  toasts.value = [...toasts.peek().filter((x) => x.text !== text).slice(-3), { id, text, kind, run }];
  window.setTimeout(() => (toasts.value = toasts.peek().filter((x) => x.id !== id)), kind === 'bad' ? 6500 : 3800);
}
const Toasts = () => (
  <div class="toasts" role="status" aria-live="polite">
    {toasts.value.map((x) => (
      <button type="button" key={x.id} class={cx('toast', x.kind)} onClick={() => { toasts.value = toasts.peek().filter((y) => y.id !== x.id); x.run?.(); }}>
        <Icon n={x.kind === 'ok' ? 'ok' : x.kind === 'bad' ? 'alert' : 'info'} size={18} /><span>{x.text}</span>
      </button>
    ))}
  </div>
);

// Form pieces

export function Field({ label, hint, error, children, right }: { label?: ComponentChildren; hint?: ComponentChildren; error?: string; children: ComponentChildren; right?: ComponentChildren }) {
  return (
    <label class={cx('field', error && 'bad')}>
      {label && <span class="field-label">{label}{right && <em>{right}</em>}</span>}
      {children}
      {error ? <span class="field-err">{error}</span> : hint && <span class="field-hint">{hint}</span>}
    </label>
  );
}

export function Input({ value, set, ...rest }: { value: string; set: (v: string) => void } & Omit<JSX.IntrinsicElements['input'], 'value'>) {
  return <input class="input" value={value} onInput={(e) => set(e.currentTarget.value)} spellcheck={false} autocomplete="off" {...rest} />;
}
/** `code`: a long word rather than a text, so Enter sends it. */
export function Area({ value, set, rows = 3, code, ...rest }: { value: string; set: (v: string) => void; code?: boolean } & Omit<JSX.IntrinsicElements['textarea'], 'value'>) {
  return <textarea class="input" rows={rows} value={value} onInput={(e) => set(e.currentTarget.value)} onKeyDown={code ? (e) => { if (e.key === 'Enter' && !e.isComposing) { e.preventDefault(); e.currentTarget.form?.requestSubmit(); } } : undefined} {...rest} />;
}

export function Pass({ value, set, ...rest }: { value: string; set: (v: string) => void } & Omit<JSX.IntrinsicElements['input'], 'value'>) {
  const [show, setShow] = useState(false);
  return (
    <span class="pass">
      <input class="input" type={show ? 'text' : 'password'} value={value} onInput={(e) => set(e.currentTarget.value)} autocomplete="off" {...rest} />
      <button type="button" class="ibtn" aria-label={t(show ? 'ui.hide' : 'ui.show')} onClick={() => setShow(!show)}><Icon n={show ? 'eyeOff' : 'eye'} size={18} /></button>
    </span>
  );
}

export function Switch({ on, set, disabled, label }: { on: boolean; set: (v: boolean) => void; disabled?: boolean; label?: string }) {
  return <button type="button" class={cx('switch', on && 'on')} role="switch" aria-checked={on} aria-label={label} disabled={disabled} onClick={() => set(!on)}><i /></button>;
}
export function Row({ title, hint, on, set, disabled, children }: { title: ComponentChildren; hint?: ComponentChildren; on?: boolean; set?: (v: boolean) => void; disabled?: boolean; children?: ComponentChildren }) {
  return (
    <div class={cx('row', disabled && 'off')}>
      <div class="row-text" onClick={() => set && !disabled && set(!on)}><b>{title}</b>{hint && <span>{hint}</span>}</div>
      {set ? <Switch on={!!on} set={set} disabled={disabled} label={typeof title === 'string' ? title : undefined} /> : <div class="row-side">{children}</div>}
    </div>
  );
}

export function Pick<T extends string | number>({ value, set, options, disabled, label }: { value: T; set: (v: T) => void; options: { v: T; label: string }[]; disabled?: boolean; label?: string }) {
  return (
    <span class="pick">
      <select class="input" aria-label={label} disabled={disabled} value={String(value)} onChange={(e) => { const o = options.find((x) => String(x.v) === e.currentTarget.value); if (o) set(o.v); }}>
        {options.map((o) => <option key={String(o.v)} value={String(o.v)}>{o.label}</option>)}
      </select>
      <Icon n="chevDown" size={16} />
    </span>
  );
}
export function Seg<T extends string>({ value, set, options, label }: { value: T; set: (v: T) => void; options: { v: T; label: ComponentChildren; icon?: IconName }[]; label?: string }) {
  return (
    <div class="seg" role="radiogroup" aria-label={label}>
      {options.map((o) => <button type="button" key={o.v} role="radio" aria-checked={o.v === value} class={cx(o.v === value && 'on')} onClick={() => set(o.v)}>{o.icon && <Icon n={o.icon} size={16} />}{o.label}</button>)}
    </div>
  );
}
export function Slider({ value, set, min, max, step = 1, show, label, done }: { value: number; set: (v: number) => void; min: number; max: number; step?: number; show?: (v: number) => string; label?: string; done?: (v: number) => void }) {
  return (
    <span class="slider">
      <input type="range" aria-label={label} min={min} max={max} step={step} value={value} style={{ '--p': ((value - min) / (max - min)) * 100 + '%' }}
        onInput={(e) => set(+e.currentTarget.value)} onChange={(e) => done?.(+e.currentTarget.value)} />
      <output>{show ? show(value) : value}</output>
    </span>
  );
}
export function Check({ on, set, children }: { on: boolean; set: (v: boolean) => void; children: ComponentChildren }) {
  return <button type="button" class="checkline" role="checkbox" aria-checked={on} onClick={() => set(!on)}><i class={cx('tick', on && 'on')}>{on && <Icon n="check" size={12} />}</i><span>{children}</span></button>;
}

export function Empty({ icon, title, text, children }: { icon: IconName; title: string; text?: ComponentChildren; children?: ComponentChildren }) {
  return <div class="empty"><Icon n={icon} size={34} /><h3>{title}</h3>{text && <p>{text}</p>}{children && <div class="empty-foot">{children}</div>}</div>;
}
export const Note = ({ kind = 'info', children }: { kind?: 'info' | 'warn' | 'bad' | 'ok'; children: ComponentChildren }) => (
  <div class={cx('note', kind)}><Icon n={kind === 'info' ? 'info' : kind === 'ok' ? 'ok' : 'warn'} size={18} /><div>{children}</div></div>
);

// People and places

export const avatarSrc = (u: { id: string; avatar?: string }) => u.avatar || getDeterministicAvatar(u.id, 96);

export function Avatar({ id, size = 40, status, talking }: { id: string; size?: number; status?: boolean; talking?: boolean }) {
  const u = userOf(id);
  return (
    <span class={cx('av', talking && 'talking')} style={{ width: size, height: size }}>
      <img src={avatarSrc(u)} alt="" draggable={false} loading="lazy" />
      {status && <Status s={u.status} link={u.link} />}
    </span>
  );
}
export const Status = ({ s, link }: { s: string; link?: string }) => <i class={cx('st', s)} data-link={link} />;

export const initials = (name: string) => name.trim().split(/\s+/).filter((_, i, l) => !i || i === l.length - 1).map((w) => [...w][0] ?? '').join('').toUpperCase() || '#';

export function SpaceIcon({ id, size = 48 }: { id: string; size?: number }) {
  const s = spaceOf(id);
  if (!s) return null;
  if (s.kind === 'dm' && s.peer) return <Avatar id={s.peer} size={size} />;
  return (
    <span class={cx('sico', !s.icon && 'plain')} style={{ width: size, height: size, fontSize: Math.max(10, size * 0.36) }}>
      {s.icon ? <img src={s.icon} alt="" draggable={false} /> : s.kind === 'group' ? <Icon n="users" size={Math.round(size * 0.5)} /> : initials(s.name)}
    </span>
  );
}

/** The name of a conversation. */
export function spaceName(s: Space): string {
  if (s.kind === 'dm' && s.peer) return userOf(s.peer).name || userOf(s.peer).tag;
  if (s.name) return s.name;
  return s.members.filter((m) => m.id !== '').map((m) => userOf(m.id).name || userOf(m.id).tag).slice(0, 4).join(', ') || t('dm.group');
}

// Small helpers for components

export function useTick(ms: number, on = true): number {
  const [n, set] = useState(0);
  useEffect(() => {
    if (!on) return;
    const i = window.setInterval(() => set((x) => x + 1), ms);
    return () => clearInterval(i);
  }, [ms, on]);
  return n;
}
export function useGrow(ref: RefObject<HTMLTextAreaElement>, value: string, max: number): void {
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const seen = new ResizeObserver(() => setWidth(el.clientWidth)); // also when the app comes back to the screen
    seen.observe(el);
    return () => seen.disconnect();
  }, []);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el?.clientWidth) return;
    el.style.height = 'auto';
    el.style.height = Math.min(el.scrollHeight, max) + 'px';
    el.style.overflowY = el.scrollHeight > max ? 'auto' : 'hidden';
  }, [value, max, width, look.value, settings.value.fontSize]);
}
/** Runs an action and says so if it fails. */
export async function attempt<T>(job: Promise<T>, explain: (e: unknown) => string): Promise<T | undefined> {
  try {
    return await job;
  } catch (e) {
    toast(explain(e), 'bad');
    return undefined;
  }
}
