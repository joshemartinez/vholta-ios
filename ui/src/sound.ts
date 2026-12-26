import { load, press, release, setPath, type SoundName } from 'button-sounds';
import { effect } from '@preact/signals';
import { settings } from './store';

export type KeySoundPack = 'hi75' | 'halo' | 'asus' | 'uhk';
export type MouseSoundPack = 'mx-master-3' | 'rival-3' | 'asus-mouse' | 'ergo-mx' | 'kvm-switch';

// The sounds come inside the app, never from the network
setPath('./sounds/btn');

export interface SoundConfig {
  relayAlertsEnabled: boolean;
  volume: number;
  keySoundsEnabled: boolean;
  keySoundPack: KeySoundPack;
  mouseSoundsEnabled: boolean;
  mouseSoundPack: MouseSoundPack;
  lofiSounds: boolean;
}

interface KeyboardPackMap {
  label: string;
  soft: SoundName;
  medium: SoundName;
  hard: SoundName;
  shift: SoundName;
  space: SoundName;
}

export const KEYBOARD_PACKS: Record<KeySoundPack, KeyboardPackMap> = {
  hi75: {
    label: 'HI75 Mechanical (Creamy)',
    soft: 'hi75-soft',
    medium: 'hi75-medium',
    hard: 'hi75-hard',
    shift: 'hi75-medium',
    space: 'hi75-space',
  },
  halo: {
    label: 'Halo Tactile (Punchy)',
    soft: 'halo-soft',
    medium: 'halo-soft',
    hard: 'halo-hard',
    shift: 'halo-shift',
    space: 'halo-space',
  },
  asus: {
    label: 'ASUS Mechanical (Clicky)',
    soft: 'asus-kbd-soft',
    medium: 'asus-kbd-medium',
    hard: 'asus-kbd-hard',
    shift: 'asus-kbd-medium',
    space: 'asus-kbd-space',
  },
  uhk: {
    label: 'UHK Split (Damped)',
    soft: 'uhk-soft',
    medium: 'uhk-medium',
    hard: 'uhk-medium',
    shift: 'uhk-medium',
    space: 'uhk-space',
  },
};

export const MOUSE_PACKS: { id: MouseSoundPack; label: string }[] = [
  { id: 'mx-master-3', label: 'MX Master 3 (Subtle)' },
  { id: 'rival-3', label: 'Rival 3 Mouse (Sharp)' },
  { id: 'asus-mouse', label: 'ASUS Mouse (Snappy)' },
  { id: 'ergo-mx', label: 'Ergo MX Switch (Deep)' },
  { id: 'kvm-switch', label: 'KVM Hardware Switch (Heavy)' },
];

class SoundEngine {
  private ctx: AudioContext | null = null;
  private cfg: SoundConfig = {
    relayAlertsEnabled: true,
    volume: 0.55,
    keySoundsEnabled: true,
    keySoundPack: 'hi75',
    mouseSoundsEnabled: true,
    mouseSoundPack: 'mx-master-3',
    lofiSounds: false,
  };
  private listenersAttached = false;
  private pressedKeys = new Map<string, SoundName>();
  private pointerDownSound: SoundName | null = null;

  configure(next: Partial<SoundConfig>): void {
    this.cfg = {
      ...this.cfg,
      ...next,
      volume: Math.max(0, Math.min(1, next.volume ?? this.cfg.volume)),
    };
    this.preloadActivePacks();
  }

  /** Preload active keyboard & mouse MP3 sprites so the very first press has zero latency. */
  preloadActivePacks(): void {
    if (this.cfg.keySoundsEnabled) {
      const pack = KEYBOARD_PACKS[this.cfg.keySoundPack] ?? KEYBOARD_PACKS.hi75;
      const unique = new Set<SoundName>([pack.soft, pack.medium, pack.hard, pack.shift, pack.space]);
      unique.forEach((name) => load(name));
    }
    if (this.cfg.mouseSoundsEnabled) {
      load(this.cfg.mouseSoundPack || 'mx-master-3');
    }
  }

