import { batch, computed, effect, signal, type Signal } from '@preact/signals';
import { phone } from './phone';
import { api, listen, type Ev } from './api';
import { last } from './last';
import type {
  Board, Boot, ChannelView, Device, Folder, Friend, LinkInfo, Member, Msg, Nearby, Net, NodeView, Profile, Reach, Settings, Snapshot, Space, TorState, UIState,
  Thread, User, VaultState, Version, VoiceUser,
} from './types';
import { P } from './types';

export const dmCh = 'dm';

export const ready = signal(false); // Boot answered
export const fatal = signal('');
export const vault = signal<VaultState>({ new: true, locked: false, password: false, pin: 0, panic: false });
const withStyle = (s: Settings): Settings => !phone && (s.style === 'retro' || s.style === 'irc') ? s : { ...s, style: 'vholta' };
export const settings = signal<Settings>(withStyle({ style: 'vholta', theme: 'kordus', appearance: 'dark', language: '', fontSize: 15, ...last } as Settings));
export const bootInfo = signal<Boot | null>(null);
export const online = signal(false); // the engine is running and its snapshot is here

export const me = signal('');
export const rail = signal<string[]>([]);
export const folders = signal<Folder[]>([]);
export const spaceIds = signal<string[]>([]);
export const friends = signal<Friend[]>([]);
export const net = signal<Net>({ port: 0, links: [], around: 0, mail: 0, pending: 0, near: 0, kept: 0, keptBytes: 0, relayed: 0, saved: 0 });
export const policy = signal('all');
export const voice = signal<Record<string, VoiceUser[]>>({});
export const boards = signal<Board[]>([]);
export const progress = signal<Record<string, { state: string; p: number }>>({});
export const profile = signal<Profile>({ name: '' });
export const needName = signal(false);
export const tor = signal<TorState>({ running: false, bootstrapped: false, progress: 0, summary: '', binaryFound: false, bridgesAvailable: false });
export const reach = signal<Reach>({ enabled: false, probing: false, localPort: 0, upnp: false, cgnat: false, manual: false });
export const nearby = signal<Nearby>({
  lan: false, bt: false, btHardware: false, btOn: false, btScanning: false, btAnnounced: false, people: [], strangers: 0, things: [],
});
export const devices = signal<Device[]>([]);
export const nodes = signal<NodeView[]>([]);
export const versions = signal<Version[]>([]);
export const held = signal<Record<string, number>>({}); // files of ours that others keep for whoever is away
export const typing = signal<Record<string, Record<string, number>>>({});
export const syncing = signal<Record<string, number>>({});

export const emptyUI = (): UIState => ({
  last: {}, closed: {}, drafts: {}, emojis: [], members: true, volumes: {}, view: { space: '', ch: '', page: 'friends' }, seenTour: false, tabs: [], side: 0,
  gifs: [], stickers: [], panel: 420, picker: 'emoji',
});
export const ui = signal<UIState>(emptyUI());

// People and spaces have one signal each, so a change only redraws what shows it.

const users = new Map<string, Signal<User>>();
const spaces = new Map<string, Signal<Space | null>>();

export const shortTag = (id: string) => '#' + id.slice(0, 6).toUpperCase();

export function userSig(id: string): Signal<User> {
  let s = users.get(id);
  if (!s) {
    s = signal<User>({ id, name: '', tag: shortTag(id), status: 'offline' });
    users.set(id, s);
  }
  return s;
}
export const userOf = (id: string): User => userSig(id).value;
export const allUsers = () => [...users.values()].map((s) => s.peek());

export function spaceSig(id: string): Signal<Space | null> {
  let s = spaces.get(id);
  if (!s) {
    s = signal<Space | null>(null);
    spaces.set(id, s);
  }
  return s;
}
export const spaceOf = (id: string): Space | null => spaceSig(id).value;
export const peekSpace = (id: string): Space | null => spaceSig(id).peek();
export const allSpaces = (): Space[] => spaceIds.value.map((id) => spaceOf(id)).filter((s): s is Space => !!s);

