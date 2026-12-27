import { signal } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api } from '../api';
import { andList, length, t, tn, why } from '../i18n';
import { Icon } from '../icons';
import { channelOf, dmCh, go, has, me, nameOf, on, peekSpace, settings, spaceOf, view, voice } from '../store';
import { ios, phone } from '../phone';
import { P, type ChannelView, type Space } from '../types';
import {
  answer, call, decline, incomingCall, joinCall, leaveCall, look, middle, paths, speaking, streams, talking, toggleCam, toggleDeaf, toggleMute, toggleScreen,
} from '../voice';
import { openBoard } from './board';
import { Avatar, Btn, IconBtn, attempt, cx, spaceName, toast, useTick } from './kit';
import { userMenu } from './people';

export const inCallHere = (space: string, ch: string) => call.value?.space === space && call.value.ch === ch;
const videoWhy = (e: unknown) => {
  const name = (e as Error)?.name;
  if ((e as Error)?.message === 'private_video') return t('call.privateVideo');
  if ((e as Error)?.message === 'no_direct_video') return t('call.needDirect');
  if ((e as Error)?.message === 'no_video_here') return t('call.noVideoHere');
  return name === 'NotAllowedError' ? t('call.cancelled') : name === 'NotFoundError' ? t('call.noCamera') : why(e);
};

/** Calls a person or the conversation given. */
export async function startCall(user: string, space = '', video = false): Promise<void> {
  const id = space || (await attempt(api.openDM(user), why));
  if (!id) return;
  go({ space: id, ch: dmCh });
  const busy = (voice.peek()[id] ?? []).some((v) => v.user !== me.peek());
  if (!(await attempt(joinCall(id, dmCh, !busy).then(() => true), why))) return;
  if (video) await toggleCam().catch((e) => toast(videoWhy(e), 'bad'));
}
export async function enterVoice(s: Space, c: ChannelView): Promise<void> {
  if (!has(c.perms, P.connect)) return toast(t('err.no_permission'), 'bad');
  await attempt(joinCall(s.id, c.id), why);
}

const useVideo = (s: MediaStream | null | undefined) => {
  const ref = useRef<HTMLVideoElement>(null);
  useEffect(() => { if (ref.current && ref.current.srcObject !== s) ref.current.srcObject = s ?? null; });
  return ref;
};

/** Video needs a direct way, or someone in the middle when we hide our address. */
const canVideo = () => !!call.value && (!call.value.hidden || !!middle.value.via);
const meIn = () => (voice.value[call.value?.space ?? ''] ?? []).find((v) => v.user === me.value);

interface Tile { key: string; user: string; kind: 'person' | 'screen'; stream?: MediaStream | null }
const big = signal('');

/** The people of a call above the conversation. */
export function CallStage({ s, c }: { s: Space; c: ChannelView }) {
  const now = call.value;
  const here = inCallHere(s.id, c.id);
  const users = (voice.value[s.id] ?? []).filter((v) => v.ch === c.id);
  const box = useRef<HTMLElement>(null);
  const [shown, setShown] = useState(!document.hidden);
  useEffect(() => { const on = () => setShown(!document.hidden); document.addEventListener('visibilitychange', on); return () => document.removeEventListener('visibilitychange', on); }, []);
  // Through the middle only the video that we have in front travels.
  const front = here && shown ? users.filter((v) => v.user !== me.value && (v.c || v.s)).slice(0, 16).map((v) => [v.user, (v.c ? 1 : 0) | (v.s ? 2 : 0)] as const) : [];
  const key = front.join('|');
  useEffect(() => look(Object.fromEntries(front)), [key]);
  useEffect(() => () => look({}), []);
  if (!here) {
    return (
      <section class="stage idle">
        <div class="stage-faces">{users.slice(0, 8).map((v) => <Avatar key={v.user} id={v.user} size={56} />)}</div>
        <h2>{users.length ? andList(users.slice(0, 4).map((v) => nameOf(v.user, s))) : t('call.nobody')}</h2>
        <p>{users.length ? tn('call.inside', users.length) : t('call.nobodyText')}</p>
        <Btn kind="ok" icon="phone" onClick={() => void enterVoice(s, c)}>{t('call.join')}</Btn>
      </section>
    );
  }
  const tiles: Tile[] = [];
  for (const v of users) {
    const mine = v.user === me.value;
    const st = mine ? { cam: now!.cam, screen: now!.screen } : v.b ? {} : streams.value[v.user] ?? {};
    if (st.screen) tiles.push({ key: v.user + ':s', user: v.user, kind: 'screen', stream: st.screen });
    tiles.push({ key: v.user, user: v.user, kind: 'person', stream: st.cam });
  }
  const main = tiles.find((x) => x.key === big.value) ?? tiles.find((x) => x.kind === 'screen' && x.user !== me.value);
  const rest = main ? tiles.filter((x) => x !== main) : tiles;
  return (
    <section class={cx('stage', main && 'has-main')} ref={box}>
      {main && <div class="stage-main"><TileBox x={main} s={s} c={c} main /></div>}
      <div class="stage-grid" data-n={Math.min(rest.length, 9)}>{rest.map((x) => <TileBox key={x.key} x={x} s={s} c={c} />)}</div>
      {now!.ringing && <p class="stage-note">{t('call.ringing', { name: spaceName(s) })}</p>}
      {now!.hidden && <p class="stage-note"><Icon n="shieldOk" size={15} />{t(middle.value.via ? 'call.privateMiddle' : 'call.privateOn')}</p>}
      {middle.value.via && <p class="stage-note" data-tip={t(middle.value.node ? 'call.middleTip' : middle.value.me ? 'call.middleMeTip' : 'call.middleMemberTip')}><Icon n="mesh" size={15} />{middle.value.me ? t('call.middleMe') : middle.value.node ? t('call.middle') : t('call.middleMember', { name: nameOf(middle.value.via, s) })}</p>}
      {meIn()?.q && <p class="stage-note"><Icon n="micOff" size={15} />{t('call.hushed')}</p>}
      {now!.noMic && <p class="stage-note bad"><Icon n="micOff" size={15} />{t('call.noMic')}</p>}
      <Bar full={() => (document.fullscreenElement ? void document.exitFullscreen() : void box.current?.requestFullscreen().catch(() => undefined))} />
    </section>
  );
}

