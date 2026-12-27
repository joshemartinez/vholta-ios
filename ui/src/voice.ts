import { effect, signal } from '@preact/signals';
import { api, assetURL } from './api';
import type { Filter } from './filter';
import { hooks, ios, phone } from './phone';
import { soundOf } from './tracks';
import { Feed, View, canSee, canShow, fromB64, streamOf, toB64, type Kind } from './sight';
import { sound } from './sound';
import { dmCh, go, me, net, on, peekSpace, settings, ui, voice } from './store';
import type { VoiceUser } from './types';

// Calls go straight from one computer to another with WebRTC. When someone hides their address, or
// there is no way through, the voice travels inside the encrypted links of the app instead. Big calls
// and those same people can also use someone in the middle (a node or a member), who passes on sealed
// sound and video without being able to open them.

export interface Call { space: string; ch: string; since: number; muted: boolean; deaf: boolean; cam: MediaStream | null; screen: MediaStream | null; hidden: boolean; noMic: boolean; ringing: boolean; had: boolean }
export type Path = 'connecting' | 'direct' | 'private' | 'relay' | 'lost';

export const call = signal<Call | null>(null);
export const speaking = signal<Record<string, boolean>>({});
export const streams = signal<Record<string, { cam?: MediaStream; screen?: MediaStream }>>({});
export const paths = signal<Record<string, { path: Path; rtt?: number }>>({});
export const incomingCall = signal<{ space: string; from: string; quiet: boolean; system?: boolean } | null>(null);
export const talking = signal(false); // push to talk is pressed
/** Who passes on our call, if anyone does. */
export const middle = signal<{ via: string; node: boolean; me: boolean }>({ via: '', node: false, me: false });
/** The sound of the board that we are playing. */
export const boardOn = signal('');

const stun: RTCIceServer[] = [{ urls: ['stun:stun.cloudflare.com:3478', 'stun:stun.l.google.com:19302'] }];
const hides = () => settings.peek().torOnly || settings.peek().privateCall;
/** Whether we can meet this person without showing our internet address to anybody. */
const beside = (user: string) => net.peek().links.some((l) => l.user === user && l.kind === 'lan');
/** Without permission for direct connections only the addresses of the local network count: not ours, not theirs. */
const local = /^(10\.|192\.168\.|169\.254\.|172\.(1[6-9]|2\d|3[01])\.|f[cd][0-9a-f]{2}:|fe[89ab][0-9a-f]:)|\.local$/i;
const allowed = (candidate: string) => settings.peek().direct || !candidate || local.test(candidate.trim().split(/\s+/)[4] ?? '');
const clean = (d: RTCSessionDescriptionInit): RTCSessionDescriptionInit =>
  ({ type: d.type, sdp: (d.sdp ?? '').split('\r\n').filter((l) => !l.startsWith('a=candidate:') || allowed(l.slice(2))).join('\r\n') });
if (phone) effect(() => phone!.calling(!!call.value)); // the microphone keeps working with the screen off
const update = (p: Partial<Call>) => { if (call.peek()) call.value = { ...call.peek()!, ...p }; };
const without = <T,>(o: Record<string, T>, k: string) => { const n = { ...o }; delete n[k]; return n; };

// Sound in and out

let ctx: AudioContext | null = null;
let raw: MediaStream | null = null; // the microphone as it is
let mic: MediaStreamTrack | null = null; // what others hear
let gate: GainNode | null = null;
let ear: AnalyserNode | null = null;
let out: GainNode | null = null;
let board: GainNode | null = null; // sounds that we play for everybody
let filter: Filter | null = null;

async function openSound(): Promise<void> {
  ctx = new AudioContext({ sampleRate: 48000, latencyHint: 'interactive' });
  const speaker = settings.peek().speaker;
  if (speaker && 'setSinkId' in ctx) await (ctx as any).setSinkId(speaker).catch(() => undefined);
  await ctx.resume().catch(() => undefined);
  out = ctx.createGain();
  out.connect(ctx.destination);
  const send = new MediaStreamAudioDestinationNode(ctx, { channelCount: 1 });
  gate = ctx.createGain();
  gate.connect(send);
  ear = ctx.createAnalyser();
  ear.fftSize = 512;
  board = ctx.createGain();
  board.connect(send);
  board.connect(out);
  mic = send.stream.getAudioTracks()[0];
  await openMic();
}
async function openMic(): Promise<void> {
  const s = settings.peek();
  raw?.getTracks().forEach((t) => t.stop());
  raw = null;
  filter?.disconnect();
  filter?.destroy();
  filter = null;
  const now = ctx!;
  if (s.deepFilter) filter = await import('./filter').then((m) => m.noiseFilter(now)).catch((e) => { console.warn('noise filter', e); return null; });
  if (ctx !== now) return;
  try {
    raw = await navigator.mediaDevices.getUserMedia({
      audio: { deviceId: s.mic ? { ideal: s.mic } : undefined, noiseSuppression: s.noiseFilter && !filter, echoCancellation: s.echoFilter, autoGainControl: s.autoGain, channelCount: 1 },
    });
    if (ctx !== now) return raw.getTracks().forEach((t) => t.stop());
    const src = now.createMediaStreamSource(raw);
    const clean = filter ? src.connect(filter) : src;
    clean.connect(ear!);
    clean.connect(gate!);
    update({ noMic: false });
  } catch {
    update({ noMic: true });
  }
}
function closeSound(): void {
  raw?.getTracks().forEach((t) => t.stop());
  mic?.stop();
  filter?.destroy();
  stopBoard();
  void ctx?.close();
  raw = mic = ctx = gate = ear = out = board = filter = null;
}
const opened = (c: Call) => !c.muted && !c.deaf && !mine()?.q && (ios || !settings.peek().pushToTalk || talking.peek());
function applyGate(): void {
  const c = call.peek();
  if (!c || !gate || !ctx) return;
  const open = opened(c);
  gate.gain.setTargetAtTime(open ? 1 : 0, ctx.currentTime, 0.01);
}
function level(a: AnalyserNode, buf: Float32Array<ArrayBuffer>): number {
  a.getFloatTimeDomainData(buf);
  let n = 0;
  for (const x of buf) n += x * x;
  return Math.sqrt(n / buf.length);
}

