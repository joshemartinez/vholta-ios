import { signal } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { api, fileURL } from '../api';
import { bytes, length, t, why } from '../i18n';
import { Icon, type IconName } from '../icons';
import { unpackWave } from '../media';
import { progress, settings } from '../store';
import type { FileInfo, Msg } from '../types';
import { IconBtn, Spinner, attempt, copyText, cx, openMenu, openModal, toast } from './kit';

type State = 'here' | 'loading' | 'failed' | 'away';
/** Where a file is: on this computer, on its way or only with others. */
function useFile(space: string, m: Msg, n: number) {
  const f = m.files![n];
  const p = progress.value[f.id];
  const state: State = m.have?.[n] || p?.state === 'done' ? 'here' : p?.state === 'loading' ? 'loading' : p?.state === 'failed' ? 'failed' : 'away';
  const get = () => attempt(api.fetchFile(space, m.id, n), why);
  return { f, state, p: p?.p ?? 0, get, url: fileURL(space, m.id, n) };
}
const small = (f: FileInfo) => f.size <= settings.value.autoDownload * 1048576;

export const isImage = (f: FileInfo) => /^image\/(png|jpeg|gif|webp|avif|bmp)$/.test(f.mime);
export const isVideo = (f: FileInfo) => /^video\/(mp4|webm|ogg|quicktime)$/.test(f.mime);
export const isAudio = (f: FileInfo) => /^audio\//.test(f.mime);

export function Files({ space, m }: { space: string; m: Msg }) {
  const all = m.files ?? [];
  const pics = all.map((f, i) => ({ f, i })).filter(({ f }) => isImage(f) || isVideo(f));
  const rest = all.map((f, i) => ({ f, i })).filter(({ f }) => !isImage(f) && !isVideo(f));
  return (
    <div class="files">
      {pics.length > 0 && <div class={cx('pics', pics.length > 1 && 'many')} data-n={Math.min(pics.length, 4)}>{pics.map(({ f, i }) => (isImage(f) ? <Picture key={f.id} space={space} m={m} n={i} alone={pics.length === 1} /> : <Video key={f.id} space={space} m={m} n={i} />))}</div>}
      {rest.map(({ f, i }) => (f.voice ? <Voice key={f.id} space={space} m={m} n={i} /> : isAudio(f) ? <Audio key={f.id} space={space} m={m} n={i} /> : <Card key={f.id} space={space} m={m} n={i} />))}
    </div>
  );
}

/** Size on screen that keeps the shape, so nothing jumps when the picture arrives. */
function box(f: FileInfo, maxW = 460, maxH = 340) {
  const w = f.w || 320;
  const h = f.h || 220;
  const k = Math.min(1, maxW / w, maxH / h);
  return { width: Math.max(60, Math.round(w * k)), aspectRatio: `${w} / ${h}` };
}

export function fileMenu(e: MouseEvent, space: string, m: Msg, n: number) {
  const f = m.files![n];
  openMenu(e, [
    isImage(f) && { label: t('file.copyImage'), icon: 'copy', run: () => void copyImage(fileURL(space, m.id, n)) },
    { label: t('file.save'), icon: 'download', run: () => void save(space, m, n) },
    { label: t('file.copyName'), icon: 'tag', run: () => void copyText(f.name) },
  ]);
}
async function copyImage(url: string) {
  try {
    const img = await createImageBitmap(await (await fetch(url)).blob());
    const c = document.createElement('canvas');
    c.width = img.width;
    c.height = img.height;
    c.getContext('2d')!.drawImage(img, 0, 0);
    const png = await new Promise<Blob>((ok) => c.toBlob((b) => ok(b!), 'image/png'));
    await navigator.clipboard.write([new ClipboardItem({ 'image/png': png })]);
    toast(t('ui.copied'), 'ok');
  } catch {
    toast(t('ui.copyFailed'), 'bad');
  }
}
export async function save(space: string, m: Msg, n: number) {
  const path = await attempt(api.saveFile(space, m.id, n), why);
  if (path) toast(t('file.saved', { path }), 'ok');
}