/** A room is a channel ("ch") or one of its threads ("ch/first message"). */
export const splitRoom = (room = ''): [string, string] => { const i = room.indexOf('/'); return i < 0 ? [room, ''] : [room.slice(0, i), room.slice(i + 1)]; };
export const roomOfMsg = (m: Msg): string => (m.th ? m.ch + '/' + m.th : m.ch);
export const roomOfThread = (x: Thread): string => x.ch + '/' + x.id;
/** The channel of a room. */
export const channelOf = (s: Space | null, room: string): ChannelView | undefined => { const [ch] = splitRoom(room); return s?.channels.find((c) => c.id === ch); };
export const memberOf = (s: Space | null, user: string): Member | undefined => s?.members.find((m) => m.id === user);

const roleRank = (s: Space, m?: Member) =>
  (m?.roles ?? []).map((id) => s.roles.find((r) => r.id === id)).filter((r) => !!r).sort((a, b) => b!.pos - a!.pos) as Space['roles'];

/** The name shown for someone in a place: nickname, then our note, then their own name. */
export function nameOf(id: string, s?: Space | null): string {
  const m = s ? memberOf(s, id) : undefined;
  if (m?.nick) return m.nick;
  const u = userOf(id);
  return u.name || u.tag;
}
/** A chosen color, kept readable on light themes. */
export const inkOf = (c: string) => `color-mix(in srgb, ${c} var(--name, 100%), var(--tx0))`;
export function colorOf(id: string, s?: Space | null): string | undefined {
  if (!s || s.kind !== 'community') return undefined;
  const c = roleRank(s, memberOf(s, id)).find((r) => r.color)?.color;
  return c && inkOf(c);
}
export const rolesOf = (s: Space, m?: Member) => roleRank(s, m);

export const has = (perms: number, p: number) => (perms & P.admin) !== 0 || (perms & p) === p;
export function rankOf(s: Space, id: string): number {
  if (s.owner === id) return 1e9;
  return roleRank(s, memberOf(s, id))[0]?.pos ?? 0;
}
/** Whether we may act on someone: kick, ban, change roles… */
export const above = (s: Space, id: string) => id !== me.value && rankOf(s, me.value) > rankOf(s, id);

export const friendOf = (id: string) => friends.value.find((f) => f.id === id);
/** Whether we compared safety numbers with someone. */
export const sureOf = (id: string) => !!friendOf(id)?.sure;
export const isBlocked = (id: string) => friendOf(id)?.state === 'blocked';

export const linkOf = (id: string): LinkInfo | undefined => net.value.links.find((l) => l.user === id);

/** The people we are connected with: each one once, without our own devices and nodes. */
export const linked = computed(() => {
  const seen = new Set([me.value, ...nodes.value.map((n) => n.id)]);
  return net.value.links.filter((l) => !seen.has(l.user) && !!seen.add(l.user));
});
/** Whose link it is, also when it is a device or a node of ours. */
export function linkLabel(l: LinkInfo): string {
  if (l.user === me.value) return devices.value.find((d) => d.id === l.device)?.name ?? nameOf(l.user);
  return nodes.value.find((n) => n.id === l.user)?.name ?? nameOf(l.user);
}

export const dms = computed(() =>
  allSpaces().filter((s) => s.kind !== 'community' && !s.hidden && !s.request && !s.joining).sort((a, b) => (b.last || b.created || 0) - (a.last || a.created || 0)));
export const requests = computed(() => allSpaces().filter((s) => s.request));
export const incoming = computed(() => friends.value.filter((f) => f.state === 'in'));

export const isMuted = (s: Space) => !!s.mute && (s.mute < 0 || s.mute > Date.now());
export const levelOf = (s: Space, c?: ChannelView): string => {
  if (isMuted(s)) return 'none';
  return c?.notify || s.notify || (s.kind === 'community' ? 'mentions' : 'all');
};
/** Unread dot and red number of a place. */
export function unreadOf(s: Space): { dot: boolean; pings: number } {
  let dot = false;
  let pings = 0;
  for (const c of s.channels) {
    if (c.type === 'category') continue;
    const level = levelOf(s, c);
    if (c.n && level !== 'none') dot = true;
    pings += level === 'none' && s.kind !== 'community' ? 0 : c.pings ?? 0;
    for (const x of c.threads ?? []) {
      if (x.notify === 'none' || isMuted(s)) continue;
      if (x.unread) dot = true;
      pings += x.pings ?? 0;
    }
  }
  return { dot, pings };
}
export const totalPings = computed(() =>
  allSpaces().reduce((n, s) => n + (s.request ? 0 : unreadOf(s).pings), 0) + incoming.value.length + requests.value.length);