/** The sound of one person: volume from 0 to 200 %. */
class Ear {
  gain = ctx!.createGain();
  extra = ctx!.createGain(); // what their screen sounds like
  meter = ctx!.createAnalyser();
  buf = new Float32Array(new ArrayBuffer(512 * 4));
  last = 0;
  hush = false;
  constructor(private user: string) {
    this.meter.fftSize = 512;
    this.gain.connect(out!);
    this.extra.connect(out!);
    this.gain.connect(this.meter);
    this.set();
  }
  set(v = ui.peek().volumes[this.user] ?? 1): void {
    for (const g of [this.gain, this.extra]) g.gain.setTargetAtTime(this.hush ? 0 : v, ctx!.currentTime, 0.02);
  }
  close(): void { this.gain.disconnect(); this.extra.disconnect(); }
}

// One connection for each other person in the call

class Peer {
  private pc: RTCPeerConnection | null = null;
  private making = false;
  private ignore = false;
  private sent = new Map<string, RTCRtpSender[]>();
  private player: HTMLAudioElement | null = null;
  private timer = 0;
  private restarted = false;
  private names: { cam?: string; screen?: string } = {};
  private got = new Map<string, MediaStream>();
  private wire: Wire | null = null;
  private side: Wire | null = null; // the sound of their screen
  private views: { cam?: View; screen?: View } = {};
  private gen = ''; // our connection, and the one of the other side
  private theirs = '';
  private held: any[] = [];
  ear: Ear;
  mode: 'wait' | 'direct' | 'private' | 'relay' = 'wait';

  /** `soon`: someone is already in the middle of this call, so it is worth waiting for them. */
  constructor(readonly user: string, readonly sess: string, private priv: boolean, soon: boolean) {
    this.ear = new Ear(user);
    this.path('connecting');
    if (soon) this.timer = window.setTimeout(() => this.begin(), 6000);
    else this.begin();
  }
  private begin(): void {
    clearTimeout(this.timer);
    if (this.priv || needs.has(this.user)) this.goPrivate(false);
    else if (!settings.peek().direct && !beside(this.user)) this.goPrivate(true); // nothing to wait for
    else {
      this.mode = 'direct';
      this.open();
      const held = this.held.filter((d) => d.g === this.held.at(-1).g);
      this.held = [];
      void (async () => { for (const d of held) await this.signal(d); })();
    }
  }

  private say(d: Record<string, unknown>): void { void api.signal(this.user, { ...d, g: this.gen, x: mySession(), to: this.sess }); }
  private path(p: Path, rtt?: number): void { paths.value = { ...paths.peek(), [this.user]: { path: p, rtt } }; }

