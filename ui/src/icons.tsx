import {
  ArrowDown, ArrowLeft, ArrowRight, AtSign, Ban, BarChart3, Bell, BellOff, BellRing, Bluetooth, Bold, Bookmark, Bug, CalendarClock, Camera, CameraOff, Check,
  CheckCheck, ChevronDown, ChevronLeft, ChevronRight, ChevronUp, Circle, CircleAlert, CircleCheck, CircleHelp, Clock, Cloud, Code, Command, Compass, Copy, Crown, Dices, Download,
  Ellipsis, ExternalLink, Eye, EyeOff, File, FileArchive, FileAudio, FileImage, FileText, FileVideo, FingerprintPattern, Flame, FolderOpen, FolderPlus, Gauge, Globe, GripVertical, HardDrive, Hash, Headphones,
  HeadphoneOff, History, Image, Inbox, Info, Italic, KeyRound, Keyboard, Languages, Link, List, LoaderCircle, Lock, LogOut, MailOpen, Maximize, Maximize2, Menu, MessageCircle,
  MessageSquare, Mic, MicOff, Minimize2, Minus, Monitor, MonitorOff, MonitorUp, Network, Palette, Paperclip, Pause, Pencil, Phone, PhoneIncoming, PhoneOff, Pin, PinOff, Play, Plus, Power,
  Quote, Radar, Radio, RefreshCw, Reply, Router, RotateCcw, Save, ScanFace, ScrollText, Search, SendHorizontal, Settings, Share2, Shield, ShieldAlert, ShieldCheck, Signal, SlidersHorizontal, Smartphone, Smile, SmilePlus,
  Sparkles, Square, Star, Strikethrough, Tag, Terminal, Timer, Trash2, TriangleAlert, Underline, Unlink, Upload, User, UserCheck, UserMinus, UserPlus, UserRound, UserX, Users, Video, VideoOff, Volume2,
  VolumeX, Waypoints, Wifi, X, Zap, Bot, Hand, Megaphone, CalendarDays, ListFilter, MapPin, MessagesSquare, Music4, PanelRightClose, Rows3, Sticker, StickyNote, type LucideIcon,
} from 'lucide-preact';
import type { JSX } from 'preact';
import { look } from './theme';

const lines = {
  down: ArrowDown, back: ArrowLeft, forward: ArrowRight, at: AtSign, ban: Ban, poll: BarChart3, bell: Bell, bellOff: BellOff, ring: BellRing, bt: Bluetooth, bold: Bold,
  mark: Bookmark, bug: Bug, schedule: CalendarClock, photo: Camera, photoOff: CameraOff, check: Check, checks: CheckCheck, chevDown: ChevronDown, chevLeft: ChevronLeft,
  chevRight: ChevronRight, chevUp: ChevronUp, circle: Circle, alert: CircleAlert, ok: CircleCheck, help: CircleHelp, clock: Clock, cloud: Cloud, code: Code, command: Command, explore: Compass, copy: Copy,
  crown: Crown, dice: Dices, download: Download, more: Ellipsis, open: ExternalLink, eye: Eye, eyeOff: EyeOff, file: File, fileZip: FileArchive, fileAudio: FileAudio,
  fileImage: FileImage, fileText: FileText, fileVideo: FileVideo, burn: Flame, folder: FolderOpen, folderAdd: FolderPlus, gauge: Gauge, globe: Globe, grip: GripVertical, disk: HardDrive, hash: Hash,
  phones: Headphones, phonesOff: HeadphoneOff, history: History, image: Image, inbox: Inbox, info: Info, italic: Italic, key: KeyRound, keyboard: Keyboard, lang: Languages,
  link: Link, list: List, load: LoaderCircle, lock: Lock, leave: LogOut, unread: MailOpen, max: Maximize, expand: Maximize2, menu: Menu, chat: MessageCircle, message: MessageSquare,
  mic: Mic, micOff: MicOff, mobile: Smartphone, shrink: Minimize2, min: Minus, screen: Monitor, screenOff: MonitorOff, share: MonitorUp, network: Network, palette: Palette, clip: Paperclip, pause: Pause,
  edit: Pencil, phone: Phone, phoneIn: PhoneIncoming, phoneOff: PhoneOff, pin: Pin, pinOff: PinOff, play: Play, plus: Plus, power: Power, quote: Quote, radar: Radar, radio: Radio,
  refresh: RefreshCw, reply: Reply, router: Router, undo: RotateCcw, save: Save, face: ScanFace, fingerprint: FingerprintPattern, log: ScrollText, search: Search, send: SendHorizontal, gear: Settings, forwardMsg: Share2, shield: Shield, shieldBad: ShieldAlert,
  shieldOk: ShieldCheck, signal: Signal, sliders: SlidersHorizontal, smile: Smile, react: SmilePlus, sparkles: Sparkles, square: Square, star: Star, strike: Strikethrough, tag: Tag, terminal: Terminal,
  timer: Timer, trash: Trash2, warn: TriangleAlert, underline: Underline, unlink: Unlink, upload: Upload, user: User, userOk: UserCheck, userMinus: UserMinus, userAdd: UserPlus, person: UserRound, userX: UserX, users: Users,
  bot: Bot, hand: Hand, announce: Megaphone, plan: CalendarDays, filter: ListFilter, place: MapPin, forum: MessagesSquare, board: Music4, wide: PanelRightClose, thread: Rows3, sticker: Sticker, note: StickyNote,
  video: Video, videoOff: VideoOff, volume: Volume2, volumeOff: VolumeX, mesh: Waypoints, wifi: Wifi, close: X, zap: Zap,
} satisfies Record<string, LucideIcon>;

