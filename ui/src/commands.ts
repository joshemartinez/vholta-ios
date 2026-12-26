import { api } from './api';
import { t, tn, why, type Key } from './i18n';
import { allUsers, channelOf, go, has, me, nameOf, openAt, side, userOf } from './store';
import { P, type Draft, type Space } from './types';
import { confirmBox, toast } from './ui/kit';
import { askRemove, messageUser } from './ui/people';
import { openInvite, askJoin, askPoll, askLeave } from './ui/places';
import { startCall } from './ui/calls';
import { exportChat } from './ui/export';
import { askPlan, mayPlan } from './ui/plans';
import { search } from './ui/search';

interface Where { s: Space; ch: string }
export interface Command {
  name: string; args?: Key; text: Key; when?: (w: Where) => boolean;
  /** Returns a message to send, or nothing when the command does it all. */
  run: (arg: string, w: Where) => Promise<Draft | void> | Draft | void;
}

const can = (p: number) => (w: Where) => has(channelOf(w.s, w.ch)?.perms ?? 0, p) || has(w.s.perms, p);
const community = (w: Where) => w.s.kind === 'community';

/** Finds a person by mention, name or tag. */
function person(arg: string, w: Where): { id: string; rest: string } {
  const m = /^<@([\w-]+)>\s*/.exec(arg);
  if (m) return { id: m[1], rest: arg.slice(m[0].length) };
  const first = arg.split(/\s+/)[0].replace(/^@/, '').toLowerCase();
  const all = w.s.members.map((x) => x.id).concat(allUsers().map((u) => u.id));
  const id = all.find((x) => nameOf(x, w.s).toLowerCase() === first || userOf(x).name.toLowerCase() === first || userOf(x).tag.toLowerCase() === (first.startsWith('#') ? first : '#' + first));
  if (!id || !first) throw new Error('not_found');
  return { id, rest: arg.trim().slice(arg.trim().split(/\s+/)[0].length).trim() };
}
const roll = (n: number) => 1 + (crypto.getRandomValues(new Uint32Array(1))[0] % n);
const pick = <T,>(l: T[]) => l[roll(l.length) - 1];
const withText = (tail: string) => (arg: string): Draft => ({ text: (arg + ' ' + tail).trim() });

/** "10m", "2h", "3d" or plain minutes. */
export function minutes(s: string): number {
  const m = /^(\d+)\s*(s|m|h|d|w)?$/i.exec(s.trim());
  if (!m) return NaN;
  return Math.max(1, Math.round(+m[1] * ({ s: 1 / 60, m: 1, h: 60, d: 1440, w: 10080 }[(m[2] ?? 'm').toLowerCase()] ?? 1)));
}
async function patchChannel(w: Where, p: Record<string, unknown>) {
  const c = channelOf(w.s, w.ch)!;
  await api.putChannel(w.s.id, { ...c, ...p });
}

