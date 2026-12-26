import { api } from '../api';
import { clock, shortDate, tn, why } from '../i18n';
import { plainText } from '../md';
import { channelOf, nameOf, peekSpace } from '../store';
import type { Msg, Space } from '../types';
import { spaceName, toast } from './kit';

/** Saves a conversation as plain text, where the person chooses. */
export async function exportChat(s: Space, ch: string): Promise<void> {
  try {
    const all: Msg[] = [];
    let page = await api.messages(s.id, ch, '', '', 200);
    all.unshift(...page.msgs);
    while (page.older && all.length < 20000) {
      page = await api.messages(s.id, ch, 'before', all[0].id, 200);
      if (!page.msgs.length) break;
      all.unshift(...page.msgs);
    }
    const now = peekSpace(s.id) ?? s;
    const title = s.kind === 'community' ? `${s.name} #${channelOf(now, ch)?.name}` : spaceName(now);
    let day = '';
    const lines = [title, ''];
    for (const m of all) {
      const d = shortDate(m.at);
      if (d !== day) lines.push('', `--- ${(day = d)} ---`);
      const files = (m.files ?? []).map((f) => `[${f.name}]`).join(' ');
      if (['join', 'leave', 'add', 'kick', 'ban', 'pin', 'ttl', 'call'].includes(m.kind ?? '')) lines.push(`${clock(m.at)} * ${nameOf(m.from, now)} (${m.kind})`);
      else lines.push(`${clock(m.at)} ${m.kind === 'me' ? '* ' + nameOf(m.from, now) : nameOf(m.from, now) + ':'} ${[plainText(m.text, now), m.poll?.q, files].filter(Boolean).join(' ')}`);
    }
    const path = await api.saveText(title.replace(/[^\p{L}\p{N} _-]/gu, '').trim() + '.txt', lines.join('\r\n'));
    if (path) toast(tn('export.done', all.length), 'ok');
  } catch (e) {
    toast(why(e), 'bad');
  }

}
