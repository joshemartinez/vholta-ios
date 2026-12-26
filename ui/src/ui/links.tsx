import { signal } from '@preact/signals';
import { useEffect } from 'preact/hooks';
import { api, codeOf } from '../api';
import { t, why } from '../i18n';
import { Icon } from '../icons';
import { has, channelOf, me, settings } from '../store';
import { P, type LinkCard, type Msg, type Space } from '../types';
import { IconBtn, Spinner, attempt, confirmBox, cx } from './kit';

// Whoever sends a link visits the page and sends what it is about, sealed with the message. Whoever
// reads it never touches the site.

type State = { s: 'wait' } | { s: 'bad'; code: string } | { s: 'no' } | { s: 'ok'; card: LinkCard };
const known = signal<Record<string, State>>({});
const set = (u: string, x: State) => { known.value = { ...known.peek(), [u]: x }; };

const linkRe = /https?:\/\/[^\s<>"'`]+/g;
/** The links of a text, without the ones inside code or between < and >. */
export function linksIn(text: string): string[] {
  const bare = text.replace(/```[\s\S]*?(```|$)/g, ' ').replace(/`[^`\n]*`/g, ' ').replace(/<https?:[^>\s]*>/g, ' ');
  const out: string[] = [];
  for (const raw of bare.match(linkRe) ?? []) {
    let u = raw.replace(/[.,;:!?*_~|\]]+$/, '');
    while (u.endsWith(')') && (u.match(/\(/g)?.length ?? 0) < (u.match(/\)/g)?.length ?? 0)) u = u.slice(0, -1);
    try { new URL(u); } catch { continue; }
    if (!out.includes(u)) out.push(u);
  }
  return out.slice(0, 3);
}
export const readyCards = (text: string): LinkCard[] | undefined => {
  const l = linksIn(text).map((u) => known.peek()[u]).flatMap((x) => (x?.s === 'ok' ? [{ ...x.card, tor: undefined }] : []));
  return l.length ? l : undefined;
};
const host = (u: string) => { try { return new URL(u).hostname.replace(/^www\./, ''); } catch { return u; } };

async function look(u: string, direct = false): Promise<void> {
  set(u, { s: 'wait' });
  try {
    const card = await api.linkPreview(u, direct);
    set(u, { s: 'ok', card: { ...card, u } });
  } catch (e) { set(u, { s: 'bad', code: codeOf(e) }); }
}
async function lookDirect(u: string): Promise<void> {
  if ((await confirmBox({ title: t('link.directQ', { host: host(u) }), text: t('link.directText'), ok: t('link.direct') })) !== null) await look(u, true);
}

/** Under the text that is being written: offers to add what each link is about. */
export function LinkTray({ text }: { text: string }) {
  const how = settings.value.linkPreview;
  const links = how === 'off' ? [] : linksIn(text);
  useEffect(() => {
    if (how !== 'auto') return;
    const x = setTimeout(() => links.forEach((u) => !known.peek()[u] && void look(u)), 700);
    return () => clearTimeout(x);
  }, [links.join(' '), how]);
  const shown = links.filter((u) => known.value[u]?.s !== 'no');
  if (!shown.length) return null;
  return (
    <div class="linktray">
      {shown.map((u) => {
        const x = known.value[u];
        const drop = <IconBtn n="close" size={15} label={t('link.none')} onClick={() => set(u, { s: 'no' })} />;
        if (x?.s === 'ok') return <div class="linkcard mini" key={u}>{x.card.i && <img src={x.card.i} alt="" />}<span><b>{x.card.t || host(u)}</b><small>{host(u)}</small></span>{drop}</div>;
        if (x?.s === 'wait') return <div class="linkask" key={u}><Spinner size={15} /><span>{t('link.wait', { host: host(u) })}</span></div>;
        if (x?.s === 'bad') return <div class="linkask bad" key={u}><Icon n="unlink" size={15} /><span>{why(x.code)}</span>{!settings.value.torOnly && x.code !== 'preview_address' && <button type="button" class="link" onClick={() => void lookDirect(u)}>{t('link.direct')}</button>}{drop}</div>;
        return <div class="linkask" key={u}><button type="button" class="chip" data-tip={t('link.hint')} onClick={() => void look(u)}><Icon n="link" size={14} />{t('link.add', { host: host(u) })}</button></div>;
      })}
    </div>
  );
}

export function LinkCards({ m, s, plain }: { m: Msg; s: Space; plain?: boolean }) {
  const may = !plain && (m.from === me.value || has(channelOf(s, m.ch)?.perms ?? 0, P.messages));
  return (
    <div class="linkcards">
      {m.previews!.map((p) => {
        const tall = !!p.i && (p.w ?? 0) > 1.2 * (p.h ?? 1) && (p.w ?? 0) >= 300;
        return (
          <div class={cx('linkcard', tall && 'tall')} key={p.u}>
            <button type="button" class="linkcard-go" title={p.u} onClick={() => void api.openURL(p.u)}>
              <span><small>{host(p.u)}</small>{p.t && <b>{p.t}</b>}{p.d && <em>{p.d}</em>}</span>
              {p.i && <img src={p.i} alt="" loading="lazy" draggable={false} style={tall ? { aspectRatio: `${p.w} / ${p.h}` } : undefined} />}
            </button>
          </div>
        );
      })}
      {may && <IconBtn n="close" size={15} class="linkcards-x" label={t('link.drop')} onClick={() => void attempt(api.dropPreviews(s.id, m.id), why)} />}
    </div>
  );
}
