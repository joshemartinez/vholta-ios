import { signal } from '@preact/signals';
import { useEffect, useRef, useState } from 'preact/hooks';
import { t, tn, type Key } from '../i18n';
import { last, turn } from '../last';
import { phone } from '../phone';
import { bootInfo, fatal, friends, online, ready, settings, spaceIds, tor, vault } from '../store';
import { look } from '../theme';
import type { Look } from '../types';
import { cx } from './kit';
import { BareBar } from './shell';
import { incomingCall } from '../voice';

// What is seen while Vholta opens. Each look has its own. The app is already being drawn behind it.

export const curtain = signal<'down' | 'rising' | 'up'>('down');
function raise(): void {
  if (curtain.peek() !== 'down') return;
  curtain.value = 'rising';
  setTimeout(() => (curtain.value = 'up'), 340);
}

const SPIN = 1200; // one turn of the ring, as in splash.css
const lasts: Record<Look, number> = { vholta: 2 * SPIN, modern: 3300, retro: 2900, irc: 2900 };
const still = () => document.hidden || settings.peek().motion === false || matchMedia('(prefers-reduced-motion: reduce)').matches;

const tips: Key[] = ['tip.server', 'tip.away', 'tip.near', 'tip.sure', 'tip.rescue', 'tip.devices', 'tip.keys', ...(phone ? [] : ['tip.jump', 'tip.drop', 'tip.edit'] as Key[])];
const tip = tips[turn() % tips.length];

export function Splash() {
  // The first time nobody knows which look it is until Go answers.
  const [known, setKnown] = useState(!!last);
  useEffect(() => {
    const id = setTimeout(() => setKnown(true), 1500);
    return () => clearTimeout(id);
  }, []);
  return (
    <div class={cx('shell boot', curtain.value === 'rising' && 'off')} role="status" aria-label={t('boot.label')}>
      <BareBar quiet />
      {(known || ready.value) && <Act key={look.value} look={look.value} />}
    </div>
  );
}

let since = 0; // when something was first seen, in case the look changes on the way

function Act({ look: l }: { look: Look }) {
  const [part, setPart] = useState(0); // of 1, in steps of the bar
  const [slow, setSlow] = useState(false);
  const skip = useRef(false);
  useEffect(() => {
    const start = performance.now();
    since ||= start;
    const all = still() || start - since > 2500 ? 700 : lasts[l];
    const id = setInterval(() => {
      const past = performance.now() - start;
      if (fatal.peek() || incomingCall.peek()) return raise();
      const done = ready.peek();
      const pace = Math.min(1, past / (all - 200));
      const real = done ? 1 : 0.12 + 0.55 * (1 - Math.exp(-past / 2500));
      setPart(Math.round(24 * Math.min(pace * pace * (3 - 2 * pace), real)) / 24);
      setSlow(!done && past > 6000);
      // The ring always closes before it leaves.
      if (done && (skip.current || past >= all && (l !== 'vholta' || still() || past % SPIN < 120))) raise();
    }, 40);
    const pass = (e: Event) => { skip.current = true; if (e.type === 'keydown') { e.preventDefault(); e.stopPropagation(); } };
    const click = (e: Event) => (e.target as Element).closest?.('.boot-stage') && pass(e);
    window.addEventListener('keydown', pass, true);
    window.addEventListener('pointerdown', click, true);
    return () => { clearInterval(id); window.removeEventListener('keydown', pass, true); window.removeEventListener('pointerdown', click, true); };
  }, []);
  const words = <p class="boot-tip" key={String(slow)}>{t(slow ? 'boot.slow' : tip)}</p>;
  return (
    <div class="boot-stage" aria-hidden="true">
      {l === 'vholta' ? <Rings /> : l === 'modern' ? <Lockup /> : l === 'retro' ? <Meter part={part} /> : <Motd part={part} />}
      {words}
    </div>
  );
}

// The mark, in pieces that can move
const OUTER = 'M817.09 717.78A368 368 0 1 1 836.92 339.23';
const INNER = ['M270.65 592.75A254.5 254.5 0 0 1 736.71 392.52', 'M722.99 654.31A254.5 254.5 0 0 1 291.6 639.25'];
const BAR = 'M236 582.5L548 582.5L692 726.5';
const HEAD = 'M329 496A184 184 0 0 1 696 512A184 184 0 0 1 672 598C661 612 643 611 631 599L562 530C554 522 545 518 534 518L348 518C334 518 327 509 329 496Z';
const Eyes = () => <g class="b-look"><g class="b-blink"><rect x="466" y="403" width="45" height="79" rx="22.5" /><rect x="582" y="403" width="45" height="79" rx="22.5" /></g></g>;

