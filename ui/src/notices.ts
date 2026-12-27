import { effect } from '@preact/signals';
import { api } from './api';
import { lang, t, until, why } from './i18n';
import { plainText } from './md';
import { ios, phone } from './phone';
import { channelOf, dmCh, go, me, nameOf, on, openAt, peekSpace, settings, userOf, view, online, side, thread, totalPings } from './store';
import { sound } from './sound';
import type { Msg, Plan, User } from './types';
import { focused } from './ui/chat';
import { spaceName, toast } from './ui/kit';
import { openPlans } from './ui/plans';

// What happens turned into sounds, Windows notices and messages inside the app

const away = () => !focused.peek();
const dnd = () => userOf(me.peek()).status === 'dnd';
let lastTone = 0;
function tone(play: () => void): void {
  if (Date.now() - lastTone < 350) return;
  lastTone = Date.now();
  play();
}
function tell(title: string, text: string, tag: string): void {
  const s = settings.peek();
  if (away() && s.notify && !dnd()) void api.toast(ios && !s.notifyText ? 'Vholta' : title, s.notifyText ? text : t('ntf.hiddenText'), tag);
}

on('notify', (d: { space: string; ch: string; msg: Msg; ping: boolean }) => {
  const s = peekSpace(d.space);
  if (!s || dnd()) return;
  const v = view.peek();
  const here = !away() && v.space === d.space && (v.ch === d.ch || (side.peek() === 'thread' && thread.peek()?.room === d.ch));
  if (settings.peek().sound && !here && !(ios && away())) tone(() => (d.ping ? sound.playMention() : sound.playMessage()));
  if (ios) return; // the engine already handed the message to iOS
  const who = d.msg.bot ? d.msg.botName ?? 'bot' : nameOf(d.msg.from, s);
  const c = channelOf(s, d.ch);
  const title = s.kind === 'community' ? `${who} · #${c?.name ?? ''} (${s.name})` : s.kind === 'group' ? `${who} · ${spaceName(s)}` : who;
  const text = plainText([d.msg.title, d.msg.text].filter(Boolean).join(': '), s) || (d.msg.kind === 'sticker' ? t('sticker.one') : d.msg.files?.length ? (d.msg.files[0].voice ? t('msg.voice') : d.msg.files[0].name) : d.msg.poll?.q ?? '');
  tell(title, text.slice(0, 180), `${d.space}/${d.ch}/${d.msg.id}`);
});
on('plan', (d: { space: string; plan: Plan; stage: 'soon' | 'now' }) => {
  const s = peekSpace(d.space);
  if (!s) return;
  const text = d.stage === 'now' ? t('plan.starts', { name: d.plan.title }) : t('plan.soon', { name: d.plan.title, t: until(d.plan.at) });
  toast(text, 'info', () => openPlans(s));
  if (settings.peek().sound && !dnd()) tone(() => sound.playMention());
  tell(spaceName(s), text, 'plan/' + s.id);
});
on('friend.request', (u: User) => {
  if (settings.peek().sound && !dnd()) tone(() => sound.playMention());
  tell('Vholta', t('ntf.friend', { name: u.name || u.tag }), 'friends');
  if (!away()) toast(t('ntf.friend', { name: u.name || u.tag }), 'info', () => go({ page: 'friends' }));
});
on('friend.accepted', (u: User) => {
  toast(t('ntf.accepted', { name: u.name || u.tag }), 'ok', () => void api.openDM(u.id).then((id) => go({ space: id, ch: dmCh })));
  tell('Vholta', t('ntf.accepted', { name: u.name || u.tag }), 'friends');
});
on('ring', (d: { space: string; from: string; on: boolean; no: boolean; quiet: boolean }) => {
  if (!ios && d.on && !d.quiet) tell(t('call.incoming'), nameOf(d.from), `${d.space}/${dmCh}/`);
  if (d.no) toast(t('call.declined', { name: nameOf(d.from) }));
});
on('removed', (d: { name: string; by: string; kind: string; reason?: string }) =>
  toast(t(d.kind === 'ban' ? 'gone.ban' : d.kind === 'close' ? 'gone.close' : 'gone.kick', { name: d.name }) + (d.reason ? ' · ' + d.reason : ''), 'bad'));
on('join.failed', (d: { name: string; why: string }) => toast(t('join.failed', { name: d.name || '…', why: why(d.why) }), 'bad'));
on('group.added', (d: { space: string; by: string }) => toast(t('ntf.group', { name: nameOf(d.by) }), 'info', () => go({ space: d.space, ch: dmCh })));
on('error', (d: { code: string }) => toast(why(d.code), 'bad'));
let pendingOpen = '';
function openNotice(tag: string): void {
  if (!online.peek()) {
    if (ios) pendingOpen = tag;
    return;
  }
  pendingOpen = '';
  if (tag === 'friends') return go({ page: 'friends' });
  if (tag.startsWith('plan/')) { const s = peekSpace(tag.slice(5)); return void (s && openPlans(s)); }
  const i = tag.indexOf('/'); // space/channel/message, or space/channel/thread/message
  const j = tag.lastIndexOf('/');
  if (i > 0 && j > i && peekSpace(tag.slice(0, i))) openAt(tag.slice(0, i), tag.slice(i + 1, j), tag.slice(j + 1));
}
on('open', openNotice);

if (ios) effect(() => {
  const active = online.value;
  phone?.badge?.(active && settings.value.notify ? totalPings.value : 0);
  if (active && pendingOpen) openNotice(pendingOpen);
});

effect(() => {
  document.documentElement.lang = lang.value;
  void api.trayText('Vholta', t('tray.show'), t('set.quit'));
});
