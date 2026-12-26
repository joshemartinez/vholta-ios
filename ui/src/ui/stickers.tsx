import { useEffect, useRef, useState } from 'preact/hooks';
import { api, assetURL, blobURL, fileURL, uploadFile } from '../api';
import { t, why } from '../i18n';
import { Icon } from '../icons';
import { measure, pickFiles } from '../media';
import { allSpaces, me, patchUI, progress, ui } from '../store';
import type { Asset, Draft, FileInfo, Msg, Space } from '../types';
import { Empty, IconBtn, Spinner, attempt, cx, openMenu, toast } from './kit';

// Stickers and GIF live in the community, sealed like any other file. There is no search engine that
// learns what anyone looks for.

/** Gets a file of a community that is not on this device yet. */
const asked = new Set<string>();
function useAsset(space: string, a: Asset) {
  const [bad, setBad] = useState(0);
  const p = progress.value[a.file.id];
  const here = p?.state === 'done';
  const miss = () => {
    setBad((n) => n + 1);
    if (asked.has(a.file.id)) return;
    asked.add(a.file.id);
    void api.fetchAsset(space, a.id).catch(() => undefined).finally(() => setTimeout(() => asked.delete(a.file.id), 20_000));
  };
  return { src: assetURL(space, a.id) + (here ? '?h=1' : ''), here, bad: bad > 0 && !here, failed: p?.state === 'failed', miss };
}
export function AssetPic({ space, a, onReady }: { space: string; a: Asset; onReady?: (ok: boolean) => void }) {
  const x = useAsset(space, a);
  if (x.bad) return <span class="asset-wait" title={a.name}>{x.failed ? <Icon n="unlink" size={20} /> : <Spinner size={18} />}</span>;
  return <img src={x.src} alt={a.emoji ? `${a.name} ${a.emoji}` : a.name} loading="lazy" draggable={false} onLoad={() => onReady?.(true)} onError={() => { onReady?.(false); x.miss(); }} />;
}

/** A sticker in the conversation. */
export function StickerPic({ space, m }: { space: string; m: Msg }) {
  const f = m.files![0];
  const p = progress.value[f.id];
  const here = m.have?.[0] || p?.state === 'done';
  useEffect(() => { if (!here && p?.state !== 'loading' && p?.state !== 'failed') void api.fetchFile(space, m.id, 0).catch(() => undefined); }, [m.id, here]);
  const name = f.name.replace(/\.\w+$/, '');
  return (
    <div class="sticker" title={name}>
      {here ? <img src={fileURL(space, m.id, 0)} alt={name} draggable={false} /> : <button type="button" class="asset-wait" aria-label={t('ui.retry')} onClick={() => void attempt(api.fetchFile(space, m.id, 0), why)}>{p?.state === 'failed' ? <Icon n="refresh" size={22} /> : <Spinner size={22} />}</button>}
    </div>
  );
}

export async function keepGIF(s: Space, m: Msg): Promise<void> {
  const f = await attempt(api.keepGIF(s.id, m.id, 0), why);
  if (!f) return;
  addMine(f, f.name.replace(/\.\w+$/, ''));
  toast(t('gif.kept'), 'ok');
}
function addMine(f: FileInfo, name: string): void {
  patchUI({ gifs: [{ file: f, name }, ...(ui.peek().gifs ?? []).filter((x) => x.file.id !== f.id)].slice(0, 200) });
}
async function addOwn(): Promise<void> {
  for (const f of (await pickFiles('image/gif,image/webp')).slice(0, 20)) {
    if (f.size > 8 << 20) { toast(t('err.file_too_large'), 'bad'); continue; }
    const shape = await measure(f);
    const x = await attempt(uploadFile(f, f.name, f.type), why);
    if (x) addMine({ ...x, w: shape.w, h: shape.h, thumb: shape.thumb }, f.name.replace(/\.\w+$/, ''));
  }
}
const dropMine = (id: string) => { void api.forgetGIF(id); patchUI({ gifs: (ui.peek().gifs ?? []).filter((x) => x.file.id !== id) }); };