/** Vholta: the ring goes round and the eyes follow its opening. */
const Rings = () => (
  <svg class="boot-rings" viewBox="72 72 880 880">
    <clipPath id="b-in"><circle cx="512" cy="512" r="285" /></clipPath>
    <path class="b-outer" d={OUTER} />
    <g class="b-inner">{INNER.map((d) => <path key={d} d={d} />)}<path d={BAR} clip-path="url(#b-in)" /></g>
    <path class="b-head" d={HEAD} />
    <g class="b-eyes"><Eyes /></g>
  </svg>
);

/** Modern: both rings turn until they fit, and the name comes out from behind. */
const Lockup = () => (
  <svg class="boot-lockup" viewBox="0 0 3617 1024">
    <defs>
      <linearGradient id="b-metal" x1="180" y1="100" x2="820" y2="920" gradientUnits="userSpaceOnUse"><stop offset="0" class="b-m1" /><stop offset=".42" class="b-m2" /><stop offset=".78" class="b-m3" /><stop offset="1" class="b-m4" /></linearGradient>
      <linearGradient id="b-name" x1="1213" y1="120" x2="3000" y2="1500" gradientUnits="userSpaceOnUse"><stop offset="0" class="b-m1" /><stop offset=".42" class="b-m2" /><stop offset=".9" class="b-m3" /></linearGradient>
      <clipPath id="b-in"><circle cx="512" cy="512" r="285" /></clipPath>
      <mask id="b-mark" maskUnits="userSpaceOnUse" x="0" y="0" width="1024" height="1024">
        <g fill="none" stroke="#fff" stroke-width="61">
          <path class="b-outer" d={OUTER} stroke-width="80" />
          <g class="b-inner">{INNER.map((d) => <path key={d} d={d} />)}</g>
          <g clip-path="url(#b-in)"><path class="b-bar" d={BAR} /></g>
        </g>
        <g class="b-tilt"><path d={HEAD} fill="#fff" /><Eyes /></g>
      </mask>
    </defs>
    <text class="b-name" x="1213" y="778" textLength="2300" fill="url(#b-name)">Vholta</text>
    <g class="b-slide"><rect width="1024" height="1024" fill="url(#b-metal)" mask="url(#b-mark)" /></g>
  </svg>
);

/** Retro: the wordmark locks in, light runs over it and the meter fills. */
const Meter = ({ part }: { part: number }) => {
  const lit = Math.round(part * 24);
  return (
    <>
      <div class="boot-word"><img src="./logos/vholta-wordmark.png" alt="" draggable={false} /><i /></div>
      <div class="boot-meter">{Array.from({ length: 24 }, (_, i) => <i key={i} class={cx(i < lit && 'lit', i === lit - 1 && lit < 24 && 'hot')} />)}</div>
    </>
  );
};

// Seven rows of seven cells for each letter
const LETTERS: Record<string, string> = {
  V: '1100011 1100011 1100011 1100011 0110110 0011100 0001000', H: '1100011 1100011 1100011 1111111 1100011 1100011 1100011', O: '0111110 1100011 1100011 1100011 1100011 1100011 0111110',
  L: '1100000 1100000 1100000 1100000 1100000 1100000 1111111', T: '1111111 0011100 0011100 0011100 0011100 0011100 0011100', A: '0011100 0110110 1100011 1100011 1111111 1100011 1100011',
};
const cells = [...'VHOLTA'].flatMap((c, n) => LETTERS[c].split(' ').flatMap((row, y) => [...row].flatMap((on, x) => on === '1' ? [`M${(n * 8 + x) * 10} ${y * 12}h10v9h-10z`] : []))).join('');

/** IRC: what a server says when somebody comes in. */
function Motd({ part }: { part: number }) {
  const v = vault.value, done = ready.value, net = tor.value;
  const talks = spaceIds.value.length, pals = friends.value.filter((f) => f.state === 'friend').length;
  const count = [talks && tn('boot.spaces', talks), pals && tn('boot.friends', pals)].filter(Boolean).join(', ');
  const who = !done ? '' : v.new ? t('boot.new') : v.locked ? t('boot.locked') : count;
  const lines: [string, string][] = [[t('boot.data'), done ? t('boot.done') : '']];
  if (who && part > 0.3) lines.push([who, online.value ? t('boot.done') : '']);
  if (online.value && part > 0.6) lines.push([t('boot.net'), !settings.value.tor || net.bootstrapped ? t('boot.done') : `Tor ${Math.round(net.progress)} %`]);
  const full = Math.round(part * 24);
  return (
    <div class="boot-motd">
      <svg viewBox="0 0 470 81" shape-rendering="crispEdges"><path d={cells} /></svg>
      <p class="boot-ver">{bootInfo.value ? `Vholta ${bootInfo.value.version}` : 'Vholta'}</p>
      <div class="boot-lines">{lines.map(([what, end]) => <p key={what}><span>*** {what}</span><i /><b>{end}</b></p>)}</div>
      <p class="boot-bar">[{'#'.repeat(full)}{'.'.repeat(24 - full)}] {String(Math.round(part * 100)).padStart(3, '\u2007')} %</p>
    </div>
  );
}
