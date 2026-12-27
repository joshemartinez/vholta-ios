// What only exists on phones, where the app around the page is written in Java (android/java) or in
// Swift (ios/Vholta)

interface Native {
  system?: 'ios';
  call(id: number, name: string, args: string): void;
  send(id: number, path: string, base64: string): void;
  ready(): void;
  bars(color: string, light: boolean): void;
  calling(on: boolean): void;
  badge?(count: number): void;
  allow(what: Allowance): void;
  allowed(what: Allowance): boolean;
  share(text: string): void;
  scan?(id: number, prefix: string, text: string, cancel: string, other: string): void;
}
export type Allowance = 'bluetooth' | 'notices' | 'battery' | 'noticeSettings';

/** Undefined on a computer. */
export const phone = (window as any).VholtaPhone as Native | undefined;
export const ios = phone?.system === 'ios';

const waiting = new Map<number, { ok: (v: any) => void; no: (e: Error) => void }>();
let next = 1;
const later = <T>(start: (id: number) => void) => new Promise<T>((ok, no) => {
  waiting.set(next, { ok, no });
  start(next++);
});

/** What the app tells the page. */
export const hooks = {
  /** The button to go back. It tells whether there was something to close. */
  back: (): boolean => false,
  /** Whether Vholta is on the screen. */
  seen: (_on: boolean): void => undefined,
  systemCall: async (_action: string, _space: string): Promise<boolean> => false,
};

export function join(events: (batch: any[]) => void): void {
  if (!phone) return;
  (window as any).__vholta = {
    done(id: number, ok: boolean, value: any) {
      const w = waiting.get(id);
      waiting.delete(id);
      if (ok) w?.ok(value);
      else w?.no(new Error(String(value).trim()));
    },
    events,
    back: () => hooks.back(),
    seen: (on: boolean) => hooks.seen(on),
    systemCall: (action: string, space: string) => hooks.systemCall(action, space),
    quit: () => void phoneCall('WinQuit'),
  };
  phone.ready();
}

export const phoneCall = <T>(name: string, ...args: unknown[]) => later<T>((id) => phone!.call(id, name, JSON.stringify(args)));

export function scanCamera(prefix: string, text: string, cancel: string, other: string): Promise<string> {
  return later((id) => phone!.scan!(id, prefix, text, cancel, other));
}

export async function phoneSend(path: string, piece?: Blob): Promise<string> {
  let text = '';
  if (piece) {
    const url = await new Promise<string>((ok, no) => {
      const r = new FileReader();
      r.onload = () => ok(r.result as string);
      r.onerror = () => no(new Error('no_file'));
      r.readAsDataURL(piece);
    });
    text = url.slice(url.indexOf(',') + 1);
  }
  return later<string>((id) => phone!.send(id, path, text));
}

if (phone) document.documentElement.dataset.phone = phone.system ?? '';

// Safari does not tell when something is touched for long, and enlarges the page to write in small letters.
if (ios) {
  document.querySelector('meta[name=viewport]')?.setAttribute('content', 'width=device-width, initial-scale=1, maximum-scale=1');
  let wait = 0, x = 0, y = 0, opened = false;
  addEventListener('touchstart', (e) => {
    clearTimeout(wait);
    opened = false;
    const at = e.touches[0], on = e.target as Element;
    if (e.touches.length > 1 || on.closest('input,textarea,video')) return;
    x = at.clientX;
    y = at.clientY;
    wait = window.setTimeout(() => {
      opened = !on.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: x, clientY: y }));
    }, 480);
  }, { passive: true });
  addEventListener('touchmove', (e) => { if (Math.hypot(e.touches[0].clientX - x, e.touches[0].clientY - y) > 10) clearTimeout(wait); }, { passive: true });
  addEventListener('touchcancel', () => clearTimeout(wait));
  addEventListener('touchend', (e) => {
    clearTimeout(wait);
    if (opened && e.cancelable) e.preventDefault(); // or it would also count as a touch on the menu
  }, { passive: false });
}
