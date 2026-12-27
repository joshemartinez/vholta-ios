// The shapes the Go side sends. See internal/core/views.go and app.go.

export interface User {
  id: string; name: string; tag: string; avatar?: string; banner?: string; bio?: string; color?: string;
  pronouns?: string; status: string; text?: string; link?: string; seen?: number;
}
export interface Override { a?: number; d?: number }
export interface Channel {
  id: string; type: 'text' | 'forum' | 'voice' | 'category'; name: string; topic?: string; parent?: string; pos: number;
  slow?: number; ttl?: number; limit?: number; ov: Record<string, Override> | null;
}
export interface ChannelView extends Channel {
  perms: number; private?: boolean; locked?: boolean; n?: number; pings?: number; last?: number; notify?: string;
  threads?: Thread[];
}
/** A side conversation. Its room is "channel/first message". */
export interface Thread {
  id: string; ch: string; name?: string; by?: string; at?: number; n: number; last?: number; closed?: boolean; follow?: boolean;
  unread?: number; pings?: number; notify?: string; who?: string[]; root?: Msg;
}
export interface Asset { id: string; kind: 'sticker' | 'gif' | 'sound'; name: string; emoji?: string; file: FileInfo; by?: string }
export interface Plan { id: string; title: string; desc?: string; at: number; end?: number; ch?: string; place?: string; by?: string; going?: string[] }
export interface Bot { id: string; name: string; icon?: string; desc?: string; chs: string[]; cmds?: { n: string; d?: string }[]; by?: string }
/** What the owner of a bot sees of it. */
export interface BotMine {
  id: string; kind: string; code: string; config?: Record<string, unknown>; on: boolean; here: boolean; running: boolean; error?: string;
  log: { at: number; text: string; bad?: boolean }[];
}
export interface Automod { words?: string[]; links?: boolean; sites?: string[]; invites?: boolean; mentions?: number; flood?: number; wait?: number }
export interface LinkCard { u: string; t?: string; d?: string; i?: string; w?: number; h?: number; tor?: boolean }
export interface Template {
  categories?: { name: string; text: string[]; forum?: string[]; voice: string[] }[]; name?: string; desc?: string; rules?: string; color?: string;
  roles?: Role[]; channels?: Channel[]; auto?: Automod;
}
export interface Role { id: string; name: string; color?: string; perms: number; pos: number; hoist?: boolean; mention?: boolean }
export interface Member { id: string; nick?: string; roles?: string[]; joined: number; timeout?: number; hush?: boolean }
export interface Emoji { id: string; name: string; url: string; by: string }
export interface Space {
  id: string; kind: 'community' | 'group' | 'dm'; name: string; icon?: string; banner?: string; desc?: string; rules?: string;
  color?: string; owner?: string; public?: boolean; sys?: string; peer?: string; joining?: string; request?: boolean; hidden?: boolean;
  perms: number; channels: ChannelView[]; roles: Role[]; members: Member[]; emojis?: Emoji[]; mute?: number; notify?: string;
  last: number; preview?: string; acked: number; created?: number; nodes?: string[];
  assets?: Asset[]; plans?: Plan[]; bots?: Bot[]; auto?: Automod;
}
export interface FileInfo {
  id: string; key: string; name: string; mime: string; size: number; w?: number; h?: number; dur?: number;
  thumb?: string; wave?: string; voice?: boolean; spoil?: boolean;
}
export interface Poll { q: string; o: string[]; m?: boolean; u?: number }
export interface Reaction { e: string; u: string[] }
export interface Msg {
  id: string; ch: string; from: string; at: number; kind?: string; text: string; reply?: string; files?: FileInfo[]; poll?: Poll;
  react?: Reaction[]; edited?: number; pinned?: boolean; dur?: number; noping?: boolean; seq?: number; ping?: boolean; have?: boolean[];
  th?: string; title?: string; previews?: LinkCard[]; bot?: string; botName?: string; thread?: Thread;
}
export interface Page { msgs: Msg[]; older: boolean; newer: boolean; readAt: number; readId?: string }
export interface Friend { id: string; state: 'friend' | 'in' | 'out' | 'blocked'; since: number; note?: string; msg?: string; sure?: number }
export interface LinkInfo { user: string; device?: string; kind: string; since: number; rtt: number; inbound: boolean }
export interface Net {
  port: number; links: LinkInfo[]; around: number; mail: number; pending: number; near: number; kept: number; keptBytes: number; relayed: number; saved: number;
}
export interface VoiceFlags { m?: boolean; d?: boolean; c?: boolean; s?: boolean; r?: boolean; x?: string; n?: boolean; o?: number; v?: string }
/** q: may not speak there. b: may not show video there. */
export interface VoiceUser extends VoiceFlags { user: string; ch: string; at: number; q?: boolean; b?: boolean }
export interface Board { id: string; name: string; desc?: string; icon?: string; members: number; code: string; by: string; joined?: boolean }
export interface Profile { name: string; avatar?: string; banner?: string; bio?: string; color?: string; pronouns?: string }
export interface Snapshot {
  seq: number; me: User; spaces: Space[]; rail: string[]; folders: Folder[] | null; users: User[]; friends: Friend[]; net: Net; policy: string;
  voice: Record<string, VoiceUser[]>; boards: Board[]; files: Record<string, number>; profile: Profile; needName: boolean; nodes: NodeView[] | null;
}
export interface Folder { id: string; name: string; color?: string; ids: string[]; open?: boolean }
export interface Draft { text: string; reply?: string; kind?: string; files?: FileInfo[]; poll?: Poll; noping?: boolean; dur?: number; title?: string; previews?: LinkCard[] }
export interface Query {
  space: string; ch: string; text: string; from: string; has: string; pinned: boolean; pings: boolean;
  before: number; after: number; skip: number; limit: number;
}
export interface Hit { space: string; msg: Msg }
export interface Invite { key: string; by: string; at: number; exp?: number; max?: number; uses: number; revoked?: boolean }
export interface Ban { id: string; by: string; reason?: string; at: number }
export interface Audit { id: string; at: number; by: string; type: string; body?: Record<string, unknown> }
export interface Admin { invites: Invite[]; bans: Ban[]; audit: Audit[] }