function TileBox({ x, s, c, main }: { x: Tile; s: Space; c: ChannelView; main?: boolean }) {
  const v = (voice.value[s.id] ?? []).find((u) => u.user === x.user && u.ch === c.id);
  const ref = useVideo(x.stream);
  const mine = x.user === me.value;
  const p = paths.value[x.user];
  const talks = !!speaking.value[x.user];
  return (
    <div class={cx('tile', talks && x.kind === 'person' && 'talking', x.kind, !!x.stream && 'video')} onDblClick={() => (big.value = big.peek() === x.key ? '' : x.key)} onContextMenu={(e) => userMenu(e, x.user, s)}>
      {x.stream ? <video ref={ref} autoplay playsInline muted class={cx(mine && x.kind === 'person' && 'mirror')} /> : <Avatar id={x.user} size={main ? 120 : 72} talking={talks} />}
      <footer>
        {v?.d ? <Icon n="phonesOff" size={15} /> : (v?.m || v?.q) && <Icon n="micOff" size={15} />}
        <span>{x.kind === 'screen' ? t('call.screenOf', { name: nameOf(x.user, s) }) : nameOf(x.user, s)}</span>
        {!mine && p && <span class={cx('path', p.path)} data-tip={t(`call.path.${p.path}` as 'call.path.direct') + (p.rtt !== undefined ? ` · ${p.rtt} ms` : '')}><Icon n={p.path === 'private' ? 'lock' : p.path === 'relay' ? 'mesh' : p.path === 'direct' ? 'signal' : 'load'} size={13} class={p.path === 'connecting' ? 'spin' : undefined} /></span>}
      </footer>
      <IconBtn n={big.value === x.key ? 'shrink' : 'expand'} size={16} class="tile-big" label={t(big.value === x.key ? 'call.small' : 'call.big')} onClick={() => (big.value = big.peek() === x.key ? '' : x.key)} />
    </div>
  );
}

function Bar({ full }: { full?: () => void }) {
  const c = call.value!;
  const no = !canVideo();
  const quiet = c.muted || c.deaf || c.noMic || !!meIn()?.q;
  return (
    <div class="callbar" role="toolbar" aria-label={t('call.controls')}>
      <button type="button" class={cx('round', quiet && 'off')} aria-pressed={c.muted} data-tip={t(c.muted ? 'call.unmute' : 'call.mute')} aria-label={t(c.muted ? 'call.unmute' : 'call.mute')} onClick={toggleMute}><Icon n={quiet ? 'micOff' : 'mic'} size={21} /></button>
      <button type="button" class={cx('round', c.deaf && 'off')} aria-pressed={c.deaf} data-tip={t(c.deaf ? 'call.undeafen' : 'call.deafen')} aria-label={t(c.deaf ? 'call.undeafen' : 'call.deafen')} onClick={toggleDeaf}><Icon n={c.deaf ? 'phonesOff' : 'phones'} size={21} /></button>
      <button type="button" class={cx('round', c.cam && 'on')} disabled={no} aria-pressed={!!c.cam} data-tip={t(no ? 'call.privateVideo' : c.cam ? 'call.camOff' : 'call.camOn')} aria-label={t('call.camera')} onClick={() => void toggleCam().catch((e) => toast(videoWhy(e), 'bad'))}><Icon n={c.cam ? 'video' : 'videoOff'} size={21} /></button>
      {!phone && <button type="button" class={cx('round', c.screen && 'on')} disabled={no} aria-pressed={!!c.screen} data-tip={t(no ? 'call.privateVideo' : c.screen ? 'call.screenOff' : 'call.screenOn')} aria-label={t('call.screen')} onClick={() => void toggleScreen().catch((e) => (e as Error)?.name !== 'NotAllowedError' && toast(videoWhy(e), 'bad'))}><Icon n="share" size={21} /></button>}
      <button type="button" class="round" data-tip={t('board.title')} aria-label={t('board.title')} aria-haspopup="dialog" onClick={(e) => openBoard(e.currentTarget)}><Icon n="board" size={21} /></button>
      {full && <button type="button" class="round" data-tip={t('call.full')} aria-label={t('call.full')} onClick={full}><Icon n="max" size={20} /></button>}
      <button type="button" class="round hang" data-tip={t('call.leave')} aria-label={t('call.leave')} onClick={() => void leaveCall()}><Icon n="phoneOff" size={22} /></button>
    </div>
  );
}