function Cover({ f, state, p, get, icon }: { f: FileInfo; state: State; p: number; get: () => void; icon: IconName }) {
  return (
    <button type="button" class="cover" style={f.thumb ? { backgroundImage: `url(${f.thumb})` } : undefined} onClick={(e) => { e.stopPropagation(); if (state !== 'loading') get(); }}>
      <span class="cover-chip">
        {state === 'loading' ? <><Spinner size={16} />{Math.round(p * 100)}%</> : <><Icon n={state === 'failed' ? 'refresh' : icon} size={16} />{state === 'failed' ? t('file.nobody') : bytes(f.size)}</>}
      </span>
    </button>
  );
}

function Picture({ space, m, n, alone }: { space: string; m: Msg; n: number; alone: boolean }) {
  const x = useFile(space, m, n);
  const [shown, show] = useState(!x.f.spoil);
  useEffect(() => { if (x.state === 'away' && small(x.f) && shown) void x.get(); }, [x.f.id, shown]);
  return (
    <div class="pic" style={alone ? box(x.f) : undefined} onContextMenu={(e) => fileMenu(e, space, m, n)}>
      {!shown ? (
        <button type="button" class="cover" style={x.f.thumb ? { backgroundImage: `url(${x.f.thumb})` } : undefined} onClick={() => show(true)}><span class="cover-chip"><Icon n="eyeOff" size={16} />{t('msg.spoiler')}</span></button>
      ) : x.state === 'here' ? (
        <button type="button" class="pic-btn" aria-label={x.f.name} onClick={() => openViewer(space, m, n)}><img src={x.url} alt={x.f.name} loading="lazy" draggable={false} style={x.f.thumb ? { backgroundImage: `url(${x.f.thumb})` } : undefined} /></button>
      ) : <Cover {...x} icon="download" />}
    </div>
  );
}

function Video({ space, m, n }: { space: string; m: Msg; n: number }) {
  const x = useFile(space, m, n);
  const [shown, show] = useState(!x.f.spoil);
  return (
    <div class="pic video" style={box(x.f)} onContextMenu={(e) => fileMenu(e, space, m, n)}>
      {!shown ? <button type="button" class="cover" onClick={() => show(true)}><span class="cover-chip"><Icon n="eyeOff" size={16} />{t('msg.spoiler')}</span></button>
        : x.state === 'here' ? <video src={x.url} controls playsInline preload="metadata" poster={undefined} />
          : <Cover {...x} icon="play" />}
    </div>
  );
}

const typeIcon = (f: FileInfo): IconName =>
  isImage(f) ? 'fileImage' : isVideo(f) ? 'fileVideo' : isAudio(f) ? 'fileAudio' : /zip|rar|7z|tar|gzip/.test(f.mime + f.name) ? 'fileZip' : /^text\/|pdf|document|json/.test(f.mime) ? 'fileText' : 'file';

function Card({ space, m, n }: { space: string; m: Msg; n: number }) {
  const x = useFile(space, m, n);
  const risky = /\.(exe|msi|bat|cmd|com|scr|ps1|vbs|js|jar|lnk|hta|reg)$/i.test(x.f.name);
  return (
    <div class="fcard" onContextMenu={(e) => fileMenu(e, space, m, n)}>
      <Icon n={typeIcon(x.f)} size={28} />
      <div class="fcard-text">
        <b title={x.f.name}>{x.f.name}</b>
        <span class={cx(risky && 'warn')}>{x.state === 'failed' ? t('file.nobody') : x.state === 'loading' ? `${Math.round(x.p * 100)}% · ${bytes(x.f.size)}` : bytes(x.f.size)}{risky && ' · ' + t('file.risky')}</span>
        {x.state === 'loading' && <i class="bar"><i style={{ width: x.p * 100 + '%' }} /></i>}
      </div>
      {x.state === 'loading' ? <IconBtn n="close" label={t('ui.cancel')} onClick={() => void api.cancelFetch(x.f.id)} /> : <IconBtn n="download" label={t('file.save')} onClick={() => void save(space, m, n)} />}
    </div>
  );
}