export type IconName = keyof typeof lines | 'tor' | 'spoiler';

// The 16 pixel icons of the IRC look, drawn for version 1.
const pixels: Partial<Record<IconName, string>> = {
  inbox: 'M1 3h14v10H1zM2 4v8h12V4zM3 5h1v1h1v1h1v1h1v1h2V8h1V7h1V6h1V5h1v1h-1v1h-1v1h-1v1h-1v1H7V9H6V8H5V7H4V6H3z',
  explore: 'M2 9h3V7h2v1h2v3H7v1H5v-1H2zM9 6h1V4h2v1h2v2h-2v1h-2V7H9zM8 8h1v1H8zM6 12h1v2H6zM11 2h1v1h-1zM13 2h1v1h-1z',
  user: 'M6 1h4v1h1v4h-1v1H6V6H5V2h1zM3 9h10v1h1v5H2v-5h1z',
  person: 'M6 1h4v1h1v4h-1v1H6V6H5V2h1zM3 9h10v1h1v5H2v-5h1z',
  gear: 'M7 1h2v2h2V2h2v2h-1v2h2v2h-2v2h1v2h-2v-1H9v2H7v-2H5v1H3v-2h1V8H2V6h2V4H3V2h2v1h2zM7 6v3h2V6z',
  list: 'M1 2h3v3H1zM5 3h10v1H5zM1 7h3v3H1zM5 8h10v1H5zM1 12h3v3H1zM5 13h10v1H5z',
  users: 'M3 2h3v3H3zM10 2h3v3h-3zM2 6h5v1h1v4H1V7h1zM9 6h5v1h1v4H8V7h1zM4 12h8v3H4z',
  at: 'M4 1h8v1h2v2h1v7h-4v-1h-1v1H6v-1H5V6h1V5h4v1h1V5h2v5h1V4h-1V3h-2V2H5v1H3v1H2v8h1v1h2v1h7v1H4v-1H2v-2H1V4h1V2h2zM7 7v2h2V7z',
  search: 'M3 1h5v1h1v1h1v5H9v1H8v1h1v1h1v1h1v1h1v1h1v1h-1v1h-1v-1h-1v-1H9v-1H8v-1H7V9H3V8H2V7H1V3h1V2h1zM3 3v4h5V3z',
  pin: 'M5 1h6v1h-1v4h2v2H9v4H8v3H7v-3h1V8H4V6h2V2H5z',
  save: 'M1 1h12l2 2v12H1zM4 2v4h7V2zM3 9v5h10V9zM8 3h2v2H8z',
  smile: 'M5 1h6v1h2v2h1v8h-1v2h-2v1H5v-1H3v-2H2V4h1V2h2zM5 5v2h2V5zM9 5v2h2V5zM4 9v1h1v1h1v1h4v-1h1v-1h1V9h-1v1h-1v1H6v-1H5V9z',
  react: 'M5 1h6v1h2v2h1v8h-1v2h-2v1H5v-1H3v-2H2V4h1V2h2zM5 5v2h2V5zM9 5v2h2V5zM4 9v1h1v1h1v1h4v-1h1v-1h1V9h-1v1h-1v1H6v-1H5V9z',
  clip: 'M6 1h4v1h1v9h-1v2H9v1H7v-1H6v-2H5V4h2v7h2V3H7v1H5V2h1z',
  mic: 'M6 1h4v1h1v6h-1v1H6V8H5V2h1zM3 6h1v2h1v1h6V8h1V6h1v3h-1v1h-1v1H9v2h2v1H5v-1h2v-2H5v-1H4V9H3z',
  lock: 'M5 1h6v1h1v4h1v9H3V6h1V2h1zM6 3v3h4V3zM7 9v3h2V9z',
  power: 'M7 1h2v7H7zM4 3h2v2H5v1H4v4h1v1h6v-1h1V6h-1V5h-1V3h2v1h1v1h1v6h-1v1h-1v1h-1v1H5v-1H4v-1H3v-1H2V5h1V4h1z',
  max: 'M1 1h5v2H3v3H1zM10 1h5v5h-2V3h-3zM1 10h2v3h3v2H1zM13 10h2v5h-5v-2h3z',
  hash: 'M4 1h2v3h3V1h2v3h3v2h-3v3h3v2h-3v4H9v-4H6v4H4v-4H1V9h3V6H1V4h3zM6 6v3h3V6z',
  radar: 'M7 7h2v2H7zM4 4h1v1H4v6h1v1H4v-1H3V5h1zM11 4h1v1h1v6h-1v1h-1v-1h1V5h-1zM2 2h1v1H2v10h1v1H2v-1H1V3h1zM13 2h1v1h1v10h-1v1h-1v-1h1V3h-1zM5 6h1v4H5zM10 6h1v4h-1z',
  plus: 'M7 3h2v4h4v2H9v4H7V9H3V7h4z',
  close: 'M3 2h2v2h2v2h2V4h2V2h2v2h-2v2H9v4h2v2h2v2h-2v-2H9v-2H7v2H5v2H3v-2h2v-2h2V6H5V4H3z',
  chevDown: 'M3 5h2v2h2v2h2V7h2V5h2v2h-2v2H9v2H7V9H5V7H3z',
  chevRight: 'M5 3h2v2h2v2h2v2H9v2H7v2H5v-2h2V9h2V7H7V5H5z',
  check: 'M12 3h2v2h-2v2h-2v2H8v2H6v2H4v-2H2V9h2v2h2V9h2V7h2V5h2z',
  volume: 'M7 2h2v12H7v-2H5v-2H1V6h4V4h2zM11 5h1v1h1v4h-1v1h-1zM13 3h1v1h1v8h-1v1h-1v-1h1V4h-1z',
  phone: 'M2 2h4v5H5v1h1v1h1v1h1v1h1v-1h5v4h-2v1H8v-1H6v-1H5v-1H4v-1H3V9H2V7H1V3h1z',
  send: 'M2 2h3v1h3v1h3v1h3v2h1v2h-1v2h-3v1H8v1H5v1H2V9h6V7H2z',
  chat: 'M1 2h14v9H8v1H7v1H6v1H5v-3H1zM3 4v5h10V4z',
  min: 'M3 11h10v2H3z',
  square: 'M2 2h12v12H2zM4 5v7h8V5z',
};