// Messages of each channel

export const roomKey = (space: string, ch: string) => space + '/' + ch;

export class Room {
  msgs = signal<Msg[]>([]);
  older = signal(false);
  newer = signal(false);
  loaded = signal(false);
  error = signal('');
  /** Bumped when the list was replaced, so the view knows where to go. */
  jump = signal<{ id: string; n: number }>({ id: '', n: 0 });
  readAt = 0;
  want = ''; // message to show when the channel opens
  private busy: Promise<void> | null = null;

  constructor(readonly space: string, readonly ch: string) {}

  load(dir: '' | 'around' = '', id = ''): Promise<void> {
    return this.run(async () => {
      const p = await api.messages(this.space, this.ch, dir, id, 50);
      batch(() => {
        this.msgs.value = p.msgs ?? [];
        this.older.value = p.older;
        this.newer.value = p.newer;
        if (!this.loaded.peek() || dir === '') this.readAt = p.readAt;
        this.loaded.value = true;
        this.jump.value = { id, n: this.jump.peek().n + 1 };
      });
    });
  }

  more(dir: 'before' | 'after'): Promise<void> {
    if (this.busy) return this.busy;
    const list = this.msgs.peek();
    if (!list.length || (dir === 'before' ? !this.older.peek() : !this.newer.peek())) return Promise.resolve();
    return this.run(async () => {
      const p = await api.messages(this.space, this.ch, dir, dir === 'before' ? list[0].id : list[list.length - 1].id, 50);
      const now = this.msgs.peek();
      const known = new Set(now.map((m) => m.id));
      const fresh = (p.msgs ?? []).filter((m) => !known.has(m.id));
      batch(() => {
        if (dir === 'before') {
          let next = [...fresh, ...now];
          if (next.length > 300) {
            next = next.slice(0, 250);
            this.newer.value = true;
          }
          this.msgs.value = next;
          this.older.value = p.older;
        } else {
          let next = [...now, ...fresh];
          if (next.length > 300) {
            next = next.slice(-250);
            this.older.value = true;
          }
          this.msgs.value = next;
          this.newer.value = p.newer;
        }
      });
    });
  }

  private run(fn: () => Promise<void>): Promise<void> {
    const job = (this.busy ?? Promise.resolve()).then(fn).then(
      () => void (this.error.value = ''),
      (e) => void (this.error.value = String(e?.message ?? e)),
    ).finally(() => {
      if (this.busy === job) this.busy = null;
    });
    this.busy = job;
    return job;
  }

  put(m: Msg): void {
    if (!this.loaded.peek()) return;
    const list = this.msgs.peek();
    const i = list.findIndex((x) => x.id === m.id);
    if (i >= 0) {
      const next = list.slice();
      next[i] = m;
      this.msgs.value = next;
      return;
    }
    let at = list.length;
    while (at > 0 && (list[at - 1].at > m.at || (list[at - 1].at === m.at && list[at - 1].id > m.id))) at--;
    if (at === 0 && list.length && this.older.peek()) return;
    if (at === list.length && this.newer.peek()) return;
    this.msgs.value = [...list.slice(0, at), m, ...list.slice(at)];
  }

  drop(ids: Set<string>): void {
    const list = this.msgs.peek();
    if (list.some((m) => ids.has(m.id))) this.msgs.value = list.filter((m) => !ids.has(m.id));
  }
}

const rooms = new Map<string, Room>();
export function roomOf(space: string, ch: string): Room {
  const k = roomKey(space, ch);
  let r = rooms.get(k);
  if (!r) {
    r = new Room(space, ch);
    rooms.set(k, r);
    if (rooms.size > 40) {
      const old = [...rooms.keys()].find((x) => x !== k && x !== roomKey(view.peek().space, view.peek().ch) && x !== threadKey());
      if (old) rooms.delete(old);
    }
  }
  return r;
}

// Where we are

