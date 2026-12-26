import type { ComponentChild, ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { api } from './api';
import { onlyEmojis } from './emoji';
import { t } from './i18n';
import { Icon } from './icons';
import { channelOf, me, nameOf, openAt, spaceOf } from './store';
import type { Space } from './types';
import { copyText, cx } from './ui/kit';

/** What the text can point to. Everything becomes elements, never HTML. */
export interface Ctx { s?: Space | null; person?: (id: string, at: Element) => void; code?: (code: string) => void; still?: boolean }

const code = /vholta:[fj]\.[A-Za-z0-9_-]{20,}/;
export const codeIn = (text: string): string | null => code.exec(text)?.[0] ?? null;

const url = /^https?:\/\/[^\s<>"]+/i;
function cutURL(u: string): string {
  for (;;) {
    const last = u[u.length - 1];
    if (/[.,;:!?'*_~|]/.test(last)) u = u.slice(0, -1);
    else if (last === ')' && (u.match(/\(/g)?.length ?? 0) < (u.match(/\)/g)?.length ?? 0)) u = u.slice(0, -1);
    else return u;
  }
}

function Spoiler({ children }: { children: ComponentChildren }) {
  const [open, set] = useState(false);
  return <span class={cx('spoiler', open && 'open')} role="button" tabIndex={0} aria-label={open ? undefined : t('msg.spoiler')} onClick={(e) => { if (!open) { e.stopPropagation(); set(true); } }} onKeyDown={(e) => e.key === 'Enter' && set(true)}>{children}</span>;
}
function Href({ to, children }: { to: string; children: ComponentChildren }) {
  return <a href={to} title={to} onClick={(e) => { e.preventDefault(); void api.openURL(to); }} onAuxClick={(e) => { e.preventDefault(); if (e.button === 1) void api.openURL(to); }}>{children}</a>;
}
const word = /[\p{L}\p{N}]/u;

function pair(src: string, i: number, mark: string): number {
  const end = src.indexOf(mark, i + mark.length);
  return end > i + mark.length - 1 && end !== i + mark.length ? end : -1;
}

function inline(src: string, c: Ctx, depth = 0): ComponentChild[] {
  const out: ComponentChild[] = [];
  let buf = '';
  let i = 0;
  const put = (n: ComponentChild) => {
    if (buf) out.push(buf);
    buf = '';
    out.push(n);
  };
  const wrap = (mark: string, make: (k: ComponentChild[]) => ComponentChild): boolean => {
    const end = pair(src, i, mark);
    if (end < 0 || depth > 7) return false;
    put(make(inline(src.slice(i + mark.length, end), c, depth + 1)));
    i = end + mark.length;
    return true;
  };
  while (i < src.length) {
    const ch = src[i];
    if (ch === '\\' && /[\\`*_~|<>#\-[\]():@.]/.test(src[i + 1] ?? '')) {
      buf += src[i + 1];
      i += 2;
      continue;
    }
    if (ch === '`') {
      const n = /^`+/.exec(src.slice(i))![0];
      const end = src.indexOf(n, i + n.length);
      if (end > 0) {
        put(<code>{src.slice(i + n.length, end).replace(/^ (.*) $/, '$1')}</code>);
        i = end + n.length;
        continue;
      }
    } else if (ch === '*') {
      if (src.startsWith('***', i) && wrap('***', (k) => <strong><em>{k}</em></strong>)) continue;
      if (src.startsWith('**', i)) {
        if (wrap('**', (k) => <strong>{k}</strong>)) continue;
      } else if (!/\s/.test(src[i + 1] ?? ' ') && wrap('*', (k) => <em>{k}</em>)) continue;
    } else if (ch === '_') {
      if (src.startsWith('__', i)) {
        if (wrap('__', (k) => <u>{k}</u>)) continue;
      } else if (!word.test(src[i - 1] ?? ' ')) {
        const end = pair(src, i, '_');
        if (end > 0 && !word.test(src[end + 1] ?? ' ') && wrap('_', (k) => <em>{k}</em>)) continue;
      }
    } else if (ch === '~' && src.startsWith('~~', i)) {
      if (wrap('~~', (k) => <s>{k}</s>)) continue;
    } else if (ch === '|' && src.startsWith('||', i)) {
      if (wrap('||', (k) => (c.still ? <span class="spoiler">{k}</span> : <Spoiler>{k}</Spoiler>))) continue;
    } else if (ch === '<') {
      const m = /^<(@&?|#)([\w-]+)>|^<:(\w{1,32}):([\w-]+)>/.exec(src.slice(i, i + 160));
      if (m) {
        put(m[1] ? <Mention kind={m[1]} id={m[2]} c={c} /> : <CustomEmoji name={m[3]} id={m[4]} s={c.s} />);
        i += m[0].length;
        continue;
      }
    } else if (ch === '@') {
      const m = /^@(everyone|here)\b/.exec(src.slice(i, i + 10));
      if (m) {
        put(<span class="mention me">{m[0]}</span>);
        i += m[0].length;
        continue;
      }
    } else if (ch === '[') {
      const m = /^\[([^\]\n]{1,300})\]\((https?:\/\/[^\s)]+)\)/.exec(src.slice(i, i + 2400));
      if (m && depth < 8 && !/^https?:/i.test(m[1])) {
        put(<Href to={m[2]}>{inline(m[1], c, 8)}</Href>);
        i += m[0].length;
        continue;
      }
    } else if ((ch === 'h' || ch === 'H') && !word.test(src[i - 1] ?? ' ')) {
      const m = url.exec(src.slice(i));
      if (m) {
        const u = cutURL(m[0]);
        put(<Href to={u}>{u}</Href>);
        i += u.length;
        continue;
      }
    } else if (ch === 'v') {
      const m = code.exec(src.slice(i));
      if (m && m.index === 0) {
        put(<button type="button" class="mention code" onClick={() => c.code?.(m[0])}><Icon n={m[0][7] === 'f' ? 'userAdd' : 'mesh'} size={14} />{m[0].slice(0, 20)}…</button>);
        i += m[0].length;
        continue;
      }
    }
    buf += ch;
    i++;
  }
  if (buf) out.push(buf);
  return out;
}

function Mention({ kind, id, c }: { kind: string; id: string; c: Ctx }) {
  const s = c.s ? spaceOf(c.s.id) ?? c.s : null;
  if (kind === '#') {
    const ch = channelOf(s, id);
    return <button type="button" class="mention" disabled={!ch} onClick={() => ch && s && openAt(s.id, id)}><Icon n={ch?.type === 'voice' ? 'volume' : ch?.type === 'forum' ? 'forum' : 'hash'} size={14} />{ch?.name ?? t('msg.goneChannel')}</button>;
  }
  if (kind === '@&') {
    const r = s?.roles.find((x) => x.id === id);
    const mine = !!s?.members.find((m) => m.id === me.value)?.roles?.includes(id);
    return <span class={cx('mention', mine && 'me')} style={r?.color ? { color: `color-mix(in srgb, ${r.color} var(--name, 100%), var(--tx0))`, background: r.color + '22' } : undefined}>@{r?.name ?? t('msg.goneRole')}</span>;
  }
  return <button type="button" class={cx('mention', id === me.value && 'me')} onClick={(e) => c.person?.(id, e.currentTarget)}>@{nameOf(id, s)}</button>;
}

export function CustomEmoji({ name, id, s }: { name: string; id: string; s?: Space | null }) {
  const [bad, set] = useState(false);
  if (bad || !s || !s.emojis?.some((e) => e.id === id)) return <>:{name}:</>;
  return <img class="emoji" src={`/x/emoji/${s.id}/${id}`} alt={`:${name}:`} title={`:${name}:`} draggable={false} onError={() => set(true)} />;
}
/** A reaction or an emoji alone, custom or not. */
export function EmojiFace({ e, s }: { e: string; s?: Space | null }) {
  const m = /^<:(\w+):([\w-]+)>$/.exec(e);
  return m ? <CustomEmoji name={m[1]} id={m[2]} s={s} /> : <span class="emo">{e}</span>;
}

const words = new Set(('abstract as async await bool boolean break case catch chan char class const continue def default defer del do double elif else enum except export extends false final finally float fn for from func function go goto if impl import in int interface is lambda let loop map match mod module mut nil none None not null package pass private protected pub public raise range return select self static string struct super switch template this throw trait true True False try type typeof undefined use using var void where while with yield echo fi then done').split(' '));
/** Simple colors that suit any language: strings, comments, numbers and common words. */
function paint(src: string): ComponentChild[] {
  const out: ComponentChild[] = [];
  const re = /(\/\/[^\n]*|(?:^|(?<=\s))#[^\n]*|\/\*[\s\S]*?\*\/|<!--[\s\S]*?-->)|("(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|`(?:\\.|[^`\\])*`)|\b(0x[\da-f]+|\d+(?:\.\d+)?)\b|\b([A-Za-z_]\w*)\b(\s*\()?/gi;
  let at = 0;
  for (const m of src.matchAll(re)) {
    const kind = m[1] ? 'c' : m[2] ? 's' : m[3] ? 'n' : words.has(m[4]) ? 'k' : m[5] ? 'f' : '';
    if (!kind) continue;
    if (m.index > at) out.push(src.slice(at, m.index));
    const body = m[4] ?? m[0];
    out.push(<i class={'c-' + kind}>{body}</i>);
    at = m.index + body.length;
  }
  if (at < src.length) out.push(src.slice(at));
  return out;
}
function CodeBlock({ lang, text }: { lang: string; text: string }) {
  return (
    <div class="codeblock">
      <header><span>{lang || t('msg.code')}</span><button type="button" onClick={() => void copyText(text)}><Icon n="copy" size={14} />{t('ui.copy')}</button></header>
      <pre><code>{text.length < 3000 ? paint(text) : text}</code></pre>
    </div>
  );
}

function blocks(text: string, c: Ctx, depth = 0): ComponentChild[] {
  const out: ComponentChild[] = [];
  const lines = text.split('\n');
  let para: string[] = [];
  const flush = () => {
    if (!para.length) return;
    const kids: ComponentChild[] = [];
    para.forEach((l, i) => {
      if (i) kids.push(<br />);
      kids.push(...inline(l, c));
    });
    // Marks that cross lines, such as a spoiler with a break inside, need the whole paragraph.
    out.push(<p>{para.length > 1 && /\*\*|__|~~|\|\|/.test(para.join('')) ? withBreaks(inline(para.join('\n'), c)) : kids}</p>);
    para = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const l = lines[i];
    const fence = /^\s*```([\w+#.-]*)\s*(.*)$/.exec(l);
    if (fence) {
      const one = /^\s*```(.+)```\s*$/.exec(l);
      if (one) {
        flush();
        out.push(<CodeBlock lang="" text={one[1]} />);
        continue;
      }
      let end = i + 1;
      while (end < lines.length && !/```\s*$/.test(lines[end])) end++;
      if (end < lines.length) {
        flush();
        const tail = lines[end].replace(/```\s*$/, '');
        out.push(<CodeBlock lang={fence[2] ? '' : fence[1]} text={[...(fence[2] ? [fence[1] + ' ' + fence[2]] : []), ...lines.slice(i + 1, end), ...(tail ? [tail] : [])].join('\n')} />);
        i = end;
        continue;
      }
    }
    if (depth < 3 && /^>>> /.test(l)) {
      flush();
      out.push(<blockquote>{blocks([l.slice(4), ...lines.slice(i + 1)].join('\n'), c, depth + 1)}</blockquote>);
      break;
    }
    if (depth < 3 && /^> ?/.test(l) && l.length > 1) {
      flush();
      const q = [];
      while (i < lines.length && /^>( |$)/.test(lines[i])) q.push(lines[i++].replace(/^> ?/, ''));
      i--;
      if (q.length) {
        out.push(<blockquote>{blocks(q.join('\n'), c, depth + 1)}</blockquote>);
        continue;
      }
      i++;
    }
    const h = /^(#{1,3}|-#) (\S.*)$/.exec(l);
    if (h) {
      flush();
      const kids = inline(h[2], c);
      out.push(h[1] === '#' ? <h3 class="h1">{kids}</h3> : h[1] === '##' ? <h4 class="h2">{kids}</h4> : h[1] === '###' ? <h5 class="h3">{kids}</h5> : <small class="sub">{kids}</small>);
      continue;
    }
    const li = /^(\s*)([-*]|\d{1,4}\.) (\S.*)$/.exec(l);
    if (li) {
      flush();
      const ordered = /\d/.test(li[2]);
      const items: { deep: boolean; text: string }[] = [];
      const start = ordered ? parseInt(li[2], 10) : 1;
      for (; i < lines.length; i++) {
        const m = /^(\s*)([-*]|\d{1,4}\.) (\S.*)$/.exec(lines[i]);
        if (!m) break;
        items.push({ deep: m[1].length > 1, text: m[3] });
      }
      i--;
      const kids = items.map((x) => <li class={x.deep ? 'deep' : undefined}>{inline(x.text, c)}</li>);
      out.push(ordered ? <ol start={start}>{kids}</ol> : <ul>{kids}</ul>);
      continue;
    }
    if (!l.trim()) {
      flush();
      if (i > 0 && i < lines.length - 1) out.push(<div class="gap" />);
      continue;
    }
    para.push(l);
  }
  flush();
  return out;
}
function withBreaks(kids: ComponentChild[]): ComponentChild[] {
  return kids.flatMap((k): ComponentChild[] => (typeof k === 'string' ? k.split('\n').flatMap((x, i): ComponentChild[] => (i ? [<br />, x] : [x])) : [k]));
}

export function Markdown({ text, c }: { text: string; c: Ctx }) {
  if (onlyEmojis(text)) return <div class="md jumbo">{inline(text, c)}</div>;
  return <div class="md">{blocks(text, c)}</div>;
}
export const Line = ({ text, c }: { text: string; c: Ctx }) => <span class="md-line">{inline(text.replace(/\s*\n\s*/g, ' ').replace(/```\w*/g, '`'), { ...c, still: true })}</span>;

/** The text without marks, for notices and previews. */
export function plainText(text: string, s?: Space | null): string {
  return text
    .replace(/\|\|[\s\S]+?\|\|/g, '▒▒▒')
    .replace(/<@&([\w-]+)>/g, (_, id) => '@' + (s?.roles.find((r) => r.id === id)?.name ?? '…'))
    .replace(/<@([\w-]+)>/g, (_, id) => '@' + nameOf(id, s))
    .replace(/<#([\w-]+)>/g, (_, id) => '#' + (channelOf(s ?? null, id)?.name ?? '…'))
    .replace(/<:(\w+):[\w-]+>/g, ':$1:')
    .replace(/```\w*\n?|[*_~`]{1,3}|^#{1,3} |^>+ ?/gm, '')
    .replace(/\s+/g, ' ')
    .trim();
}
