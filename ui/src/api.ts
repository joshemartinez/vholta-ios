import type {
  Asset, Automod, BotMine, LinkCard, Plan, Template, Thread, Admin, Boot, ChannelView, Device, Draft, FileInfo, Folder, Hit, Msg, Page, Profile, Program, Query, Reach, Role, Settings, TorState, VaultState,
  Version, VoiceFlags,
} from './types';
import { join, phone, phoneCall, phoneSend } from './phone';

export interface Ev { n: number; t: string; d: any }
type Listener = (batch: Ev[]) => void;

const inApp = () => (window as any).go?.main?.App as Record<string, (...a: unknown[]) => Promise<any>> | undefined;

/** Codes such as "no_permission" come from Go; the interface translates them. */
export const codeOf = (e: unknown): string => (e instanceof Error ? e.message : String(e ?? '')).trim();

async function call<T>(name: string, ...args: unknown[]): Promise<T> {
  if (phone) return phoneCall<T>(name, ...args);
  const app = inApp();
  if (app) {
    try {
      return await app[name](...args);
    } catch (e) {
      throw new Error(codeOf(e));
    }
  }
  const r = await fetch('/bridge/call/' + name, { method: 'POST', body: JSON.stringify(args) });
  if (!r.ok) throw new Error(await r.text());
  return r.json();
}

export function listen(fn: Listener): void {
  if (phone) return join(fn);
  const rt = (window as any).runtime;
  if (inApp() && rt) {
    rt.EventsOn('vh', fn);
    return;
  }
  const es = new EventSource('/bridge/events');
  es.onmessage = (m) => fn(JSON.parse(m.data));
}

/** Test builds have no window of their own. */
export const windowed = () => !!inApp();

const none = () => undefined;

// Sound and pictures go to the app one after another: on their own, a small piece could overtake the
// large one before it, and whoever receives them could not make sense of the picture.
const lines: { last: Promise<void>; waiting: number }[] = [];
function inLine(stream: number, name: string, ...args: unknown[]): Promise<void> {
  const l = (lines[stream] ??= { last: Promise.resolve(), waiting: 0 });
  l.waiting++;
  return (l.last = l.last.then(() => call<void>(name, ...args)).catch(none).then(() => { l.waiting--; }));
}
/** How many pieces of a stream the app has not taken yet. */
export const waiting = (stream: number) => lines[stream]?.waiting ?? 0;