export interface View { space: string; ch: string; page: string }
export const view = signal<View>({ space: '', ch: '', page: 'friends' });
export const side = signal<'' | 'search' | 'pins' | 'thread' | 'threads'>(''); // right panel in place of the members
/** The thread in the panel. */
export const thread = signal<{ space: string; room: string } | null>(null);
const threadKey = () => { const x = thread.peek(); return x && side.peek() === 'thread' ? roomKey(x.space, x.room) : ''; };
/** Opens a thread next to its channel, at a message if there is one. */
export function openThread(space: string, room: string, msg = ''): void {
  const [ch] = splitRoom(room);
  const v = view.peek();
  if (v.space !== space || v.ch !== ch) go({ space, ch });
  const same = threadKey() === roomKey(space, room);
  if (msg) {
    const r = roomOf(space, room);
    if (!same) r.want = msg;
    else if (r.msgs.peek().some((m) => m.id === msg)) r.jump.value = { id: msg, n: r.jump.peek().n + 1 };
    else void r.load('around', msg);
  }
  batch(() => {
    if (!same) thread.value = { space, room };
    side.value = 'thread';
    membersOver.value = false;
    drawer.value = false;
  });
}
export const drawer = signal(false); // left side in narrow windows
effect(() => { if (drawer.value) (document.activeElement as HTMLElement | null)?.blur(); }); // the keyboard of a phone would cover it
const tight = window.matchMedia('(max-width: 960px)');
const narrow = signal(tight.matches);
const membersOver = signal(false); // the members, above the chat in narrow windows
tight.addEventListener('change', () => (narrow.value = tight.matches));
export const membersShown = computed(() => (narrow.value ? membersOver.value : ui.value.members));
export function toggleMembers(): void {
  const on = !!side.peek() || !membersShown.peek();
  side.value = '';
  if (narrow.peek()) membersOver.value = on;
  else patchUI({ members: on });
}

/** Tells whether they were over the chat. */
export function closeMembers(): boolean {
  const was = narrow.peek() && membersOver.peek();
  membersOver.value = false;
  return was;
}

const past: View[] = [];
const future: View[] = [];

export function go(v: Partial<View>, record = true, keepDrawer = false): void {
  const from = view.peek();
  const next: View = { space: v.space ?? '', ch: v.ch ?? '', page: v.page ?? '' };
  if (next.space && !next.ch) {
    const s = peekSpace(next.space);
    if (s?.kind === 'community') next.ch = startChannel(s);
    else next.ch = dmCh;
  }
  if (!next.space && !next.page) next.page = 'friends';
  if (next.space === from.space && next.ch === from.ch && next.page === from.page) {
    if (!keepDrawer) drawer.value = false;
    return;
  }
  if (record) {
    past.push(from);
    if (past.length > 50) past.shift();
    future.length = 0;
  }
  batch(() => {
    view.value = next;
    if (!keepDrawer) drawer.value = false;
    membersOver.value = false;
    if (side.peek() !== 'search') side.value = '';
    if (next.space && next.ch) {
      const k = roomKey(next.space, next.ch);
      const tabs = ui.peek().tabs.filter((t) => t !== k);
      patchUI({ last: { ...ui.peek().last, [next.space]: next.ch }, view: next, tabs: [k, ...tabs].slice(0, 12) });
    } else patchUI({ view: next });
  });
}
export function goBack(): void {
  const v = past.pop();
  if (v) {
    future.push(view.peek());
    go(v, false);
  }
}
export function goForward(): void {
  const v = future.pop();
  if (v) {
    past.push(view.peek());
    go(v, false);
  }
}

export function startChannel(s: Space): string {
  const last = ui.peek().last[s.id];
  if (last && channelOf(s, last)) return last;
  return orderedChannels(s).find((c) => c.type === 'text' || c.type === 'forum')?.id ?? '';
}

export function openAt(space: string, ch: string, msg = ''): void {
  if (splitRoom(ch)[1]) return openThread(space, ch, msg);
  const v = view.peek();
  if (!msg) return go({ space, ch });
  if (v.space === space && v.ch === ch) {
    const r = roomOf(space, ch);
    if (r.msgs.peek().some((m) => m.id === msg)) r.jump.value = { id: msg, n: r.jump.peek().n + 1 };
    else void r.load('around', msg);
    drawer.value = false;
    return;
  }
  roomOf(space, ch).want = msg;
  go({ space, ch });
}