/** The call we are in, above our own card, wherever we are. */
export function CallDock() {
  const c = call.value;
  useTick(1000, !!c);
  if (!c) return null;
  const s = spaceOf(c.space);
  const ch = channelOf(s, c.ch);
  const list = Object.values(paths.value).map((p) => p.path);
  const state = c.ringing ? 'ring' : list.some((p) => p === 'connecting') ? 'wait' : list.some((p) => p === 'private') || c.hidden ? 'private' : list.some((p) => p === 'relay') ? 'relay' : 'on';
  const here = view.value.space === c.space && view.value.ch === c.ch;
  return (
    <section class={cx('calldock', state)}>
      <button type="button" class="calldock-where" onClick={() => go({ space: c.space, ch: c.ch })} disabled={here}>
        <b><Icon n={state === 'private' ? 'lock' : state === 'relay' ? 'mesh' : 'signal'} size={15} />{t(state === 'ring' ? 'call.calling' : state === 'wait' ? 'call.connecting' : state === 'private' ? 'call.onPrivate' : 'call.on')}</b>
        <span>{s && (s.kind === 'community' ? `${ch?.name} · ${s.name}` : spaceName(s))} · {length((Date.now() - c.since) / 1000)}</span>
      </button>
      {!phone && <IconBtn n="share" size={18} label={t(c.screen ? 'call.screenOff' : 'call.screenOn')} active={!!c.screen} disabled={!canVideo()} onClick={() => void toggleScreen().catch((e) => (e as Error)?.name !== 'NotAllowedError' && toast(videoWhy(e), 'bad'))} />}
      <IconBtn n="phoneOff" size={18} danger label={t('call.leave')} onClick={() => void leaveCall()} />
      {!ios && settings.value.pushToTalk && <span class={cx('ptt', talking.value && 'on')}>{t('call.ptt', { key: keyLabel(settings.value.pushToTalk) })}</span>}
    </section>
  );
}
on('voice.out', () => toast(t('call.out'), 'bad'));
export const keyLabel = (code: string) => code.replace(/^Key|^Digit/, '').replace(/^Numpad/, 'Num ').replace(/([a-z])([A-Z])/g, '$1 $2');

export function Incoming() {
  const r = incomingCall.value;
  if (!r || r.quiet || r.system) return null;
  const s = peekSpace(r.space);
  if (!s) return null;
  return (
    <div class="incoming" role="alertdialog" aria-label={t('call.incoming')}>
      <Avatar id={r.from} size={72} talking />
      <h3>{nameOf(r.from)}</h3>
      <p>{s.kind === 'group' ? t('call.incomingGroup', { name: spaceName(s) }) : t('call.incoming')}</p>
      <div>
        <button type="button" class="round hang" aria-label={t('call.decline')} data-tip={t('call.decline')} onClick={decline}><Icon n="phoneOff" size={24} /></button>
        <button type="button" class="round yes" aria-label={t('call.answer')} data-tip={t('call.answer')} onClick={() => void attempt(answer().then(() => go({ space: r.space, ch: dmCh })), why)}><Icon n="phone" size={24} /></button>
      </div>
    </div>
  );
}

/** People inside a voice channel, in the list of channels. */
export function VoiceList({ s, c }: { s: Space; c: ChannelView }) {
  const users = (voice.value[s.id] ?? []).filter((v) => v.ch === c.id).sort((a, b) => nameOf(a.user, s).localeCompare(nameOf(b.user, s)));
  if (!users.length) return null;
  return (
    <div class="voicelist">
      {users.map((v) => (
        <button type="button" key={v.user} class={cx(speaking.value[v.user] && 'talking')} onClick={(e) => userMenu(e, v.user, s)} onContextMenu={(e) => userMenu(e, v.user, s)}>
          <Avatar id={v.user} size={24} talking={!!speaking.value[v.user]} /><span>{nameOf(v.user, s)}</span>
          {v.s && <b class="live">{t('call.live')}</b>}{v.c && <Icon n="video" size={14} />}{v.d ? <Icon n="phonesOff" size={14} /> : (v.m || v.q) && <Icon n="micOff" size={14} />}
        </button>
      ))}
    </div>
  );
}