type Send = (d: Partial<Draft>) => void;
const plain = (s: string) => s.toLowerCase().normalize('NFD').replace(/\p{Diacritic}/gu, '');
/** The communities that have something of a kind, the one we are in first. */
function shelves(s: Space | null, kind: Asset['kind']): { s: Space; list: Asset[] }[] {
  return [...(s ? [s] : []), ...allSpaces().filter((x) => x.id !== s?.id && x.kind === 'community' && !x.joining && x.members.some((m) => m.id === me.value))]
    .map((x) => ({ s: x, list: (x.assets ?? []).filter((a) => a.kind === kind) })).filter((x) => x.list.length > 0);
}

function Tile({ space, a, wide, pick }: { space: string; a: Asset; wide?: boolean; pick: () => void }) {
  const ready = useRef(false);
  return <button type="button" class={cx('asset', wide && 'wide')} title={a.emoji ? `${a.emoji} ${a.name}` : a.name} aria-label={a.name} onClick={() => ready.current && pick()}><AssetPic space={space} a={a} onReady={(ok) => (ready.current = ok)} /></button>;
}

export function StickerShelf({ s, q, send }: { s: Space | null; q: string; send: Send }) {
  const words = plain(q);
  const all = shelves(s, 'sticker');
  const last = (ui.value.stickers ?? []).map((k) => { const [sp, id] = k.split('/'); const x = all.find((y) => y.s.id === sp); const a = x?.list.find((y) => y.id === id); return a ? { sp, a } : null; }).filter((x) => !!x).slice(0, 8);
  const pick = (sp: string, a: Asset) => {
    const k = sp + '/' + a.id;
    patchUI({ stickers: [k, ...(ui.peek().stickers ?? []).filter((x) => x !== k)].slice(0, 24) });
    send({ kind: 'sticker', files: [{ ...a.file, name: a.name }] });
  };
  const found = all.map((x) => ({ s: x.s, list: x.list.filter((a) => !q || plain(a.name).includes(words) || a.emoji === q.trim()) })).filter((x) => x.list.length);
  if (!all.length) return <Empty icon="sticker" title={t('sticker.none')} text={t('sticker.noneText')} />;
  return (
    <>
      {!q && last.length > 0 && <section><h4>{t('emo.recent')}</h4><div class="assets">{last.map((x) => <Tile key={x!.a.id} space={x!.sp} a={x!.a} pick={() => pick(x!.sp, x!.a)} />)}</div></section>}
      {found.map((x) => <section key={x.s.id}><h4>{x.s.name || t('emo.custom')}</h4><div class="assets">{x.list.map((a) => <Tile key={a.id} space={x.s.id} a={a} pick={() => pick(x.s.id, a)} />)}</div></section>)}
      {!found.length && <p class="picker-none">{t('search.none')}</p>}
    </>
  );
}

export function GifShelf({ s, q, send }: { s: Space | null; q: string; send: Send }) {
  const words = plain(q);
  const mine = (ui.value.gifs ?? []).filter((x) => !q || plain(x.name).includes(words));
  const found = shelves(s, 'gif').map((x) => ({ s: x.s, list: x.list.filter((a) => !q || plain(a.name).includes(words)) })).filter((x) => x.list.length);
  return (
    <>
      <section>
        <h4 class="shelf-head"><span>{t('gif.mine')}</span><IconBtn n="plus" size={16} label={t('gif.add')} onClick={() => void addOwn()} /></h4>
        {mine.length ? <div class="assets gifs">{mine.map((x) => (
          <button type="button" class="asset wide" key={x.file.id} title={x.name} aria-label={x.name} onClick={() => send({ files: [x.file] })} onContextMenu={(e) => openMenu(e, [{ label: t('gif.forget'), icon: 'trash', danger: true, run: () => dropMine(x.file.id) }])}><img src={blobURL(x.file)} alt={x.name} loading="lazy" draggable={false} /></button>
        ))}</div> : <p class="picker-none">{t(q ? 'search.none' : 'gif.mineText')}</p>}
      </section>
      {found.map((x) => <section key={x.s.id}><h4>{x.s.name || t('emo.custom')}</h4><div class="assets gifs">{x.list.map((a) => <Tile key={a.id} wide space={x.s.id} a={a} pick={() => send({ files: [{ ...a.file, name: a.name + (a.file.mime === 'image/webp' ? '.webp' : '.gif') }] })} />)}</div></section>)}
    </>
  );
}