/** Channels as shown: without category first, then each category with its own. */
export function orderedChannels(s: Space): ChannelView[] {
  const by = (a: ChannelView, b: ChannelView) => (a.type === 'voice' ? 1 : 0) - (b.type === 'voice' ? 1 : 0) || a.pos - b.pos || (a.id < b.id ? -1 : 1);
  const out = s.channels.filter((c) => c.type !== 'category' && !c.parent).sort(by);
  for (const cat of s.channels.filter((c) => c.type === 'category').sort(by)) out.push(cat, ...s.channels.filter((c) => c.parent === cat.id).sort(by));
  return out;
}

let uiTimer = 0;
export function patchUI(p: Partial<UIState>): void {
  ui.value = { ...ui.peek(), ...p };
  clearTimeout(uiTimer);
  uiTimer = window.setTimeout(saveUI, 700);
}
function saveUI(): void {
  clearTimeout(uiTimer);
  uiTimer = 0;
  if (online.peek()) void api.saveUI(ui.peek()).catch(() => undefined);
}
window.addEventListener('blur', () => uiTimer && saveUI());

export async function changeSettings(p: Partial<Settings>): Promise<void> {
  if (p.bluetooth) phone?.allow('bluetooth');
  if (p.notify) phone?.allow('notices');
  settings.value = withStyle({ ...settings.peek(), ...p });
  try {
    const s = await api.saveSettings(settings.peek());
    settings.value = withStyle(s);
  } catch (e) {
    console.error(e);
  }
}

// From Go

type Handler = (d: any) => void;
const extra = new Map<string, Set<Handler>>();
/** For the parts that react to events on their own: sounds, calls, notices. */
export function on(event: string, fn: Handler): () => void {
  if (!extra.has(event)) extra.set(event, new Set());
  extra.get(event)!.add(fn);
  return () => extra.get(event)!.delete(fn);
}

function setSpace(s: Space): void {
  s.channels ??= [];
  s.roles ??= [];
  s.members ??= [];
  spaceSig(s.id).value = s;
  if (!spaceIds.peek().includes(s.id)) spaceIds.value = [...spaceIds.peek(), s.id];
  if (s.kind === 'community' && !s.joining && !rail.peek().includes(s.id)) rail.value = [...rail.peek(), s.id];
  const v = view.peek();
  if (v.space === s.id && s.kind === 'community' && !channelOf(s, v.ch)) go({ space: s.id, ch: startChannel(s) }, false);
}

function forgetSpace(id: string): void {
  if (view.peek().space === id) go({ page: 'friends' }, false);
  spaceIds.value = spaceIds.peek().filter((x) => x !== id);
  rail.value = rail.peek().filter((x) => x !== id);
  spaceSig(id).value = null;
  for (const k of rooms.keys()) if (k.startsWith(id + '/')) rooms.delete(k);
  patchUI({ tabs: ui.peek().tabs.filter((t) => !t.startsWith(id + '/')) });
}