  private open(): void {
    this.path('connecting');
    this.gen = Math.random().toString(36).slice(2, 10);
    this.theirs = '';
    this.making = this.ignore = this.restarted = false;
    const pc = new RTCPeerConnection({ iceServers: settings.peek().direct ? stun : [], bundlePolicy: 'max-bundle' });
    this.pc = pc;
    pc.onicecandidate = (e) => { if (allowed(e.candidate?.candidate ?? '')) this.say({ c: e.candidate?.toJSON() ?? null }); };
    pc.onnegotiationneeded = async () => {
      try {
        this.making = true;
        await pc.setLocalDescription();
        this.say({ d: clean(pc.localDescription!), n: this.streamNames() });
      } catch (e) { console.warn('offer', e); } finally { this.making = false; }
    };
    pc.ontrack = (e) => {
      const s = e.streams[0] ?? new MediaStream([e.track]);
      if (e.track.kind === 'audio' && s.id !== this.names.screen) return this.hear(s);
      if (e.track.kind === 'audio') this.hear(s, true);
      this.got.set(s.id, s);
      s.onremovetrack = () => { if (!s.getTracks().length) this.got.delete(s.id); this.showStreams(); };
      e.track.onmute = e.track.onunmute = () => this.showStreams();
      this.showStreams();
    };
    pc.onconnectionstatechange = () => {
      if (pc !== this.pc) return;
      if (pc.connectionState === 'connected') {
        clearTimeout(this.timer);
        this.restarted = false;
        this.path('direct');
        needs.delete(this.user);
      } else if (pc.connectionState === 'disconnected') this.path('connecting');
      else if (pc.connectionState === 'failed') {
        if (!this.restarted) {
          this.restarted = true;
          pc.restartIce();
          this.wait(9000);
        } else this.goPrivate(true);
      }
    };
    this.wait(16000);
    pc.addTrack(mic!, micStream());
    const c = call.peek()!;
    if (c.cam) this.show('cam', c.cam);
    if (c.screen) this.show('screen', c.screen);
  }
  private wait(ms: number): void {
    clearTimeout(this.timer);
    this.timer = window.setTimeout(() => this.pc && this.pc.connectionState !== 'connected' && this.goPrivate(true), ms);
  }

  private hear(s: MediaStream, extra = false): void {
    // Chrome only plays what comes from others inside an AudioContext when an element holds it too.
    const el = new Audio();
    el.srcObject = s;
    el.muted = true;
    void el.play().catch(() => undefined);
    if (!extra) this.player = el;
    ctx!.createMediaStreamSource(s).connect(extra ? this.ear.extra : this.ear.gain);
  }

  /** No direct way, or somebody hides their address: only voice, inside the encrypted links. */
  goPrivate(tell: boolean): void {
    if (this.mode === 'private' || this.mode === 'relay') return;
    this.mode = 'private';
    if (tell) this.say({ p: 1 });
    this.closePC();
    this.path('private');
    this.wire ??= new Wire(this.user, this.ear.gain);
    streams.value = without(streams.peek(), this.user);
    needs.add(this.user);
    encoder.start();
    window.setTimeout(tellNeed);
  }
  audio(b64: string): void {
    if (this.mode !== 'relay') this.goPrivate(false);
    this.wire!.take(b64);
  }

  /** Both of us are with the same person in the middle, or no longer. */
  relay(on: boolean): void {
    if (on === (this.mode === 'relay')) return;
    if (on) {
      const old = this.theirs;
      this.closePC();
      this.held = this.held.filter((d) => d.g !== old);
      this.theirs = old;
      this.mode = 'relay';
      this.wire ??= new Wire(this.user, this.ear.gain);
      this.path('relay');
      streams.value = without(streams.peek(), this.user);
      encoder.start();
      return;
    }
    this.mode = 'wait';
    this.closeViews();
    this.wire?.close();
    this.wire = null;
    this.path('connecting');
    // Someone else may take over in a moment.
    this.timer = window.setTimeout(() => this.begin(), needs.has(this.user) || this.priv ? 0 : 2500);
  }
  /** A piece of theirs that came through the middle. */
  piece(stream: number, key: boolean, data: string): void {
    if (this.mode !== 'relay') return;
    if (stream === 1) return this.wire!.take(data);
    if (stream === 4) return (this.side ??= new Wire(this.user, this.ear.extra, 2)).take(data);
    if (!canSee) return;
    const kind: Kind = stream === streamOf.cam ? 'cam' : 'screen';
    (this.views[kind] ??= new View(this.user, kind, () => (kind === 'screen' && this.side ? this.side.delay : this.wire?.delay ?? 0.15), () => this.showViews())).take(key, data);
  }
  /** What they say they are showing. */
  shows(v: VoiceUser): void {
    if (this.ear.hush !== !!v.q) { this.ear.hush = !!v.q; this.ear.set(); }
    if (this.mode !== 'relay') return;
    for (const [kind, now] of [['cam', v.c], ['screen', v.s]] as const) {
      if (now || !this.views[kind]) continue;
      this.views[kind]!.close();
      delete this.views[kind];
      if (kind === 'screen') { this.side?.close(); this.side = null; }
      this.showViews();
    }
  }
  private showViews(): void {
    const live = (k: Kind) => (this.views[k]?.live ? this.views[k]!.stream : undefined);
    streams.value = { ...streams.peek(), [this.user]: { cam: live('cam'), screen: live('screen') } };
  }
  private closeViews(): void {
    this.views.cam?.close();
    this.views.screen?.close();
    this.views = {};
    this.side?.close();
    this.side = null;
    streams.value = without(streams.peek(), this.user);
  }

