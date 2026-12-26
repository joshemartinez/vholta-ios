import { useState } from 'preact/hooks';
import { api } from '../api';
import { andList, fullDate, lang, t, tn, until, why } from '../i18n';
import { Icon } from '../icons';
import { channelOf, go, has, me, nameOf, orderedChannels, spaceOf } from '../store';
import { P, type Plan, type Space } from '../types';
import { Area, Avatar, Btn, Dialog, Empty, Field, IconBtn, Input, Pick, attempt, confirmBox, cx, openMenu, openModal, useTick } from './kit';
import { enterVoice } from './calls';

const month = (at: number) => new Intl.DateTimeFormat(lang.value, { month: 'short' }).format(at).replace('.', '');
const hour = (at: number) => new Intl.DateTimeFormat(lang.value, { weekday: 'short', hour: 'numeric', minute: '2-digit' }).format(at);
const live = (p: Plan) => p.at <= Date.now();

export const mayPlan = (s: Space) => s.kind !== 'community' || has(s.perms, P.events) || has(s.perms, P.space);

/** An event: when it is, where and who will go. */
export function PlanCard({ p, s, long }: { p: Plan; s: Space; long?: boolean }) {
  useTick(30_000);
  const going = p.going ?? [];
  const mine = going.includes(me.value);
  const c = p.ch ? channelOf(s, p.ch) : undefined;
  const mayEdit = p.by === me.value || (s.kind === 'community' && (has(s.perms, P.events) || has(s.perms, P.space)));
  const menu = (e: MouseEvent) => openMenu(e.currentTarget as Element, [
    { label: t('msg.edit'), icon: 'edit', run: () => askPlan(s, p) },
    { label: t('plan.cancel'), icon: 'trash', danger: true, run: () => void confirmBox({ title: t('plan.cancelQ', { name: p.title }), ok: t('plan.cancel'), danger: true }).then((x) => { if (x !== null) void attempt(api.deletePlan(s.id, p.id), why); }) },
  ], 'bottom', 'end');
  return (
    <div class={cx('plancard', live(p) && 'now')}>
      <time class="plan-day" dateTime={new Date(p.at).toISOString()}><b>{new Date(p.at).getDate()}</b><span>{month(p.at)}</span></time>
      <div class="plan-main">
        <h4>{p.title}</h4>
        <p class="plan-when" title={fullDate(p.at)}>{live(p) ? t('plan.now') : `${hour(p.at)} · ${until(p.at)}`}</p>
        {(c || p.place) && <p>{c ? <button type="button" class="link" onClick={() => go({ space: s.id, ch: c.id })}><Icon n={c.type === 'voice' ? 'volume' : 'hash'} size={14} />{c.name}</button> : <span><Icon n="place" size={14} />{p.place}</span>}</p>}
        {long && p.desc && <p class="plan-desc">{p.desc}</p>}
        <footer>
          <Btn small kind={mine ? 'ok' : 'plain'} icon={mine ? 'check' : 'bell'} aria-pressed={mine} onClick={() => void attempt(api.goToPlan(s.id, p.id, !mine), why)}>{t(mine ? 'plan.going' : 'plan.go')}</Btn>
          {live(p) && c?.type === 'voice' && has(c.perms, P.connect) && <Btn small kind="primary" icon="phone" onClick={() => { go({ space: s.id, ch: c.id }); void enterVoice(s, c); }}>{t('call.join')}</Btn>}
          {going.length > 0 && <span class="faces" data-tip={andList(going.slice(0, 12).map((x) => nameOf(x, s)))}>{going.slice(0, 4).map((x) => <Avatar key={x} id={x} size={20} />)}<b>{tn('plan.people', going.length)}</b></span>}
        </footer>
      </div>
      {mayEdit && <IconBtn n="more" size={17} label={t('ui.more')} onClick={menu} />}
    </div>
  );
}