function Audio({ space, m, n }: { space: string; m: Msg; n: number }) {
  const x = useFile(space, m, n);
  return (
    <div class="fcard audio" onContextMenu={(e) => fileMenu(e, space, m, n)}>
      <div class="fcard-row">
        <Icon n="fileAudio" size={28} />
        <div class="fcard-text"><b title={x.f.name}>{x.f.name}</b><span>{bytes(x.f.size)}{x.f.dur ? ' · ' + length(x.f.dur) : ''}</span></div>
        <IconBtn n="download" label={t('file.save')} onClick={() => void save(space, m, n)} />
      </div>
      {x.state === 'here' ? <Player url={x.url} dur={x.f.dur ?? 0} bars={null} id={x.f.id} />
        : <button type="button" class="btn small" disabled={x.state === 'loading'} onClick={() => void x.get()}>{x.state === 'loading' ? <Spinner size={14} /> : <Icon n="play" size={14} />}<span>{x.state === 'loading' ? Math.round(x.p * 100) + '%' : x.state === 'failed' ? t('file.nobody') : t('file.get')}</span></button>}
    </div>
  );
}

function Voice({ space, m, n }: { space: string; m: Msg; n: number }) {
  const x = useFile(space, m, n);
  useEffect(() => { if (x.state === 'away') void x.get(); }, [x.f.id]);
  return (
    <div class="voice" onContextMenu={(e) => fileMenu(e, space, m, n)}>
      {x.state === 'here' ? <Player url={x.url} dur={x.f.dur ?? 0} bars={x.f.wave ?? ''} id={x.f.id} /> : (
        <div class="player">
          <button type="button" class="play" onClick={() => void x.get()} aria-label={t('file.get')}>{x.state === 'loading' ? <Spinner size={18} /> : <Icon n={x.state === 'failed' ? 'refresh' : 'download'} size={18} />}</button>
          <Wave bars={x.f.wave ?? ''} at={0} /><time>{x.state === 'failed' ? t('file.nobody') : length(x.f.dur ?? 0)}</time>
        </div>
      )}
    </div>
  );
}

const Wave = ({ bars, at, seek }: { bars: string; at: number; seek?: (p: number) => void }) => {
  const all = unpackWave(bars);
  return (
    <div class="wave" onPointerDown={seek && ((e) => {
      const el = e.currentTarget;
      const to = (x: number) => { const r = el.getBoundingClientRect(); seek(Math.min(1, Math.max(0, (x - r.left) / r.width))); };
      to(e.clientX);
      el.setPointerCapture(e.pointerId);
      const move = (ev: PointerEvent) => to(ev.clientX);
      el.addEventListener('pointermove', move);
      el.addEventListener('pointerup', () => el.removeEventListener('pointermove', move), { once: true });
    })}>
      {all.map((h, i) => <i key={i} class={cx((i + 0.5) / all.length <= at && 'on')} style={{ height: h * 100 + '%' }} />)}
    </div>
  );
};