export const api = {
  boot: () => call<Boot>('Boot'),
  create: (s: { name: string; avatar: string; color: string; bio: string; password: string; old: string }) => call<Boot>('Create', s),
  unlock: (secret: string, pin: boolean) => call<Boot>('Unlock', secret, pin),
  unlockBiometric: () => call<Boot>('UnlockBiometric'),
  setBiometric: (password: string, enabled: boolean) => call<VaultState>('SetBiometric', password, enabled),
  lock: () => call<boolean>('Lock'),
  wipe: (password: string) => call<Boot>('WipeAll', password),
  setPassword: (cur: string, next: string) => call<VaultState>('SetPassword', cur, next),
  removePassword: (cur: string) => call<VaultState>('RemovePassword', cur),
  setPin: (password: string, pin: string) => call<VaultState>('SetPin', password, pin),
  setPanic: (password: string, pin: string) => call<VaultState>('SetPanicPin', password, pin),
  exportBackup: (password: string, files: boolean) => call<string>('ExportBackup', password, files),
  importBackup: (password: string) => call<Boot | null>('ImportBackup', password),
  saveSettings: (s: Settings) => call<Settings>('SaveSettings', s),
  saveUI: (ui: unknown) => call<void>('SaveUI', ui),

  send: (space: string, ch: string, d: Draft) => call<Msg>('Send', space, ch, d),
  edit: (space: string, id: string, text: string) => call<void>('Edit', space, id, text),
  del: (space: string, ids: string[]) => call<void>('Delete', space, ids),
  react: (space: string, id: string, emoji: string, on: boolean) => call<void>('React', space, id, emoji, on),
  pin: (space: string, id: string, on: boolean) => call<void>('Pin', space, id, on),
  typing: (space: string, ch: string) => call<void>('Typing', space, ch).catch(none),
  messages: (space: string, ch: string, dir: '' | 'before' | 'after' | 'around', id: string, limit: number) =>
    call<Page>('Messages', space, ch, dir, id, limit),
  message: (space: string, id: string) => call<Msg>('Message', space, id),
  pins: (space: string, ch: string) => call<Msg[] | null>('Pins', space, ch).then((l) => l ?? []),
  markRead: (space: string, ch: string) => call<void>('MarkRead', space, ch).catch(none),
  markUnread: (space: string, id: string) => call<void>('MarkUnread', space, id),
  setNotify: (space: string, ch: string, level: string, mute: number) => call<void>('SetNotify', space, ch, level, mute),
  search: (q: Partial<Query>) =>
    call<{ hits: Hit[] | null; total: number }>('Search', {
      space: '', ch: '', text: '', from: '', has: '', pinned: false, pings: false, before: 0, after: 0, skip: 0, limit: 25, ...q,
    }).then((r) => ({ hits: r.hits ?? [], total: r.total })),

  threads: (space: string, ch: string, q: { text?: string; sort?: string; closed?: boolean; skip?: number }) =>
    call<{ list: Thread[] | null; total: number }>('Threads', space, ch, { text: '', sort: '', closed: false, skip: 0, ...q }).then((r) => ({ list: r.list ?? [], total: r.total })),
  thread: (space: string, room: string) => call<Thread>('Thread', space, room),
  setThread: (space: string, room: string, p: { name?: string; closed?: boolean }) => call<void>('SetThread', space, room, p),
  deleteThread: (space: string, room: string) => call<void>('DeleteThread', space, room),
  linkPreview: (link: string, direct: boolean) => call<LinkCard>('LinkPreview', link, direct),
  dropPreviews: (space: string, id: string) => call<void>('DropPreviews', space, id),
  putAsset: (space: string, a: Partial<Asset> & { kind: string; name: string; file: FileInfo }) => call<string>('PutAsset', space, { id: '', ...a }),
  deleteAsset: (space: string, id: string) => call<void>('DeleteAsset', space, id),
  fetchAsset: (space: string, id: string) => call<void>('FetchAsset', space, id),
  keepGIF: (space: string, id: string, n: number) => call<FileInfo>('KeepGIF', space, id, n),
  forgetGIF: (file: string) => call<void>('ForgetGIF', file).catch(none),
  setAutomod: (space: string, m: Automod) => call<void>('SetAutomod', space, m),
  putPlan: (space: string, p: Partial<Plan> & { title: string; at: number }) => call<string>('PutPlan', space, { id: '', ...p }),
  deletePlan: (space: string, id: string) => call<void>('DeletePlan', space, id),
  goToPlan: (space: string, id: string, on: boolean) => call<void>('GoToPlan', space, id, on),
  templateCode: (space: string) => call<string>('TemplateCode', space),
  templateOf: (space: string) => call<Template>('TemplateOf', space),
  readTemplate: (code: string) => call<Template>('ReadTemplate', code),
  bots: (space: string) => call<BotMine[] | null>('Bots', space).then((l) => l ?? []),
  saveBot: (space: string, b: { id: string; name: string; icon: string | null; desc: string; chs: string[]; kind: string; code: string; config: unknown; on: boolean }) => call<string>('SaveBot', space, b),
  runBot: (space: string, id: string, on: boolean) => call<void>('RunBot', space, id, on),
  dropBot: (space: string, id: string) => call<void>('DropBot', space, id),

  createCommunity: (name: string, icon: string, tpl: Template) =>
    call<string>('CreateCommunity', name, icon, tpl),
  createInvite: (space: string, hours: number, uses: number) => call<string>('CreateInvite', space, hours, uses),
  revokeInvite: (space: string, key: string) => call<void>('RevokeInvite', space, key),
  join: (code: string) => call<string>('Join', code),
  leave: (space: string) => call<void>('Leave', space),
  closeCommunity: (space: string) => call<void>('CloseCommunity', space),
  updateMeta: (space: string, patch: Record<string, unknown>) => call<void>('UpdateMeta', space, patch),
  setPublic: (space: string, on: boolean) => call<void>('SetPublic', space, on),
  putChannel: (space: string, c: Partial<ChannelView> & { name: string; type: string }) =>
    call<string>('PutChannel', space, {
      id: c.id ?? '', type: c.type, name: c.name, topic: c.topic ?? '', parent: c.parent ?? '', pos: c.pos ?? 0, slow: c.slow ?? 0,
      ttl: c.ttl ?? 0, limit: c.limit ?? 0, ov: c.ov === undefined ? null : c.ov,
    }),
  deleteChannel: (space: string, ch: string) => call<void>('DeleteChannel', space, ch),
  orderChannels: (space: string, order: { id: string; p: string; o: number }[]) => call<void>('OrderChannels', space, order),
  putRole: (space: string, r: Partial<Role> & { name: string }) =>
    call<string>('PutRole', space, { ...{ id: '', color: '', perms: 0, pos: 0, hoist: false, mention: false }, ...r }),
  deleteRole: (space: string, id: string) => call<void>('DeleteRole', space, id),
  orderRoles: (space: string, order: { id: string; p: string; o: number }[]) => call<void>('OrderRoles', space, order),
  setRoles: (space: string, user: string, roles: string[]) => call<void>('SetRoles', space, user, roles),
  setNick: (space: string, user: string, nick: string) => call<void>('SetNick', space, user, nick),
  hush: (space: string, user: string, on: boolean) => call<void>('Hush', space, user, on),
  timeout: (space: string, user: string, minutes: number) => call<void>('Timeout', space, user, minutes),
  kick: (space: string, user: string, why: string) => call<void>('Kick', space, user, why),
  ban: (space: string, user: string, why: string) => call<void>('Ban', space, user, why),
  unban: (space: string, user: string) => call<void>('Unban', space, user),
  transfer: (space: string, user: string) => call<void>('TransferOwner', space, user),
  putEmoji: (space: string, name: string, data: string) => call<void>('PutEmoji', space, name, data),
  deleteEmoji: (space: string, id: string) => call<void>('DeleteEmoji', space, id),
  admin: (space: string) => call<Admin>('Admin', space),
  setRail: (rail: string[], folders: Folder[]) => call<void>('SetRail', rail, folders).catch(none),

  myCode: () => call<string>('MyCode'),
  addFriend: (code: string, msg: string) => call<string>('AddFriend', code, msg),
  acceptFriend: (user: string) => call<void>('AcceptFriend', user),
  removeFriend: (user: string) => call<void>('RemoveFriend', user),
  block: (user: string, on: boolean) => call<void>('Block', user, on),
  setNote: (user: string, note: string) => call<void>('SetNote', user, note),
  setProfile: (p: Profile) =>
    call<void>('SetProfile', { avatar: '', banner: '', bio: '', color: '', pronouns: '', ...p }),
  setStatus: (status: string, text: string) => call<void>('SetStatus', status, text),
  setPolicy: (policy: string) => call<void>('SetPolicy', policy),
  openDM: (user: string) => call<string>('OpenDM', user),
  hideDM: (space: string) => call<void>('HideDM', space),
  createGroup: (name: string, users: string[]) => call<string>('CreateGroup', name, users),
  addToGroup: (space: string, users: string[]) => call<void>('AddToGroup', space, users),
  acceptRequest: (space: string, ok: boolean) => call<void>('AcceptRequest', space, ok),

  joinVoice: (space: string, ch: string, f: VoiceFlags) => call<void>('JoinVoice', space, ch, f),
  setVoice: (f: VoiceFlags) => call<void>('SetVoice', f).catch(none),
  leaveVoice: () => call<void>('LeaveVoice').catch(none),
  signal: (user: string, data: unknown) => call<boolean>('Signal', user, data).catch(() => false),
  ring: (space: string, on: boolean, declined: boolean) => call<void>('Ring', space, on, declined).catch(none),
  sendMedia: (stream: number, key: boolean, b64: string) => inLine(stream, 'SendMedia', stream, key, b64),
  askPicture: (user: string, stream: number) => call<void>('AskPicture', user, stream).catch(none),
  watch: (users: Record<string, number>) => call<void>('Watch', users).catch(none),
  holdKeys: (on: boolean) => call<boolean>('HoldKeys', on).catch(() => false),
  sendAudio: (users: string[], b64: string) => inLine(0, 'SendAudio', users, b64),

  fetchFile: (space: string, id: string, n: number) => call<void>('Fetch', space, id, n),
  cancelFetch: (file: string) => call<void>('CancelFetch', file),
  saveFile: (space: string, id: string, n: number) => call<string>('SaveFile', space, id, n),
  saveText: (name: string, text: string) => call<string>('SaveText', name, text),
  storage: () => call<{ mine: number; cached: number; count: number }>('StorageUsed'),
  clearCache: () => call<number>('ClearCache'),

  retryNet: () => call<void>('RetryNet'),
  restartTor: () => call<void>('RestartTor'),
  newOnion: () => call<TorState>('NewOnion'),
  connectNearby: (id: string) => call<void>('ConnectNearby', id),
  reach: () => call<Reach>('Reach'),

  safety: (user: string) => call<{ digits: string; code: string }>('Safety', user),
  checkSafety: (text: string) => call<string>('CheckSafety', text),
  setSure: (user: string, on: boolean) => call<void>('SetSure', user, on),
  rescue: () => call<string>('Rescue'),
  rescueNoted: () => call<VaultState>('RescueNoted'),
  openRescue: (code: string) => call<Boot>('OpenRescue', code),
  devices: () => call<Device[] | null>('Devices').then((l) => l ?? []),
  renameDevice: (id: string, name: string) => call<void>('RenameDevice', id, name),
  removeDevice: (id: string) => call<void>('RemoveDevice', id),
  pairStart: () => call<string>('PairStart'),
  pairStop: () => call<void>('PairStop').catch(none),
  pairAnswer: (yes: boolean) => call<void>('PairAnswer', yes),
  linkDevice: (code: string) => call<Boot>('LinkDevice', code),
  linkCancel: () => call<void>('LinkCancel').catch(none),
  addNode: (code: string) => call<void>('AddNode', code),
  removeNode: (id: string) => call<void>('RemoveNode', id),
  useNode: (space: string, id: string, on: boolean) => call<void>('UseNode', space, id, on),
  importVersion: () => call<Version | null>('ImportVersion'),
  installVersion: (version: string) => call<void>('InstallVersion', version),
  checkProgram: () => call<Program>('CheckProgram'),

  winMin: () => call<void>('WinMin').catch(none),
  winMax: () => call<void>('WinMax').catch(none),
  winClose: () => call<void>('WinClose').catch(none),
  quit: () => call<void>('WinQuit').catch(none),
  trayText: (tip: string, show: string, quit: string) => call<void>('TrayText', tip, show, quit).catch(none),
  toast: (title: string, text: string, tag: string) => call<void>('Toast', title, text, tag).catch(none),
  openURL: (u: string) => call<void>('OpenURL', u).catch(none),
};