  async signal(d: any): Promise<void> {
    if (d.n) this.names = d.n;
    if (this.mode === 'relay' || this.mode === 'wait') {
      if (d.p) needs.add(this.user);
      if (this.mode === 'relay' && d.g === this.theirs) return; // from a connection we both left
      this.held = [...this.held, d].slice(-60);
      if (this.mode === 'wait' && (d.p || d.d)) this.begin();
      return;
    }
    if (d.p) return this.goPrivate(false);
    if (this.mode === 'private' || !this.pc) return;
    if (d.g && this.theirs && d.g !== this.theirs && this.pc.remoteDescription) { // they started again
      this.closePC();
      this.open();
    }
    if (d.g) this.theirs = d.g;
    const pc = this.pc;
    const polite = me.peek() > this.user;
    try {
      if (d.d) {
        const clash = d.d.type === 'offer' && (this.making || pc.signalingState !== 'stable');
        this.ignore = !polite && clash;
        if (this.ignore) return;
        await pc.setRemoteDescription(clean(d.d));
        if (d.d.type === 'offer') {
          await pc.setLocalDescription();
          this.say({ d: clean(pc.localDescription!), n: this.streamNames() });
        }
        this.showStreams();
      } else if ('c' in d) {
        if (allowed(d.c?.candidate ?? '')) await pc.addIceCandidate(d.c ?? undefined).catch((e) => { if (!this.ignore) throw e; });
      } else if (d.n) this.showStreams();
    } catch (e) { console.warn('signal', e); }
  }

  private streamNames = () => ({ cam: call.peek()?.cam?.id, screen: call.peek()?.screen?.id });
  private showStreams(): void {
    const live = (id?: string) => { const s = id ? this.got.get(id) : undefined; return s?.getVideoTracks().some((t) => t.readyState === 'live') ? s : undefined; };
    streams.value = { ...streams.peek(), [this.user]: { cam: live(this.names.cam), screen: live(this.names.screen) } };
  }

  show(kind: 'cam' | 'screen', s: MediaStream | null): void {
    if (!this.pc) return;
    for (const x of this.sent.get(kind) ?? []) this.pc.removeTrack(x);
    this.sent.delete(kind);
    if (s) {
      const list = s.getTracks().map((t) => this.pc!.addTrack(t, s));
      this.sent.set(kind, list);
      for (const x of list) {
        if (x.track?.kind !== 'video') continue;
        const p = x.getParameters();
        p.encodings = [{ ...p.encodings?.[0], maxBitrate: kind === 'screen' ? 4_500_000 : 1_500_000 }];
        p.degradationPreference = kind === 'screen' ? 'maintain-resolution' : 'balanced';
        void x.setParameters(p).catch(() => undefined);
      }
    }
    this.say({ n: this.streamNames() });
  }

  async stats(): Promise<void> {
    if (!this.pc || this.pc.connectionState !== 'connected') return;
    for (const r of (await this.pc.getStats()).values()) {
      if (r.type === 'candidate-pair' && r.nominated && r.currentRoundTripTime !== undefined) this.path('direct', Math.round(r.currentRoundTripTime * 1000));
    }
  }

  private closePC(): void {
    clearTimeout(this.timer);
    const pc = this.pc;
    this.pc = null;
    if (pc) {
      pc.onconnectionstatechange = pc.onicecandidate = pc.onnegotiationneeded = pc.ontrack = null;
      pc.close();
    }
    if (this.player) this.player.srcObject = null;
    this.player = null;
    this.got.clear();
  }
  close(): void {
    this.closePC();
    this.ear.close();
    this.wire?.close();
    this.closeViews();
    paths.value = without(paths.peek(), this.user);
    streams.value = without(streams.peek(), this.user);
    speaking.value = without(speaking.peek(), this.user);
  }
}

let holder: MediaStream | null = null;
const micStream = () => (holder ??= new MediaStream([mic!]));

// Voice inside the links of the app

const inMode = (mode: Peer['mode']) => [...peers.values()].filter((p) => p.mode === mode).map((p) => p.user);

/** Turns our voice, or the sound of our screen, into small packets for those who are not direct. */
class Encoder {
  private enc: AudioEncoder | null = null;
  private stop = false;
  private n = 0;
  private quiet = 0;
  constructor(private screen = false) {}
  start(track = mic): void {
    if (this.enc || !track || !ctx || !('AudioEncoder' in window)) return;
    this.stop = false;
    this.enc = new AudioEncoder({
      output: (chunk) => {
        const to = this.screen ? [] : inMode('private');
        const relay = !!inMode('relay').length;
        if (!to.length && !relay) return;
        this.quiet = this.screen || speaking.peek()[me.peek()] ? 0 : this.quiet + 1;
        if (this.quiet > 8) return; // half a second without speaking: nothing to carry
        const b = new Uint8Array(4 + chunk.byteLength);
        new DataView(b.buffer).setUint32(0, this.n++);
        chunk.copyTo(b.subarray(4));
        const data = toB64(b);
        if (to.length) void api.sendAudio(to, data);
        if (relay) void api.sendMedia(this.screen ? 4 : 1, false, data);
      },
      error: (e) => console.warn('encoder', e),
    });
    this.enc.configure({ codec: 'opus', sampleRate: 48000, numberOfChannels: this.screen ? 2 : 1, bitrate: this.screen ? 96000 : 28000, opus: { frameDuration: 60000, application: this.screen ? 'audio' : 'voip' } } as AudioEncoderConfig);
    const read = soundOf(track, ctx, this.screen ? 2 : 1);
    void (async () => {
      while (!this.stop) {
        const { value, done } = await read.read();
        if (done || !value) break;
        if (this.enc?.state === 'configured' && this.enc.encodeQueueSize < 20) this.enc.encode(value);
        value.close();
      }
      await read.cancel().catch(() => undefined);
    })();
  }
  end(): void {
    this.stop = true;
    if (this.enc?.state !== 'closed') this.enc?.close();
    this.enc = null;
  }
}
const encoder = new Encoder();
const screenEncoder = new Encoder(true);
let screenSound: MediaStreamAudioDestinationNode | null = null;
const feeds: { cam?: Feed; screen?: Feed } = {};