  /** Attaches global keydown/keyup and pointerdown/pointerup tactile sound hooks once. */
  attachInputListeners(): void {
    if (this.listenersAttached) return;
    this.listenersAttached = true;

    window.addEventListener(
      'keydown',
      (e: KeyboardEvent) => {
        if (!this.cfg.keySoundsEnabled || this.cfg.volume <= 0.01) return;
        const sprite = this.resolveKeySprite(e);
        if (e.repeat) {
          // Subtle repeat press for held Backspace/Delete/Space/arrows, no stacked release
          if (e.code === 'Backspace' || e.code === 'Delete' || e.code === 'Space' || e.code.startsWith('Arrow')) {
            press(sprite, this.triggerOpts(0.75));
          }
          return;
        }
        if (this.pressedKeys.has(e.code)) return;
        this.pressedKeys.set(e.code, sprite);
        press(sprite, this.triggerOpts(1));
      },
      true,
    );

    window.addEventListener(
      'keyup',
      (e: KeyboardEvent) => {
        const sprite = this.pressedKeys.get(e.code);
        if (!sprite) return;
        this.pressedKeys.delete(e.code);
        if (!this.cfg.keySoundsEnabled || this.cfg.volume <= 0.01) return;
        release(sprite, this.triggerOpts(0.9));
      },
      true,
    );

    window.addEventListener(
      'pointerdown',
      (e: PointerEvent) => {
        if (!this.cfg.mouseSoundsEnabled || this.cfg.volume <= 0.01) return;
        // Skip drag-only empty titlebar area? Actually clicking anywhere feels great!
        if (e.pointerType === 'touch') return;
        const soundName: SoundName = this.cfg.mouseSoundPack || 'mx-master-3';
        this.pointerDownSound = soundName;
        press(soundName, this.triggerOpts(1));
      },
      true,
    );

    const handlePointerUp = () => {
      const soundName = this.pointerDownSound;
      if (!soundName) return;
      this.pointerDownSound = null;
      if (!this.cfg.mouseSoundsEnabled || this.cfg.volume <= 0.01) return;
      release(soundName, this.triggerOpts(0.9));
    };

    window.addEventListener('pointerup', handlePointerUp, true);
    window.addEventListener('pointercancel', handlePointerUp, true);

    window.addEventListener('blur', () => {
      this.pressedKeys.clear();
      this.pointerDownSound = null;
    });
  }

  private resolveKeySprite(e: KeyboardEvent): SoundName {
    const pack = KEYBOARD_PACKS[this.cfg.keySoundPack] ?? KEYBOARD_PACKS.hi75;
    if (e.code === 'Space') return pack.space;
    if (e.code === 'Enter' || e.code === 'NumpadEnter' || e.code === 'Backspace' || e.code === 'Escape' || e.code === 'Tab') {
      return pack.hard;
    }
    if (
      e.code === 'ShiftLeft' ||
      e.code === 'ShiftRight' ||
      e.code === 'ControlLeft' ||
      e.code === 'ControlRight' ||
      e.code === 'AltLeft' ||
      e.code === 'AltRight' ||
      e.code === 'CapsLock'
    ) {
      return pack.shift;
    }
    return Math.random() < 0.65 ? pack.soft : pack.medium;
  }

  private triggerOpts(scale: number) {
    const rate = 0.96 + Math.random() * 0.08;
    return {
      volume: Math.max(0.01, Math.min(1, this.cfg.volume * scale)),
      playbackRate: rate,
      lofi: this.cfg.lofiSounds,
    };
  }

  /** Audition helper for Settings "Test Key" button. */
  testKeyboard(packOverride?: KeySoundPack): void {
    const pack = KEYBOARD_PACKS[packOverride ?? this.cfg.keySoundPack] ?? KEYBOARD_PACKS.hi75;
    const seq: SoundName[] = [pack.soft, pack.medium, pack.space, pack.hard];
    seq.forEach((s, i) => {
      window.setTimeout(() => {
        press(s, this.triggerOpts(1));
        window.setTimeout(() => release(s, this.triggerOpts(0.9)), 65);
      }, i * 115);
    });
  }

  /** Audition helper for Settings "Test Click" button. */
  testMouse(packOverride?: MouseSoundPack): void {
    const s: SoundName = packOverride ?? this.cfg.mouseSoundPack ?? 'mx-master-3';
    press(s, this.triggerOpts(1));
    window.setTimeout(() => release(s, this.triggerOpts(0.9)), 80);
  }