export function openPlans(s: Space): void { openModal((close) => <Plans id={s.id} close={close} />); }
function Plans({ id, close }: { id: string; close: () => void }) {
  const s = spaceOf(id);
  if (!s) return null;
  const list = s.plans ?? [];
  return (
    <Dialog title={t('plan.title')} sub={t('plan.sub')} onClose={close} foot={mayPlan(s) ? <Btn kind="primary" icon="plus" onClick={() => askPlan(s)}>{t('plan.new')}</Btn> : undefined}>
      {list.length ? <div class="plans">{list.map((p) => <PlanCard key={p.id} p={p} s={s} long />)}</div> : <Empty icon="plan" title={t('plan.none')} text={t(mayPlan(s) ? 'plan.noneMake' : 'plan.noneText')} />}
    </Dialog>
  );
}
/** The line above the channels that opens the events. */
export function PlansLine({ s }: { s: Space }) {
  const list = s.plans ?? [];
  useTick(5000, list.length > 0);
  if (!list.length) return null;
  const next = list[0];
  return (
    <button type="button" class="chan plansline" onClick={() => openPlans(s)}>
      <Icon n="plan" size={18} /><span>{live(next) ? next.title : tn('plan.line', list.length)}</span>{live(next) ? <b class="live">{t('plan.now')}</b> : <small>{until(next.at)}</small>}
    </button>
  );
}

const pad = (n: number) => String(n).padStart(2, '0');
const dayOf = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
const timeOf = (d: Date) => `${pad(d.getHours())}:${pad(d.getMinutes())}`;

export function askPlan(s: Space, p?: Plan): void {
  const Box = ({ close }: { close: () => void }) => {
    const [start] = useState(() => { const d = new Date(p?.at ?? Date.now() + 3600_000); if (!p) d.setMinutes(0, 0, 0); return p ? d : new Date(+d + 3600_000); });
    const [v, setV] = useState({ title: p?.title ?? '', desc: p?.desc ?? '', day: dayOf(start), time: timeOf(start), long: p?.end ? Math.round((p.end - p.at) / 60000) : 60, ch: p?.ch ?? '', place: p?.place ?? '' });
    const [err, setErr] = useState('');
    const [busy, setBusy] = useState(false);
    const set = (x: Partial<typeof v>) => { setErr(''); setV({ ...v, ...x }); };
    const rooms = s.kind === 'community' ? orderedChannels(s).filter((c) => c.type !== 'category') : [];
    const ok = async () => {
      const at = new Date(`${v.day}T${v.time}`).getTime();
      if (!Number.isFinite(at)) return setErr(t('err.bad_date'));
      setBusy(true);
      try {
        await api.putPlan(s.id, { id: p?.id ?? '', title: v.title.trim(), desc: v.desc.trim(), at, end: v.long ? at + v.long * 60000 : 0, ch: v.ch, place: v.ch ? '' : v.place.trim() });
        close();
      } catch (e) { setErr(why(e)); } finally { setBusy(false); }
    };
    return (
      <Dialog title={t(p ? 'plan.edit' : 'plan.new')} sub={s.kind === 'community' ? s.name : undefined} onClose={close} onSubmit={() => void ok()} foot={<><Btn kind="ghost" onClick={close}>{t('ui.cancel')}</Btn><Btn kind="primary" type="submit" busy={busy} disabled={!v.title.trim()}>{t(p ? 'ui.save' : 'ui.create')}</Btn></>}>
        <Field label={t('plan.name')}><Input value={v.title} set={(title) => set({ title })} maxLength={100} placeholder={t('plan.nameEx')} data-autofocus /></Field>
        <div class="three">
          <Field label={t('plan.day')} error={err}><Input type="date" value={v.day} set={(day) => set({ day })} min={dayOf(new Date())} /></Field>
          <Field label={t('plan.time')}><Input type="time" value={v.time} set={(time) => set({ time })} /></Field>
          <Field label={t('plan.length')}><Pick value={v.long} set={(long) => set({ long })} options={[...new Set([0, 30, 60, 90, 120, 180, 240, 480, 1440, v.long])].sort((a, b) => a - b).map((n) => ({ v: n, label: n ? (n < 60 || n % 60 ? tn('time.minutes', n) : n < 1440 ? tn('time.hours', n / 60) : tn('time.days', Math.round(n / 1440))) : t('plan.open') }))} /></Field>
        </div>
        <Field label={t('plan.where')}><Pick value={v.ch} set={(ch) => set({ ch })} options={[{ v: '', label: t('plan.elsewhere') }, ...rooms.map((c) => ({ v: c.id, label: (c.type === 'voice' ? '🔊 ' : '#') + c.name }))]} /></Field>
        {!v.ch && <Field label={t('plan.place')}><Input value={v.place} set={(place) => set({ place })} maxLength={100} placeholder={t('plan.placeEx')} /></Field>}
        <Field label={t('plan.desc')} right={`${v.desc.length}/1000`}><Area value={v.desc} set={(desc) => set({ desc })} maxLength={1000} rows={3} /></Field>
      </Dialog>
    );
  };
  openModal((close) => <Box close={close} />);
}