/** Keeps the video that goes through the middle as the call is now. */
function feed(): void {
  const c = call.peek();
  const relay = !!c && !!inMode('relay').length;
  for (const kind of ['cam', 'screen'] as const) {
    const s = relay && canShow && !mine()?.b ? c![kind] : null;
    if (feeds[kind]?.stream === (s ?? undefined)) continue;
    feeds[kind]?.close();
    delete feeds[kind];
    if (kind === 'screen') {
      screenEncoder.end();
      screenSound?.disconnect();
      screenSound = null;
    }
    if (!s) continue;
    feeds[kind] = new Feed(kind, s);
    if (kind === 'screen' && s.getAudioTracks().length && ctx) {
      screenSound = new MediaStreamAudioDestinationNode(ctx, { channelCount: 2 });
      ctx.createMediaStreamSource(new MediaStream(s.getAudioTracks())).connect(screenSound);
      screenEncoder.start(screenSound.stream.getAudioTracks()[0]);
    }
  }
}

/** Plays the packets of one person, waiting a little so gaps are not heard. */
class Wire {
  private dec: AudioDecoder;
  private next = 0;
  delay = 0.18;
  private last = -1;
  private at = 0;
  constructor(user: string, private to: AudioNode, channels = 1) {
    this.dec = new AudioDecoder({
      output: (d) => {
        const now = ctx?.currentTime ?? 0;
        if (!ctx) return d.close();
        const buf = ctx.createBuffer(d.numberOfChannels, d.numberOfFrames, d.sampleRate);
        const pcm = new Float32Array(new ArrayBuffer(d.numberOfFrames * 4));
        for (let i = 0; i < d.numberOfChannels; i++) {
          d.copyTo(pcm, { planeIndex: i, format: 'f32-planar' });
          buf.copyToChannel(pcm, i);
        }
        d.close();
        if (this.next < now) { // it ran dry: wait more from now on
          if (this.next > now - 1.5 && this.next) this.delay = Math.min(1.2, this.delay * 1.35);
          this.next = now + this.delay;
        } else if (this.next > now + this.delay * 2 + 0.6) return; // too far behind: catch up
        const src = ctx.createBufferSource();
        src.buffer = buf;
        src.connect(this.to);
        src.start(this.next);
        this.next += buf.duration;
      },
      error: (e) => console.warn('decoder', user, e),
    });
    this.dec.configure({ codec: 'opus', sampleRate: 48000, numberOfChannels: channels });
  }
  take(b64: string): void {
    const b = fromB64(b64);
    if (b.length < 5 || this.dec.state !== 'configured') return;
    const n = new DataView(b.buffer).getUint32(0);
    if (n <= this.last && n > this.last - 1000) return;
    this.last = n;
    this.dec.decode(new EncodedAudioChunk({ type: 'key', timestamp: (this.at += 60000), duration: 60000, data: b.subarray(4) }));
  }
  close(): void { if (this.dec.state !== 'closed') this.dec.close(); }
}

// The call itself

const peers = new Map<string, Peer>();
const needs = new Set<string>(); // there is no direct way to them
let beat = 0;
let stats = 0;

const others = (c: Call) => (voice.peek()[c.space] ?? []).filter((v) => v.ch === c.ch && v.user !== me.peek());
const mine = () => (voice.peek()[call.peek()?.space ?? ''] ?? []).find((v) => v.user === me.peek());
const mySession = () => mine()?.x ?? '';

function sync(): void {
  const c = call.peek();
  if (!c || !ctx) return;
  const list = others(c);
  for (const [id, p] of peers) {
    const v = list.find((x) => x.user === id);
    if (!v || (v.x && v.x !== p.sess)) {
      p.close();
      peers.delete(id);
      if (!v) sound.left();
    }
  }
  const via = mine()?.v;
  for (const v of list) {
    const p = peers.get(v.user) ?? add(v);
    p.relay(!!via && v.v === via);
    p.shows(v);
  }
  for (const id of needs) if (!list.some((v) => v.user === id)) needs.delete(id);
  feed();
  applyGate();
  if (list.length && !c.had) {
    if (c.ringing) sound.stopRing();
    const private1 = peekSpace(c.space)?.kind !== 'community';
    update({ ringing: false, had: true, since: private1 ? Date.now() : c.since });
  } else if (!list.length && c.had && peekSpace(c.space)?.kind === 'dm') void leaveCall(); // they hung up
}
function add(v: VoiceUser): Peer {
  const soon = settings.peek().callRelay !== 'off' && (!!v.v || !!mine()?.v);
  const p = new Peer(v.user, v.x ?? '', hides() || !!v.r, soon);
  peers.set(v.user, p);
  sound.joined();
  return p;
}