export const commands: Command[] = [
  { name: 'help', text: 'cmd.help', run: () => { const l = commands.map((c) => '/' + c.name).join(' '); toast(l); } },
  { name: 'me', args: 'cmd.aText', text: 'cmd.me', run: (a) => (a ? { text: a, kind: 'me' } : undefined) },
  {
    name: 'roll', args: 'cmd.aDice', text: 'cmd.roll', run: (a) => {
      const m = /^(\d{0,2})d(\d{1,4})\s*([+-]\s*\d{1,4})?$/i.exec(a.trim() || '1d6') ?? /^()(\d{1,4})()$/.exec(a.trim());
      if (!m || !+m[2]) throw new Error('bad_dice');
      const n = Math.min(20, Math.max(1, +(m[1] || 1)));
      const plus = +(m[3] ?? '0').replace(/\s/g, '') || 0;
      const all = Array.from({ length: n }, () => roll(+m[2]));
      const sum = all.reduce((x, y) => x + y, plus);
      const extra = plus ? ` ${plus > 0 ? '+' : '−'} ${Math.abs(plus)}` : '';
      return { kind: 'roll', text: `${n}d${m[2]}${extra}: ${all.join(' + ')}${extra} = ${sum}` };
    },
  },
  { name: '8ball', args: 'cmd.aQuestion', text: 'cmd.ball', run: (a) => ({ text: `${a ? `> ${a}\n` : ''}🎱 ${pick(t('ball.answers').split('|'))}` }) },
  { name: 'roulette', text: 'cmd.roulette', run: () => ({ kind: 'me', text: t(roll(6) === 1 ? 'roulette.bang' : 'roulette.click') }) },
  { name: 'coin', text: 'cmd.coin', run: () => ({ kind: 'me', text: t(roll(2) === 1 ? 'coin.heads' : 'coin.tails') }) },
  { name: 'shrug', args: 'cmd.aText', text: 'cmd.shrug', run: withText('¯\\\\\\_(ツ)\\_/¯') },
  { name: 'tableflip', args: 'cmd.aText', text: 'cmd.flip', run: withText('(╯°□°)╯︵ ┻━┻') },
  { name: 'unflip', args: 'cmd.aText', text: 'cmd.unflip', run: withText('┬─┬ノ( º \\_ ºノ)') },
  { name: 'spoiler', args: 'cmd.aText', text: 'cmd.spoiler', run: (a) => (a ? { text: `||${a}||` } : undefined) },
  { name: 'poll', text: 'cmd.poll', run: (a, w) => askPoll(w.s, w.ch, a) },
  { name: 'event', text: 'plan.new', when: (w) => mayPlan(w.s), run: (_, w) => askPlan(w.s) },
  { name: 'nick', args: 'cmd.aNick', text: 'cmd.nick', when: (w) => community(w) && can(P.nick)(w), run: (a, w) => api.setNick(w.s.id, me.value, a) },
  {
    name: 'status', args: 'cmd.aStatus', text: 'cmd.status', run: async (a) => {
      const [first, ...rest] = a.split(/\s+/);
      const known = ['online', 'idle', 'dnd', 'invisible'].includes(first);
      const now = userOf(me.value).status;
      await api.setStatus(known ? first : now === 'offline' ? 'online' : now, known ? rest.join(' ') : a);
    },
  },
  {
    name: 'msg', args: 'cmd.aUserText', text: 'cmd.msg', run: async (a, w) => {
      const { id, rest } = person(a, w);
      if (!rest) return messageUser(id);
      await api.send(await api.openDM(id), 'dm', { text: rest });
      toast(t('msg.sentTo', { name: nameOf(id) }), 'ok');
    },
  },
  { name: 'whois', args: 'cmd.aUser', text: 'cmd.whois', run: (a, w) => { const { id } = person(a, w); const u = userOf(id); toast(`${nameOf(id, w.s)} · ${u.tag} · ${t(('status.' + u.status) as Key)}${u.link ? ' · ' + t(('link.' + u.link) as Key) : ''}`); } },
  { name: 'call', text: 'cmd.call', when: (w) => !community(w), run: (_, w) => startCall('', w.s.id) },
  { name: 'topic', args: 'cmd.aText', text: 'cmd.topic', when: (w) => community(w) && can(P.channels)(w), run: (a, w) => patchChannel(w, { topic: a }) },
  {
    name: 'slow', args: 'cmd.aSeconds', text: 'cmd.slow', when: (w) => community(w) && can(P.channels)(w), run: async (a, w) => {
      const n = Math.min(21600, Math.max(0, parseInt(a || '0', 10) || 0));
      await patchChannel(w, { slow: n });
      toast(n ? t('cmd.slowOn', { n }) : t('cmd.slowOff'), 'ok');
    },
  },
  {
    name: 'burn', args: 'cmd.aTime', text: 'cmd.burn', when: (w) => !community(w) || can(P.channels)(w), run: async (a, w) => {
      const n = /^(0|off|no)?$/i.test(a.trim()) ? 0 : minutes(a) * 60;
      if (Number.isNaN(n)) throw new Error('bad_time');
      if (community(w)) await patchChannel(w, { ttl: n });
      else await api.updateMeta(w.s.id, { ttl: n });
      if (community(w)) toast(t(n ? 'burn.on' : 'burn.off'), 'ok');
    },
  },
  { name: 'kick', args: 'cmd.aUser', text: 'cmd.kick', when: (w) => community(w) && can(P.kick)(w), run: (a, w) => void askRemove(w.s, person(a, w).id, false) },
  { name: 'ban', args: 'cmd.aUser', text: 'cmd.ban', when: (w) => community(w) && can(P.ban)(w), run: (a, w) => void askRemove(w.s, person(a, w).id, true) },
  { name: 'unban', args: 'cmd.aUser', text: 'cmd.unban', when: (w) => community(w) && can(P.ban)(w), run: (a, w) => api.unban(w.s.id, person(a, w).id) },
  {
    name: 'mute', args: 'cmd.aUserTime', text: 'cmd.mute', when: (w) => community(w) && can(P.timeout)(w), run: async (a, w) => {
      const { id, rest } = person(a, w);
      const n = rest ? minutes(rest) : 10;
      if (Number.isNaN(n)) throw new Error('bad_time');
      await api.timeout(w.s.id, id, n);
      toast(tn('cmd.muted', n, { name: nameOf(id, w.s) }), 'ok');
    },
  },
  { name: 'unmute', args: 'cmd.aUser', text: 'cmd.unmute', when: (w) => community(w) && can(P.timeout)(w), run: (a, w) => api.timeout(w.s.id, person(a, w).id, 0) },
  {
    name: 'purge', args: 'cmd.aNumber', text: 'cmd.purge', when: (w) => community(w) && can(P.messages)(w), run: async (a, w) => {
      const n = Math.min(100, parseInt(a, 10) || 0);
      if (!n) throw new Error('bad_number');
      if ((await confirmBox({ title: tn('cmd.purgeQ', n), text: t('msg.deleteText'), ok: t('ui.delete'), danger: true })) === null) return;
      const p = await api.messages(w.s.id, w.ch, '', '', n);
      await api.del(w.s.id, p.msgs.map((m) => m.id));
    },
  },
  { name: 'invite', text: 'cmd.invite', when: (w) => community(w) && can(P.invite)(w), run: (_, w) => openInvite(w.s) },
  { name: 'join', args: 'cmd.aCode', text: 'cmd.join', run: (a) => askJoin(a) },
  { name: 'leave', text: 'cmd.leave', when: (w) => w.s.kind !== 'dm', run: (_, w) => void askLeave(w.s) },
  { name: 'search', args: 'cmd.aText', text: 'cmd.search', run: (a) => { side.value = 'search'; search.start(a); } },
  { name: 'export', text: 'cmd.export', run: (_, w) => exportChat(w.s, w.ch) },
  { name: 'top', text: 'cmd.top', run: async (_, w) => { const first = await firstMessage(w); if (first) openAt(w.s.id, w.ch, first); } },
  { name: 'home', text: 'cmd.home', run: () => go({ page: 'friends' }) },
];