export interface VaultState { new: boolean; locked: boolean; password: boolean; pin: number; pinDead?: boolean; panic: boolean; foreign?: boolean; guard?: string; noted?: boolean; biometry?: string; biometric?: boolean }
export interface TorState {
  disabled?: boolean; running: boolean; bootstrapped: boolean; progress: number; summary: string; onionAddr?: string; published?: boolean; binaryPath?: string;
  binaryFound: boolean; error?: string; bridgesAvailable: boolean; bridgeMode?: string; transport?: string; attempt?: number; attempts?: number;
}
export interface Reach {
  enabled: boolean; probing: boolean; localPort: number; publicIp?: string; publicPort?: number; upnp: boolean; upnpExternalIp?: string;
  cgnat: boolean; manual: boolean; addr?: string; error?: string;
}
export interface NearPerson { id: string; name?: string; known: boolean; via: string[]; rssi?: number; proximity?: string; lastSeen: number }
export interface NearThing { addr: string; name: string; rssi: number; proximity: string }
export interface Nearby {
  lan: boolean; bt: boolean; btHardware: boolean; btOn: boolean; btScanning: boolean; btAnnounced: boolean; btError?: string;
  people: NearPerson[] | null; strangers: number; things: NearThing[] | null;
}
/** One of the devices of this account. */
export interface Device { id: string; name: string; platform: string; added: number; this?: boolean; online?: boolean; seen?: number }
/** An always-on node of ours: it keeps sealed copies and cannot read them. */
export interface NodeView {
  id: string; name: string; online: boolean; link?: string; spaces: string[] | null;
  info?: { mail: number; files: number; topics: number; bytes: number; since: number };
}
export interface Version { version: string; platform: string; date: string; notes?: Record<string, string>; size: number; fits: boolean }
export interface Program { path: string; sha256: string; signed: boolean; version?: string; date?: string; error?: string }
export type Look = 'vholta' | 'modern' | 'retro' | 'irc';
export interface Settings {
  language: string; style: Look; theme: string; appearance: string; appIcon: string; fontSize: number; compact: boolean; timestamps: boolean;
  scanlines: string; motion: boolean; sound: boolean; volume: number; keySound: boolean; keyPack: string; clickPack: string; clicks: boolean;
  lofi: boolean; notify: boolean; notifyText: boolean; autoAway: number; autoLock: number; autoDownload: number; autoPlayVoice: boolean;
  onTop: boolean; opacity: number; tray: boolean; tor: boolean; torKeep: boolean; torOnly: boolean; torBridges: string; torCustom: string;
  torBinary: string; direct: boolean; directAsked: boolean; publicAddr: string; port: number; lan: boolean; lanAuto: boolean; bluetooth: boolean; btAuto: boolean;
  relay: boolean; visible: boolean; keepFiles: boolean; updates: boolean; deviceName: string; mic: string; speaker: string; camera: string; noiseFilter: boolean; echoFilter: boolean; autoGain: boolean; pushToTalk: string;
  privateCall: boolean; linkPreview: 'ask' | 'auto' | 'off'; globalKeys: boolean; muteKey: string; deepFilter: boolean; boardVolume: number;
  callRelay: 'auto' | 'always' | 'off'; lendRelay: boolean;
}
export interface OldCopy {
  dir: string; name: string; color: string; avatar: string; bio: string; friends: { id: string; name: string }[] | null;
  look: { uiStyle?: string; theme?: string; themeAppearance?: string; language?: string; appIcon?: string };
}
export interface Boot {
  vault: VaultState; settings: Settings; version: string; dataDir: string; old?: OldCopy; snapshot?: Snapshot; ui?: Partial<UIState>;
  tor: TorState; reach: Reach; nearby: Nearby; platform: string; device: string; versions?: Version[]; bots?: boolean; keys?: boolean;
}
/** What the interface remembers. It is kept inside the encrypted vault. */
export interface UIState {
  last: Record<string, string>; closed: Record<string, boolean>; drafts: Record<string, string>; emojis: string[]; members: boolean;
  volumes: Record<string, number>; view: { space: string; ch: string; page: string }; seenTour: boolean; tabs: string[]; side: number;
  gifs: { file: FileInfo; name: string }[]; stickers: string[]; panel: number; picker: string;
}

export const P = {
  admin: 1 << 0, space: 1 << 1, roles: 1 << 2, channels: 1 << 3, kick: 1 << 4, ban: 1 << 5, invite: 1 << 6, nick: 1 << 7, nicks: 1 << 8,
  emoji: 1 << 9, timeout: 1 << 10, view: 1 << 11, send: 1 << 12, attach: 1 << 13, react: 1 << 14, all: 1 << 15, messages: 1 << 16, pin: 1 << 17,
  connect: 1 << 18, speak: 1 << 19, video: 1 << 20, mute: 1 << 21, events: 1 << 22,
} as const;