const handlers: Record<string, Handler> = {
  space: setSpace,
  'space.gone': forgetSpace,
  user: (u: User) => {
    userSig(u.id).value = u;
    if (u.id === me.peek()) needName.value = !u.name;
  },
  friends: (l: Friend[] | null) => void (friends.value = l ?? []),
  net: (n: Net) => void (net.value = { ...n, links: n.links ?? [] }),
  boards: (l: Board[] | null) => void (boards.value = l ?? []),
  voice: (d) => void (voice.value = { ...voice.peek(), [d.space]: d.users ?? [] }),
  thread: (d: { space: string; thread: Thread }) => {
    const s = peekSpace(d.space);
    const x = d.thread;
    const room = rooms.get(roomKey(d.space, x.ch));
    const first = room?.msgs.peek().find((m) => m.id === x.id);
    if (first) room!.put({ ...first, thread: x });
    if (!s) return;
    const c = channelOf(s, x.ch);
    const known = c?.threads?.some((y) => y.id === x.id);
    if (!c || (!known && !x.follow)) return;
    const list = x.follow ? (known ? c.threads!.map((y) => (y.id === x.id ? x : y)) : [...(c.threads ?? []), x]) : c.threads!.filter((y) => y.id !== x.id);
    spaceSig(s.id).value = { ...s, channels: s.channels.map((y) => (y.id === c.id ? { ...y, threads: list } : y)) };
  },
  msg: (d: { space: string; ch: string; msg: Msg; new?: boolean }) => {
    rooms.get(roomKey(d.space, d.ch))?.put(d.msg);
    if (d.new) stopTyping(d.space, d.ch, d.msg.from);
  },
  'msg.del': (d: { space: string; ids: string[] }) => {
    const ids = new Set(d.ids);
    for (const [k, r] of rooms) if (k.startsWith(d.space + '/')) r.drop(ids);
  },
  unread: (d: { space: string; ch: string; n: number; pings: number; last: number }) => {
    const s = peekSpace(d.space);
    if (!s) return;
    spaceSig(d.space).value = {
      ...s, last: Math.max(s.last, d.last), channels: s.channels.map((c) => (c.id === d.ch ? { ...c, n: d.n, pings: d.pings, last: d.last } : c)),
    };
  },
  sent: (d: { space: string; seq: number }) => {
    const s = peekSpace(d.space);
    if (s && s.acked < d.seq) spaceSig(d.space).value = { ...s, acked: d.seq };
  },
  reload: (id: string) => {
    for (const [k, r] of rooms) {
      if (!k.startsWith(id + '/') || !r.loaded.peek()) continue;
      const v = view.peek();
      if ((v.space === id && v.ch === r.ch) || k === threadKey()) {
        const list = r.msgs.peek();
        void r.load(r.newer.peek() ? 'around' : '', r.newer.peek() ? list[Math.floor(list.length / 2)]?.id ?? '' : '');
      } else rooms.delete(k);
    }
  },
  typing: (d: { space: string; ch: string; user: string }) => {
    const k = roomKey(d.space, d.ch);
    typing.value = { ...typing.peek(), [k]: { ...typing.peek()[k], [d.user]: Date.now() + 7000 } };
    window.setTimeout(sweepTyping, 7100);
  },
  syncing: (d: { space: string; events: number }) => {
    syncing.value = { ...syncing.peek(), [d.space]: Date.now() + 2500 };
    window.setTimeout(() => {
      const next = { ...syncing.peek() };
      if ((next[d.space] ?? 0) <= Date.now()) {
        delete next[d.space];
        syncing.value = next;
      }
    }, 2600);
  },
  file: (d: { id: string; state: string; p: number }) => {
    const next = { ...progress.peek() };
    next[d.id] = { state: d.state, p: d.p };
    progress.value = next;
  },
  policy: (p: string) => void (policy.value = p),
  profile: (p: Profile) => {
    profile.value = p;
    needName.value = !p.name;
  },
  rail: (d: { rail: string[] | null; folders: Folder[] | null }) => {
    rail.value = d.rail ?? [];
    folders.value = d.folders ?? [];
  },
  devices: () => void loadDevices(),
  account: () => void loadDevices(),
  nodes: (l: NodeView[] | null) => void (nodes.value = l ?? []),
  versions: (l: Version[] | null) => void (versions.value = l ?? []),
  held: (d: { id: string; n: number }) => void (held.value = { ...held.peek(), [d.id]: d.n }),
  wiped: (b: Boot) => { // this device was taken off the account from another one
    goOffline(b.vault);
    enter(b);
  },
  joined: (id: string) => go({ space: id }),
  tor: (d: TorState) => void (tor.value = d),
  reach: (d: Reach) => void (reach.value = d),
  nearby: (d: Nearby) => void (nearby.value = d),
  fatal: (d: string) => void (fatal.value = d),
  locked: () => goOffline({ ...vault.peek(), locked: true }),
};

function stopTyping(space: string, ch: string, user: string): void {
  const k = roomKey(space, ch);
  if (!typing.peek()[k]?.[user]) return;
  const next = { ...typing.peek()[k] };
  delete next[user];
  typing.value = { ...typing.peek(), [k]: next };
}
function sweepTyping(): void {
  const now = Date.now();
  const next: Record<string, Record<string, number>> = {};
  for (const [k, l] of Object.entries(typing.peek())) {
    const left = Object.fromEntries(Object.entries(l).filter(([, t]) => t > now));
    if (Object.keys(left).length) next[k] = left;
  }
  typing.value = next;
}