const flags = (c: Call) => ({ m: c.muted || c.noMic, d: c.deaf, c: !!c.cam, s: !!c.screen, r: c.hidden, n: needs.size > 0 });
const tell = () => { const c = call.peek(); if (c) void api.setVoice(flags(c)); };
/** Someone in the middle would help: the app looks for them. */
const tellNeed = () => { if (needs.size && !mine()?.n) tell(); };

export async function joinCall(space: string, ch: string, ring = false): Promise<void> {
  const now = call.peek();
  if (now?.space === space && now.ch === ch) return;
  if (now) await leaveCall();
  incomingCall.value = null;
  sound.stopRing();
  call.value = { space, ch, since: Date.now(), ...preset.peek(), cam: null, screen: null, hidden: hides(), noMic: false, ringing: ring, had: false };
  try {
    await openSound();
    if (call.peek()?.space !== space) return;
    await api.joinVoice(space, ch, flags(call.peek()!));
  } catch (e) {
    closeSound();
    call.value = null;
    throw e;
  }
  applyGate();
  sync();
  void watchKeys();
  if (ring && !others(call.peek()!).length) {
    void api.ring(space, true, false);
    sound.ring(true);
    window.setTimeout(() => call.peek()?.ringing && call.peek()!.space === space && (sound.stopRing(), void api.ring(space, false, false), update({ ringing: false })), 45000);
  } else update({ ringing: false });
  const buf = new Float32Array(new ArrayBuffer(512 * 4));
  let heard = 0;
  beat = window.setInterval(() => {
    const t = Date.now();
    const next: Record<string, boolean> = {};
    const c = call.peek();
    if (!c || !ear) return;
    const open = opened(c);
    if (open && level(ear, buf) > 0.012 || boardOn.peek()) heard = t;
    if ((open || boardOn.peek()) && t - heard < 350) next[me.peek()] = true;
    for (const [id, p] of peers) {
      if (level(p.ear.meter, p.ear.buf) > 0.006) p.ear.last = t;
      if (t - p.ear.last < 350) next[id] = true;
    }
    if (Object.keys(next).join() !== Object.keys(speaking.peek()).join()) speaking.value = next;
  }, 90);
  stats = window.setInterval(() => peers.forEach((p) => void p.stats()), 4000);
}

/** `moved`: the call goes on in another device of ours. */
export async function leaveCall(moved = false): Promise<void> {
  const c = call.peek();
  if (!c) return;
  const s = peekSpace(c.space);
  const alone = !others(c).length;
  clearInterval(beat);
  clearInterval(stats);
  sound.stopRing();
  for (const p of peers.values()) p.close();
  peers.clear();
  needs.clear();
  encoder.end();
  screenEncoder.end();
  screenSound = null;
  for (const kind of ['cam', 'screen'] as const) { feeds[kind]?.close(); delete feeds[kind]; }
  seen.clear();
  talking.value = false;
  held = false;
  void api.holdKeys(false);
  c.cam?.getTracks().forEach((t) => t.stop());
  c.screen?.getTracks().forEach((t) => t.stop());
  closeSound();
  holder = null;
  call.value = null;
  speaking.value = {};
  if (moved) return sound.left();
  if (s && s.kind !== 'community' && c.ringing) void api.ring(c.space, false, false);
  await api.leaveVoice();
  // The last one to leave writes down that there was a call.
  if (s && s.kind !== 'community' && alone) void api.send(c.space, c.ch, { text: '', kind: 'call', dur: !c.had ? 0 : Math.round((Date.now() - c.since) / 1000) }).catch(() => undefined);
  sound.left();
}

/** How the next call starts. */
export const preset = signal({ muted: false, deaf: false });

export function toggleMute(): void {
  const c = call.peek();
  if (!c) {
    const p = preset.peek();
    preset.value = p.deaf ? { deaf: false, muted: false } : { deaf: false, muted: !p.muted };
    sound.muted(preset.peek().muted);
    return;
  }
  update(c.deaf ? { deaf: false, muted: false } : { muted: !c.muted });
  after();
  sound.muted(call.peek()!.muted);
}
export function toggleDeaf(): void {
  const c = call.peek();
  if (!c) {
    preset.value = { ...preset.peek(), deaf: !preset.peek().deaf };
    sound.muted(preset.peek().deaf);
    return;
  }
  update({ deaf: !c.deaf });
  after();
  sound.muted(call.peek()!.deaf);
}
function after(): void {
  const c = call.peek()!;
  preset.value = { muted: c.muted, deaf: c.deaf };
  if (out && ctx) out.gain.setTargetAtTime(c.deaf ? 0 : 1, ctx.currentTime, 0.01);
  applyGate();
  tell();
}