const playing = signal('');
const speeds = [1, 1.5, 2];
export function Player({ url, dur, bars, id }: { url: string; dur: number; bars: string | null; id: string }) {
  const el = useRef<HTMLAudioElement | null>(null);
  const btn = useRef<HTMLButtonElement>(null);
  const [at, setAt] = useState(0);
  const [total, setTotal] = useState(dur);
  const [speed, setSpeed] = useState(1);
  const on = playing.value === id;
  useEffect(() => () => { el.current?.pause(); if (el.current?.src.startsWith('blob:')) URL.revokeObjectURL(el.current.src); if (playing.peek() === id) playing.value = ''; }, []);
  useEffect(() => { if (!on) el.current?.pause(); }, [on]);
  const open = async () => {
    if (el.current) return el.current;
    const a = new window.Audio();
    // The whole note in memory: recorded notes do not say how long they are, so jumping needs it.
    a.src = bars === null ? url : URL.createObjectURL(await (await fetch(url)).blob());
    a.volume = 1;
    a.ontimeupdate = () => setAt(a.currentTime);
    a.ondurationchange = () => Number.isFinite(a.duration) && a.duration > 0 && setTotal(a.duration);
    a.onended = () => {
      playing.value = '';
      a.currentTime = 0;
      setAt(0);
      if (bars === null || !settings.peek().autoPlayVoice) return;
      const all = [...document.querySelectorAll<HTMLElement>('.msgs .voice .play')];
      all[all.indexOf(btn.current!) + 1]?.click();
    };
    const out = settings.peek().speaker;
    if (out && 'setSinkId' in a) await (a as any).setSinkId(out).catch(() => undefined);
    el.current = a;
    return a;
  };
  const toggle = async () => {
    if (on) return void (playing.value = '');
    const a = await open();
    a.playbackRate = speed;
    playing.value = id;
    await a.play().catch(() => { playing.value = ''; toast(t('file.cannotPlay'), 'bad'); });
  };
  const seek = async (p: number) => {
    const a = await open();
    a.currentTime = p * (total || dur);
    setAt(a.currentTime);
  };
  const p = total ? Math.min(1, at / total) : 0;
  return (
    <div class="player">
      <button type="button" class="play" ref={btn} onClick={() => void toggle()} aria-label={t(on ? 'ui.pause' : 'ui.play')}><Icon n={on ? 'pause' : 'play'} size={18} /></button>
      {bars === null ? <input type="range" min={0} max={1} step={0.001} value={p} style={{ '--p': p * 100 + '%' }} aria-label={t('ui.position')} onInput={(e) => void seek(+e.currentTarget.value)} /> : <Wave bars={bars} at={p} seek={(x) => void seek(x)} />}
      <time>{length(on || at ? at : total)}</time>
      <button type="button" class="speed" onClick={() => { const s = speeds[(speeds.indexOf(speed) + 1) % speeds.length]; setSpeed(s); if (el.current) el.current.playbackRate = s; }}>{speed}×</button>
    </div>
  );
}

function openViewer(space: string, m: Msg, start: number) {
  const list = m.files!.map((f, i) => ({ f, i })).filter(({ f }) => isImage(f));
  const View = ({ close }: { close: () => void }) => {
    const [k, setK] = useState(Math.max(0, list.findIndex((x) => x.i === start)));
    const [zoom, setZoom] = useState(false);
    const { f, i } = list[k];
    const step = (d: number) => { setZoom(false); setK((k + d + list.length) % list.length); };
    useEffect(() => {
      const key = (e: KeyboardEvent) => { if (list.length > 1 && (e.key === 'ArrowRight' || e.key === 'ArrowLeft')) step(e.key === 'ArrowRight' ? 1 : -1); };
      window.addEventListener('keydown', key);
      return () => window.removeEventListener('keydown', key);
    });
    return (
      <div class="viewer" onPointerDown={(e) => e.target === e.currentTarget && close()}>
        <img class={cx(zoom && 'zoom')} src={fileURL(space, m.id, i)} alt={f.name} onClick={() => setZoom(!zoom)} onContextMenu={(e) => fileMenu(e, space, m, i)} />
        {list.length > 1 && <><IconBtn n="chevLeft" class="prev" size={28} label={t('ui.previous')} onClick={() => step(-1)} /><IconBtn n="chevRight" class="next" size={28} label={t('ui.next')} onClick={() => step(1)} /></>}
        <footer>
          <span>{f.name}<small>{f.w && `${f.w}×${f.h} · `}{bytes(f.size)}</small></span>
          <IconBtn n="copy" label={t('file.copyImage')} onClick={() => void copyImage(fileURL(space, m.id, i))} />
          <IconBtn n="download" label={t('file.save')} onClick={() => void save(space, m, i)} />
          <IconBtn n="close" label={t('ui.close')} onClick={close} />
        </footer>
      </div>
    );
  };
  openModal((close) => <View close={close} />);
}