async function firstMessage(w: Where): Promise<string> {
  let id = '';
  let page = await api.messages(w.s.id, w.ch, '', '', 200);
  while (page.msgs.length) {
    id = page.msgs[0].id;
    if (!page.older) break;
    page = await api.messages(w.s.id, w.ch, 'before', id, 200);
  }
  return id;
}

export const usable = (w: Where) => commands.filter((c) => !c.when || c.when(w));

/** Runs a line that starts with "/". Returns what to send, null when it is already done and undefined when it is not a command. */
export async function runCommand(line: string, w: Where): Promise<Draft | null | undefined> {
  const m = /^\/([\w8]+)(?:\s+([\s\S]*))?$/.exec(line);
  if (!m) return undefined;
  const alias: Record<string, string> = { w: 'msg', whisper: 'msg', dm: 'msg', room: 'join', dice: 'roll', part: 'leave', timeout: 'mute', '?': 'help' };
  const name = m[1].toLowerCase();
  const c = usable(w).find((x) => x.name === (alias[name] ?? name));
  if (!c) {
    toast(t('cmd.unknown', { name }), 'bad');
    return null;
  }
  try {
    return (await c.run((m[2] ?? '').trim(), w)) ?? null;
  } catch (e) {
    toast(why(e), 'bad');
    return null;
  }
}