async function toggleStream(kind: 'cam' | 'screen', open: () => Promise<MediaStream>): Promise<void> {
  const c = call.peek();
  if (!c) return;
  if (c[kind]) {
    c[kind]!.getTracks().forEach((t) => t.stop());
    update({ [kind]: null });
    peers.forEach((p) => p.show(kind, null));
    feed();
    return tell();
  }
  if (mine()?.b) throw new Error('no_video_here');
  if (c.hidden && !middle.peek().via) throw new Error('private_video');
  if (peers.size && [...peers.values()].every((p) => p.mode === 'private')) throw new Error('no_direct_video');
  const s = await open();
  if (!call.peek()) return s.getTracks().forEach((t) => t.stop());
  s.getVideoTracks()[0].onended = () => { if (call.peek()?.[kind] === s) void toggleStream(kind, open); };
  update({ [kind]: s });
  peers.forEach((p) => p.show(kind, s));
  feed();
  tell();
}
export const toggleCam = () => toggleStream('cam', () => navigator.mediaDevices.getUserMedia({ video: { deviceId: settings.peek().camera ? { ideal: settings.peek().camera } : undefined, width: { ideal: 1280 }, height: { ideal: 720 }, frameRate: { ideal: 30 } } }));
export const toggleScreen = () => toggleStream('screen', () => navigator.mediaDevices.getDisplayMedia({ video: { frameRate: { ideal: 30 } }, audio: true }));

export const voiceVolume = {
  has: (id: string) => peers.has(id),
  set: (id: string, v: number) => peers.get(id)?.ear.set(v),
};

/** Whose video we have in front: the rest does not travel. 1 is the camera, 2 the screen. */
const seen = new Map<string, number>();
export function look(users: Record<string, number>): void {
  if (Object.keys(users).length === seen.size && Object.entries(users).every(([id, n]) => seen.get(id) === n)) return;
  seen.clear();
  for (const [id, n] of Object.entries(users)) seen.set(id, n);
  if (call.peek()) void api.watch(users);
}

// The board of sounds

let playing: AudioBufferSourceNode | null = null;
export const boardVolume = (v: number) => { if (board) board.gain.value = v; };
export function stopBoard(): void {
  const now = playing;
  playing = null;
  boardOn.value = '';
  try { now?.stop(); } catch { /* it had not started */ }
}
/** Plays a sound of a community for everybody in the call. */
export async function playBoard(space: string, id: string): Promise<void> {
  const c = call.peek();
  if (boardOn.peek() === id) return stopBoard();
  if (!c || !ctx || !board) return;
  if (c.muted || c.deaf || mine()?.q) throw new Error('muted');
  let data: ArrayBuffer | null = null;
  for (let i = 0; !data && i < 20; i++) {
    const r = await fetch(assetURL(space, id));
    if (r.ok) data = await r.arrayBuffer();
    else {
      if (!i) void api.fetchAsset(space, id).catch(() => undefined);
      await new Promise((ok) => setTimeout(ok, 400));
    }
  }
  if (!data) throw new Error('unreachable');
  const buffer = await ctx.decodeAudioData(data);
  if (!ctx || !board) return;
  stopBoard();
  const src = ctx.createBufferSource();
  src.buffer = buffer;
  board.gain.value = settings.peek().boardVolume;
  src.connect(board);
  src.onended = () => { if (playing === src) { playing = null; boardOn.value = ''; } };
  playing = src;
  boardOn.value = id;
  src.start(0, 0, 10);
}

/** After changing the microphone, the speaker or the filters. */
export async function refreshDevices(): Promise<void> {
  if (!ctx) return;
  if ('setSinkId' in ctx) await (ctx as any).setSinkId(settings.peek().speaker || '').catch(() => undefined);
  if (board) board.gain.value = settings.peek().boardVolume;
  await openMic();
  applyGate();
  tell();
}

export function answer(): Promise<void> {
  const r = incomingCall.peek();
  return r ? joinCall(r.space, dmCh) : Promise.resolve();
}
export function decline(): void {
  const r = incomingCall.peek();
  if (!r) return;
  incomingCall.value = null;
  sound.stopRing();
  void api.ring(r.space, false, true);
}

if (ios) hooks.systemCall = async (action, space) => {
  const pending = incomingCall.peek();
  const active = call.peek();
  if (action === 'end' && active?.space === space) {
    await leaveCall();
    return true;
  }
  if (action === 'audio' && active?.space === space) {
    await ctx?.resume();
    return true;
  }
  if ((action === 'mute' || action === 'unmute') && active?.space === space) {
    if (active.muted !== (action === 'mute')) toggleMute();
    return true;
  }
  if (pending?.space !== space) return false;
  if (action === 'end') decline();
  if (action === 'dismiss') {
    incomingCall.value = null;
    sound.stopRing();
  }
  if (action === 'fallback') {
    incomingCall.value = { ...pending, system: false };
    if (!active && !pending.quiet) sound.ring(false);
  }
  if (action === 'answer') {
    await answer();
    if (call.peek()?.space !== space) return false;
    if (call.peek()?.noMic) {
      await leaveCall();
      return false;
    }
    go({ space, ch: dmCh });
  }
  return true;
};

