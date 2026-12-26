import { useState } from 'preact/hooks';
import { t, why } from '../i18n';
import { Icon } from '../icons';
import { changeSettings, folders, has, rail, settings, spaceOf } from '../store';
import { P, type Space } from '../types';
import { boardOn, boardVolume, call, playBoard } from '../voice';
import { openCommunity } from './community';
import { Btn, Input, Slider, cx, openPop, toast } from './kit';

// The board of sounds of a call: the ones of the communities we are in

export const openBoard = (at: Element) => openPop(at, (close) => <Board close={close} />, 'top', 'center');

const norm = (x: string) => x.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();
function Board({ close }: { close: () => void }) {
  const [q, setQ] = useState('');
  const [vol, setVol] = useState(Math.round(settings.peek().boardVolume * 100));
  const here = call.value?.space ?? '';
  const ids = [...new Set([here, ...rail.value.flatMap((id) => folders.value.find((f) => f.id === id)?.ids ?? [id])])];
  const all = ids.map((id) => spaceOf(id)).filter((s): s is Space => s?.kind === 'community');
  const lists = all.map((s) => ({ s, list: (s.assets ?? []).filter((a) => a.kind === 'sound' && norm(a.name).includes(norm(q.trim()))) })).filter((x) => x.list.length);
  const mine = all.find((s) => s.id === here && has(s.perms, P.emoji)) ?? all.find((s) => has(s.perms, P.emoji));
  const any = all.some((s) => s.assets?.some((a) => a.kind === 'sound'));
  return (
    <div class="boardbox" role="group" aria-label={t('board.title')}>
      <header>
        <h3>{t('board.title')}</h3>
        {any && <span class="search-box"><Icon n="search" size={16} /><Input value={q} set={setQ} placeholder={t('search.title')} aria-label={t('search.title')} /></span>}
      </header>
      <div class="board-body">
        {lists.map(({ s, list }) => (
          <section key={s.id}>
            <h4>{s.name}</h4>
            <div class="sounds">{list.map((a) => (
              <button type="button" key={a.id} class={cx('sound', boardOn.value === a.id && 'on')} aria-pressed={boardOn.value === a.id} onClick={() => void playBoard(s.id, a.id).catch((e) => toast((e as Error).message === 'muted' ? t('board.muted') : why(e), 'bad'))}>
                <Icon n={boardOn.value === a.id ? 'square' : 'play'} size={15} /><span>{a.name}</span>
              </button>
            ))}</div>
          </section>
        ))}
        {!lists.length && <p class="picker-none">{t(any ? 'search.none' : mine ? 'board.noneMine' : 'board.none')}</p>}
        {!any && mine && <Btn small icon="plus" onClick={() => { close(); openCommunity(mine.id, 'assets'); }}>{t('asset.add.sound')}</Btn>}
      </div>
      {any && <footer><span>{t('board.volume')}</span><Slider value={vol} min={0} max={100} show={(x) => x + '%'} label={t('board.volume')} set={(x) => { setVol(x); boardVolume(x / 100); }} done={(x) => void changeSettings({ boardVolume: x / 100 })} /></footer>}
    </div>
  );
}