const loadDevices = () => api.devices().then((l) => (devices.value = l), () => undefined);

let seq = 0;
let early: Ev[] | null = [];
const urgent = new Set(['pair.digits']); // these are part of the answer that the others wait for

function take(events: Ev[]): void {
  if (early) {
    early.push(...events.filter((ev) => !urgent.has(ev.t)));
    for (const ev of events) if (urgent.has(ev.t)) extra.get(ev.t)?.forEach((fn) => fn(ev.d));
    return;
  }
  batch(() => {
    for (const ev of events) {
      if (ev.n > 0 && ev.n <= seq) continue; // the snapshot already had it
      try {
        handlers[ev.t]?.(ev.d);
        extra.get(ev.t)?.forEach((fn) => fn(ev.d));
      } catch (e) {
        console.error('event', ev.t, e);
      }
    }
  });
}

function load(s: Snapshot): void {
  seq = s.seq;
  me.value = s.me.id;
  for (const u of s.users ?? []) userSig(u.id).value = u;
  userSig(s.me.id).value = s.me;
  spaceIds.value = (s.spaces ?? []).map((x) => x.id);
  rail.value = s.rail ?? [];
  folders.value = s.folders ?? [];
  for (const x of s.spaces ?? []) setSpace(x);
  friends.value = s.friends ?? [];
  net.value = { ...s.net, links: s.net.links ?? [] };
  policy.value = s.policy;
  voice.value = s.voice ?? {};
  boards.value = s.boards ?? [];
  progress.value = Object.fromEntries(Object.entries(s.files ?? {}).map(([id, p]) => [id, { state: 'loading', p }]));
  profile.value = s.profile;
  needName.value = s.needName;
  nodes.value = s.nodes ?? [];
  held.value = {};
  void loadDevices();
}

/** Puts everything Boot, Create, Unlock or ImportBackup answered in place. */
export function enter(b: Boot): void {
  batch(() => {
    bootInfo.value = b;
    vault.value = b.vault;
    settings.value = withStyle(b.settings);
    tor.value = b.tor;
    reach.value = b.reach;
    nearby.value = b.nearby;
    versions.value = b.versions ?? [];
    if (b.snapshot) {
      clear();
      load(b.snapshot);
      ui.value = { ...emptyUI(), ...(b.ui ?? {}) };
      const v = ui.peek().view;
      if (v.space && !(peekSpace(v.space) && !peekSpace(v.space)!.joining)) view.value = { space: '', ch: '', page: 'friends' };
      else view.value = v.space ? { space: v.space, ch: channelOf(peekSpace(v.space), v.ch) ? v.ch : startChannel(peekSpace(v.space)!), page: '' } : v;
      online.value = true;
    }
    ready.value = true;
  });
  const waiting = early;
  early = null;
  if (waiting) take(waiting);
}

function clear(): void {
  users.clear();
  spaces.clear();
  rooms.clear();
  spaceIds.value = [];
  rail.value = [];
  typing.value = {};
  syncing.value = {};
  past.length = 0;
  future.length = 0;
}

/** After locking or wiping nothing readable stays in the window. */
export function goOffline(v: VaultState): void {
  if (uiTimer) {
    clearTimeout(uiTimer);
    uiTimer = 0;
  }
  batch(() => {
    online.value = false;
    vault.value = v;
    clear();
    friends.value = [];
    voice.value = {};
    boards.value = [];
    progress.value = {};
    profile.value = { name: '' };
    devices.value = [];
    nodes.value = [];
    held.value = {};
    me.value = '';
    side.value = '';
    thread.value = null;
    ui.value = emptyUI();
    view.value = { space: '', ch: '', page: 'friends' };
  });
  extra.get('offline')?.forEach((fn) => fn(null));
}

/** Runs something that replaces the whole identity. Events wait until its answer is in place. */
export async function change(fn: () => Promise<Boot | null>): Promise<boolean> {
  early ??= [];
  try {
    const b = await fn();
    if (b) {
      if (!b.snapshot) goOffline(b.vault);
      enter(b);
      return true;
    }
  } finally {
    const waiting = early;
    early = null;
    if (waiting) take(waiting);
  }
  return false;
}

export async function start(): Promise<void> {
  listen(take);
  enter(await api.boot());
}