on('voice', (d: { space: string; users: VoiceUser[] | null }) => {
  if (call.peek()?.space === d.space) sync();
  const r = incomingCall.peek();
  if (r?.space === d.space && !(d.users ?? []).some((u) => u.user === r.from)) { // they hung up
    incomingCall.value = null;
    sound.stopRing();
  }
});
on('voice.signal', (d: { from: string; space: string; ch: string; data: any }) => {
  const c = call.peek();
  if (!c || !ctx || c.space !== d.space || c.ch !== d.ch) return;
  if (d.data.to && mySession() && d.data.to !== mySession()) return; // for an earlier call of ours
  let p = peers.get(d.from);
  if (p && d.data.x && p.sess && p.sess !== d.data.x) {
    p.close();
    peers.delete(d.from);
    p = undefined;
  }
  p ??= add({ user: d.from, ch: d.ch, at: 0, x: d.data.x });
  void p.signal(d.data);
});
on('voice.audio', (d: { from: string; data: string }) => {
  if (call.peek()) peers.get(d.from)?.audio(d.data);
});
on('ring', (d: { space: string; from: string; on: boolean; no: boolean; quiet: boolean }) => {
  if (d.on) {
    if (call.peek()?.space === d.space) return;
    if (ios && incomingCall.peek()?.system) return;
    const system = ios && !call.peek() && !d.quiet;
    incomingCall.value = { space: d.space, from: d.from, quiet: d.quiet, system };
    if (!system && !d.quiet && !call.peek()) sound.ring(false);
    return;
  }
  if (incomingCall.peek()?.space === d.space && !d.no) {
    incomingCall.value = null;
    sound.stopRing();
  }
  const c = call.peek();
  if (d.no && c?.space === d.space && c.ringing && peekSpace(c.space)?.kind === 'dm') void leaveCall();
});
on('voice.media', (list: { from: string; s: number; k: boolean; d: string }[]) => {
  if (call.peek()) for (const x of list ?? []) peers.get(x.from)?.piece(x.s, x.k, x.d);
});
on('voice.relay', (d: { via: string; node: boolean; me: boolean }) => {
  middle.value = d;
  sync();
  if (d.via && seen.size) void api.watch(Object.fromEntries(seen));
});
on('voice.key', (d: { s: number; late?: boolean }) => feeds[d.s === streamOf.cam ? 'cam' : 'screen']?.key(d.late));
on('voice.want', (d: { cam: boolean; screen: boolean; lostCam: number; lostScreen: number; lag: number }) => {
  feeds.cam?.news(d.cam, d.lostCam, d.lag);
  feeds.screen?.news(d.screen, d.lostScreen, d.lag);
});
on('voice.moved', () => void leaveCall(true));
on('voice.out', () => void leaveCall(true));
on('offline', () => {
  incomingCall.value = null;
  sound.stopRing();
  void leaveCall();
});

// Keys. With permission they also work while another program, such as a game, is in front.

let held = false; // the app itself watches them
async function watchKeys(): Promise<void> { held = !!call.peek() && (await api.holdKeys(true)); }
effect(() => {
  const s = settings.value;
  void [s.pushToTalk, s.muteKey, s.globalKeys];
  if (call.peek()) void watchKeys();
});
const talk = (down: boolean) => {
  if (down === talking.peek()) return;
  talking.value = down;
  if (down) applyGate(); else setTimeout(applyGate, 180);
};
/** Typing is not talking: a letter in a text box stays a letter. */
const typing = (code: string) => /^(Key|Digit|Numpad|Space|Back|Bracket|Semi|Quote|Comma|Period|Slash|Minus|Equal|Intl)/.test(code)
  && document.hasFocus() && !!document.activeElement?.matches('input,textarea,[contenteditable]');
on('keys', (d: { key: 'talk' | 'mute'; down: boolean }) => {
  if (!call.peek()) return;
  const s = settings.peek();
  if (d.key === 'talk') talk(d.down && !typing(s.pushToTalk));
  else if (d.down && !typing(s.muteKey)) toggleMute();
});
window.addEventListener('keydown', (e) => {
  const s = settings.peek();
  if (ios || !call.peek() || held || e.repeat || typing(e.code)) return;
  if (s.pushToTalk && e.code === s.pushToTalk) talk(true);
  else if (s.muteKey && e.code === s.muteKey && !e.ctrlKey && !e.altKey) toggleMute();
});
window.addEventListener('keyup', (e) => { if (!held && e.code === settings.peek().pushToTalk) talk(false); });
window.addEventListener('blur', () => { if (!held) talk(false); });