export const fileURL = (space: string, msg: string, n: number) => `/x/file/${space}/${msg}/${n}`;
export const assetURL = (space: string, id: string) => `/x/asset/${space}/${id}`;
/** A file that we hold, by its own key: the pictures a person saved. */
export const blobURL = (f: FileInfo) => `/x/blob/${f.id}?k=${encodeURIComponent(f.key)}&t=${encodeURIComponent(f.mime)}`;

const slice = phone ? 768 << 10 : 3 << 20;

async function post(path: string, body?: Blob): Promise<string> {
  if (phone) return phoneSend(path, body);
  const r = await fetch(path, { method: 'POST', body });
  const text = await r.text();
  if (!r.ok) throw new Error(text.trim());
  return text;
}

/** Sends a file of this window to the app in pieces, where it is encrypted before touching the disk. */
export async function uploadFile(file: File | Blob, name: string, type: string, progress?: (p: number) => void, stop?: AbortSignal): Promise<FileInfo> {
  const id = crypto.randomUUID();
  const base = `/x/up/${id}?name=${encodeURIComponent(name)}&type=${encodeURIComponent(type)}`;
  let at = 0;
  for (;;) {
    if (stop?.aborted) {
      void post(base + '&cancel=1').catch(none);
      throw new Error('cancelled');
    }
    const end = at + slice >= file.size;
    const r = await post(`${base}${at === 0 ? '&first=1' : ''}${end ? '&end=1' : ''}`, file.slice(at, at + slice));
    at += slice;
    progress?.(Math.min(1, at / Math.max(1, file.size)));
    if (end) return JSON.parse(r);
  }
}
