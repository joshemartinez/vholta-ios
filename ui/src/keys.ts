import { api } from './api';
import { hooks, ios, phone } from './phone';
import { channelOf, closeMembers, dms, drawer, go, goBack, goForward, online, orderedChannels, peekSpace, rail, folders, roomOf, side, unreadOf, vault, view } from './store';
import { sound } from './sound';
import { anyLayer, closeLayers, closeTop } from './ui/kit';
import { askCreate } from './ui/places';
import { reader } from './ui/reader';
import { openSettings } from './ui/settings';
import { openSwitcher } from './ui/switcher';
import { toggleDeaf, toggleMute } from './voice';

interface Stop { space: string; ch: string; hot: boolean }
function stops(): Stop[] {
  const s = peekSpace(view.peek().space);
  if (s?.kind === 'community') return orderedChannels(s).filter((c) => c.type !== 'category').map((c) => ({ space: s.id, ch: c.id, hot: !!c.n }));
  return dms.peek().map((d) => ({ space: d.id, ch: 'dm', hot: unreadOf(d).dot }));
}
function step(by: number, hot: boolean): void {
  const v = view.peek();
  const list = stops();
  const at = list.findIndex((x) => x.space === v.space && x.ch === v.ch);
  for (let i = 1; i <= list.length; i++) {
    const x = list[(at + by * i + list.length * 2 + (at < 0 && by < 0 ? 1 : 0)) % list.length];
    if (x && (!hot || x.hot)) return go(x);
  }
}
function stepSpace(by: number): void {
  const ids = ['', ...rail.peek().flatMap((id) => folders.peek().find((f) => f.id === id)?.ids ?? [id]).filter((id) => peekSpace(id))];
  const now = peekSpace(view.peek().space)?.kind === 'community' ? view.peek().space : '';
  const next = ids[(ids.indexOf(now) + by + ids.length) % ids.length];
  go(next ? { space: next } : { page: 'friends' });
}

window.addEventListener('keydown', (e) => {
  if (ios || !online.peek()) return;
  const k = e.key.toLowerCase();
  const ctrl = e.ctrlKey || e.metaKey;
  const done = (fn: () => void) => { e.preventDefault(); fn(); };
  if (ctrl && !e.shiftKey && !e.altKey) {
    if (k === 'k') return done(() => { closeLayers(); openSwitcher(); });
    if (k === ',') return done(() => { closeLayers(); openSettings(); });
    if (k === '/') return done(() => { closeLayers(); openSettings('keys'); });
    if (k === 'f') return done(() => { const el = document.querySelector<HTMLInputElement>('.top-search input'); if (el?.offsetParent) el.focus(); else if (view.peek().space) side.value = 'search'; });
    if (k === 'r' || k === 'p') return e.preventDefault(); // the window is not a web page
  }
  if (ctrl && e.shiftKey) {
    if (k === 'm') return done(toggleMute);
    if (k === 'd') return done(toggleDeaf);
    if (k === 'l' && vault.peek().password) return done(() => void api.lock());
    if (k === 'n') return done(() => { closeLayers(); askCreate(); });
  }
  if (anyLayer()) return;
  if (e.altKey) {
    const by = e.key === 'ArrowDown' ? 1 : e.key === 'ArrowUp' ? -1 : 0;
    if (by) return done(() => (ctrl ? stepSpace(by) : step(by, e.shiftKey)));
    if (e.key === 'ArrowLeft') return done(goBack);
    if (e.key === 'ArrowRight') return done(goForward);
  }
  if (e.key === 'Escape' && !e.defaultPrevented) {
    const v = view.peek();
    if (side.peek()) return void (side.value = '');
    const s = peekSpace(v.space);
    if (s && channelOf(s, v.ch)) {
      reader.read(s.id, v.ch);
      const r = roomOf(v.space, v.ch);
      r.readAt = 0;
      r.msgs.value = r.msgs.peek().slice();
      document.querySelector('.msgs')?.scrollTo({ top: 1e9 });
    }
  }
});
document.addEventListener('contextmenu', (e) => { // only where there is something to copy or paste
  if (!e.defaultPrevented && !(e.target as Element).closest('input,textarea') && !getSelection()?.toString()) e.preventDefault();
});
window.addEventListener('mouseup', (e) => { if (e.button === 3) goBack(); if (e.button === 4) goForward(); });
for (const ev of ['dragover', 'drop'] as const) window.addEventListener(ev, (e) => { if (!e.defaultPrevented) e.preventDefault(); });
sound.attachInputListeners();

hooks.back = () => {
  if (closeTop() || closeMembers()) return true;
  if (side.peek()) { side.value = ''; return true; }
  if (drawer.peek() || !matchMedia('(max-width: 760px)').matches || !online.peek()) return false;
  drawer.value = true; // from a conversation to the list of them
  return true;
};
if (phone) {
  let x = 0, y = 0;
  addEventListener('touchstart', (e) => {
    x = e.touches[0].clientX;
    y = e.touches[0].clientY;
    if (e.touches.length !== 1 || (e.target as Element).closest('input,textarea,.slider,pre,.modal-back,.emo-tabs,.menu-back,.pop-back,.panel,.stage,video')) x = NaN;
    if (ios && !drawer.peek() && x > 28) x = NaN;
  }, { passive: true });
  addEventListener('touchend', (e) => {
    const dx = e.changedTouches[0].clientX - x, dy = Math.abs(e.changedTouches[0].clientY - y);
    if (Math.abs(dx) > 70 && dy < 50 && !anyLayer() && !getSelection()?.toString()) drawer.value = dx > 0;
  }, { passive: true });
}