  private ensureContext(): AudioContext | null {
    if (!this.cfg.relayAlertsEnabled || this.cfg.volume <= 0.01) return null;
    try {
      if (!this.ctx) {
        const AC = window.AudioContext || (window as unknown as { webkitAudioContext: typeof AudioContext }).webkitAudioContext;
        this.ctx = new AC();
      }
      if (this.ctx.state === 'suspended') {
        void this.ctx.resume();
      }
      return this.ctx;
    } catch {
      return null;
    }
  }

  /** Crisp subtle mechanical relay tick for incoming chat message. */
  playMessage(): void {
    const ctx = this.ensureContext();
    if (!ctx) return;
    const now = ctx.currentTime;
    const osc = ctx.createOscillator();
    const gain = ctx.createGain();
    osc.type = 'triangle';
    osc.frequency.setValueAtTime(520, now);
    osc.frequency.exponentialRampToValueAtTime(240, now + 0.045);
    gain.gain.setValueAtTime(0.08 * this.cfg.volume, now);
    gain.gain.exponentialRampToValueAtTime(0.001, now + 0.05);
    osc.connect(gain);
    gain.connect(ctx.destination);
    osc.start(now);
    osc.stop(now + 0.055);
  }

  /** Warm twin-tone CRT alert ping for @mentions and direct whispers. */
  playMention(): void {
    const ctx = this.ensureContext();
    if (!ctx) return;
    const now = ctx.currentTime;
    const freqs = [660, 880];
    freqs.forEach((f, idx) => {
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      const t0 = now + idx * 0.085;
      osc.type = 'sine';
      osc.frequency.setValueAtTime(f, t0);
      gain.gain.setValueAtTime(0.14 * this.cfg.volume, t0);
      gain.gain.exponentialRampToValueAtTime(0.001, t0 + 0.14);
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.start(t0);
      osc.stop(t0 + 0.15);
    });
  }

  /** A few notes in a row: [frequency, start, length] in seconds. */
  private notes(list: [number, number, number][], loud = 0.12, type: OscillatorType = 'sine'): void {
    const ctx = this.ensureContext();
    if (!ctx) return;
    for (const [f, at, len] of list) {
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      const t0 = ctx.currentTime + at;
      osc.type = type;
      osc.frequency.value = f;
      gain.gain.setValueAtTime(0.0001, t0);
      gain.gain.exponentialRampToValueAtTime(loud * Math.max(0.05, this.cfg.volume), t0 + 0.012);
      gain.gain.exponentialRampToValueAtTime(0.0001, t0 + len);
      osc.connect(gain).connect(ctx.destination);
      osc.start(t0);
      osc.stop(t0 + len + 0.02);
    }
  }
  joined = () => this.notes([[523, 0, 0.12], [784, 0.09, 0.18]]);
  left = () => this.notes([[659, 0, 0.12], [440, 0.09, 0.18]]);
  muted = (on: boolean) => this.notes(on ? [[392, 0, 0.09]] : [[587, 0, 0.09]], 0.09);

  private ringTimer = 0;
  /** The ring of a call, until stopRing. Outgoing calls sound softer. */
  ring(outgoing: boolean): void {
    this.stopRing();
    const once = () => (outgoing ? this.notes([[440, 0, 0.9], [480, 0, 0.9]], 0.05) : this.notes([[659, 0, 0.18], [784, 0.18, 0.18], [988, 0.36, 0.3], [784, 0.72, 0.18], [988, 0.9, 0.34]], 0.16, 'triangle'));
    once();
    this.ringTimer = window.setInterval(once, outgoing ? 3200 : 2400);
  }
  stopRing(): void {
    clearInterval(this.ringTimer);
    this.ringTimer = 0;
  }
}

export const sound = new SoundEngine();

effect(() => {
  const s = settings.value;
  if (s.volume === undefined) return;
  sound.configure({
    relayAlertsEnabled: s.sound, volume: s.volume, keySoundsEnabled: s.keySound, keySoundPack: s.keyPack as KeySoundPack,
    mouseSoundsEnabled: s.clicks, mouseSoundPack: s.clickPack as MouseSoundPack, lofiSounds: s.lofi,
  });
});