// Tor has no icon in any library that can be used freely, so this one is ours: an onion cut in half.
const Onion = ({ size }: { size: number }) => (
  <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
    <path d="M12 2.5c0 2.6-1 3.9-3.2 5.4C5.900 9.800 4 12 4 15c0 4 3.400 6.500 8 6.500s8-2.500 8-6.500c0-3-1.900-5.200-4.800-7.100C13 6.400 12 5.100 12 2.500Z" />
    <path d="M12 9.500c-2.800 1.700-4 3.300-4 5.500 0 2.200 1.600 3.500 4 3.500" />
    <path d="M12 9.500v12" />
  </svg>
);
const Spoiler = ({ size }: { size: number }) => (
  <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.400" stroke-linecap="round" aria-hidden="true">
    <path d="M8 5v14M16 5v14" />
  </svg>
);

export function Icon({ n, size = 20, class: cls }: { n: IconName; size?: number; class?: string }): JSX.Element {
  const irc = look.value === 'irc';
  const px = irc ? pixels[n] : undefined;
  let body: JSX.Element;
  if (px) {
    const s = size >= 32 ? 32 : 16;
    body = <svg width={s} height={s} viewBox="0 0 16 16" shape-rendering="crispEdges" aria-hidden="true"><path fill="currentColor" fill-rule="evenodd" d={px} /></svg>;
  } else if (n === 'tor') body = <Onion size={size} />;
  else if (n === 'spoiler') body = <Spoiler size={size} />;
  else {
    const L = lines[n];
    body = <L size={size} strokeWidth={irc ? 2.4 : size >= 28 ? 1.75 : 2} aria-hidden="true" />;
  }
  return <span class={'ico' + (cls ? ' ' + cls : '')}>{body}</span>;
}
