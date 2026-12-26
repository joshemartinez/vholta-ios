import { useEffect, useRef, useState } from 'preact/hooks';
import { api, assetURL, codeOf, uploadFile } from '../api';
import { readyBots, type Ready } from '../bots';
import { clock, num, t, tn, why, type Key } from '../i18n';
import { Icon, type IconName } from '../icons';
import { measure, pickFiles, toSound, toSticker } from '../media';
import { bootInfo, channelOf, me, nameOf, on, orderedChannels } from '../store';
import { S } from '../strings';
import type { Asset, Automod, Bot, BotMine, Space } from '../types';
import { chanIcon } from './chat';
import { Area, Btn, Check, Dialog, Empty, Field, IconBtn, Input, Note, Pick, Row, Seg, attempt, confirmBox, copyText, cx, openModal, toast } from './kit';
import { BotFace } from './message';
import { IconPick } from './places';
import { SaveBar } from './settings';
import { AssetPic } from './stickers';

// Pages of a community: stickers, GIF and sounds, automatic filters and bots

type Kind = Asset['kind'];
const room: Record<Kind, number> = { sticker: 120, gif: 150, sound: 80 };

export function Assets({ s }: { s: Space }) {
  const [kind, setKind] = useState<Kind>('sticker');
  const [busy, setBusy] = useState(0);
  const list = (s.assets ?? []).filter((a) => a.kind === kind);
  const add = async () => {
    const files = (await pickFiles(kind === 'sound' ? 'audio/*' : kind === 'gif' ? 'image/gif,image/webp' : 'image/png,image/webp,image/gif,image/jpeg')).slice(0, 30);
    setBusy(files.length);
    for (const f of files) {
      const name = f.name.replace(/\.\w+$/, '').replace(/[_-]+/g, ' ').trim().slice(0, 32) || t(('asset.' + kind) as Key);
      try {
        const made = kind === 'sound' ? await toSound(f) : kind === 'sticker' ? await toSticker(f) : { blob: f as Blob, ...(await measure(f)) };
        if (kind === 'gif' && f.size > 4 << 20) throw new Error('file_too_large');
        const info = await uploadFile(made.blob, name, made.blob.type);
        const size = made as { w?: number; h?: number; dur?: number };
        await api.putAsset(s.id, { kind, name, file: { ...info, w: size.w && Math.round(size.w), h: size.h && Math.round(size.h), dur: size.dur } });
      } catch (e) {
        toast(`${f.name}: ${why(e instanceof Error && codeOf(e) in { file_too_large: 1, bad_image: 1, bad_sound: 1, too_many: 1, no_permission: 1 } ? e : 'bad_file')}`, 'bad');
        if (codeOf(e) === 'too_many') break;
      } finally { setBusy((n) => n - 1); }
    }
    setBusy(0);
  };
  const drop = (a: Asset) => void confirmBox({ title: t('asset.deleteQ', { name: a.name }), ok: t('ui.delete'), danger: true }).then((x) => { if (x !== null) void attempt(api.deleteAsset(s.id, a.id), why); });
  return (
    <>
      <p class="page-text">{t('asset.text')}</p>
      <Seg value={kind} set={setKind} label={t('com.assets')} options={[{ v: 'sticker', label: t('sticker.title'), icon: 'sticker' }, { v: 'gif', label: 'GIF', icon: 'image' }, { v: 'sound', label: t('board.title'), icon: 'board' }]} />
      <div class="btns"><Btn kind="primary" icon="upload" busy={busy > 0} onClick={() => void add()}>{t(('asset.add.' + kind) as Key)}</Btn><span class="dimmed">{num(list.length)} / {num(room[kind])}</span></div>
      <p class="dimmed">{t(('asset.hint.' + kind) as Key)}</p>
      {!list.length ? <Empty icon={kind === 'sound' ? 'board' : kind === 'gif' ? 'image' : 'sticker'} title={t('asset.none')} /> : kind === 'sound' ? (
        <div class="lines">{list.map((a) => <div class="line" key={a.id}><SoundPlay space={s.id} a={a} /><b>{a.name}<small>{(a.file.dur ?? 0).toFixed(1)} s · {nameOf(a.by ?? '', s)}</small></b><IconBtn n="trash" danger size={17} label={t('ui.delete')} onClick={() => drop(a)} /></div>)}</div>
      ) : (
        <div class="asset-list">{list.map((a) => <figure key={a.id}><AssetPic space={s.id} a={a} /><figcaption title={a.name}>{a.name}</figcaption><IconBtn n="trash" danger size={16} label={t('ui.delete')} onClick={() => drop(a)} /></figure>)}</div>
      )}
    </>
  );
}

let playing: HTMLAudioElement | null = null;
/** Hears a sound of the community here, without sending it to anyone. */
export async function hearAsset(space: string, a: Asset, volume = 0.6): Promise<void> {
  playing?.pause();
  const el = new Audio(assetURL(space, a.id));
  playing = el;
  el.volume = volume;
  for (let i = 0; i < 40; i++) {
    try { return await el.play(); } catch (e) {
      if (playing !== el || (e as Error).name === 'NotAllowedError') return;
      if (i === 0) void api.fetchAsset(space, a.id).catch(() => undefined);
      await new Promise((ok) => setTimeout(ok, 400));
      el.src = `${assetURL(space, a.id)}?n=${i}`;
    }
  }
  toast(t('err.unreachable'), 'bad');
}
const SoundPlay = ({ space, a }: { space: string; a: Asset }) => <IconBtn n="play" size={18} label={t('file.play')} onClick={() => void hearAsset(space, a)} />;

// Filters

const listOf = (s: string) => s.split(/[\n,]+/).map((x) => x.trim()).filter(Boolean);
export function Filters({ s }: { s: Space }) {
  const from = s.auto ?? {};
  const start = () => ({ words: (from.words ?? []).join('\n'), links: !!from.links, sites: (from.sites ?? []).join('\n'), invites: !!from.invites, mentions: from.mentions ?? 0, flood: from.flood ?? 0, wait: from.wait ?? 0 });
  const [v, setV] = useState(start);
  const [busy, setBusy] = useState(false);
  const key = JSON.stringify(from);
  useEffect(() => setV(start()), [key]);
  const set = (p: Partial<typeof v>) => setV({ ...v, ...p });
  const dirty = JSON.stringify(v) !== JSON.stringify(start());
  const save = async () => {
    setBusy(true);
    const m: Automod = { ...v, words: listOf(v.words), sites: listOf(v.sites) };
    if (await attempt(api.setAutomod(s.id, m).then(() => true), why)) toast(t('ui.saved'), 'ok');
    setBusy(false);
  };
  const off = t('ui.off');
  return (
    <>
      <p class="page-text">{t('mod.text')}</p>
      <Field label={t('mod.words')} hint={t('mod.wordsHint')}><Area value={v.words} set={(words) => set({ words })} rows={4} placeholder={t('mod.wordsEx')} /></Field>
      <Row title={t('mod.links')} hint={t('mod.linksHint')} on={v.links} set={(links) => set({ links })} />
      {v.links && <Field label={t('mod.sites')}><Area value={v.sites} set={(sites) => set({ sites })} rows={3} placeholder={'wikipedia.org\nyoutube.com'} /></Field>}
      <Row title={t('mod.invites')} hint={t('mod.invitesHint')} on={v.invites} set={(invites) => set({ invites })} />
      <Row title={t('mod.mentions')} hint={t('mod.mentionsHint')}><Pick value={v.mentions} set={(mentions) => set({ mentions })} label={t('mod.mentions')} options={[...new Set([0, 3, 5, 10, 20, v.mentions])].sort((a, b) => a - b).map((n) => ({ v: n, label: n ? num(n) : off }))} /></Row>
      <Row title={t('mod.flood')} hint={t('mod.floodHint')}><Pick value={v.flood} set={(flood) => set({ flood })} label={t('mod.flood')} options={[...new Set([0, 3, 5, 8, 12, v.flood])].sort((a, b) => a - b).map((n) => ({ v: n, label: n ? num(n) : off }))} /></Row>
      <Row title={t('mod.wait')} hint={t('mod.waitHint')}><Pick value={v.wait} set={(wait) => set({ wait })} label={t('mod.wait')} options={[...new Set([0, 5, 10, 60, 1440, v.wait])].sort((a, b) => a - b).map((n) => ({ v: n, label: n ? (n < 60 ? tn('time.minutes', n) : n < 1440 ? tn('time.hours', Math.round(n / 60)) : tn('time.days', Math.round(n / 1440))) : off }))} /></Row>
      <Note>{t('mod.note')}</Note>
      {dirty && <SaveBar busy={busy} ok={() => void save()} undo={() => setV(start())} />}
    </>
  );
}

// Bots

export function Bots({ s }: { s: Space }) {
  const [mine, setMine] = useState<BotMine[] | null>(null);
  const load = () => void api.bots(s.id).then(setMine, () => setMine([]));
  useEffect(() => {
    load();
    const off = on('bots', (d: { space: string }) => d.space === s.id && load());
    const x = setInterval(load, 4000);
    return () => { off(); clearInterval(x); };
  }, [s.id]);
  const may = bootInfo.value?.bots !== false;
  const list = s.bots ?? [];
  return (
    <>
      <p class="page-text">{t('bot.text')}</p>
      {!may && <Note>{t('err.only_computer')}</Note>}
      {may && <><h3>{t('bot.add')}</h3><div class="kinds bots-new">{readyBots.map((r) => <button type="button" key={r.kind} class="kind" onClick={() => editBot(s, r, undefined, undefined, load)}><Icon n={r.icon} size={22} /><span><b>{t(r.name)}</b><small>{t(r.text)}</small></span></button>)}</div></>}
      {list.length > 0 && <h3>{t('bot.here')}</h3>}
      <div class="lines">{list.map((b) => {
        const m = mine?.find((x) => x.id === b.id);
        const state = m ? (!m.on ? 'off' : m.error ? 'bad' : m.running ? 'on' : m.here ? 'off' : 'away') : '';
        return (
          <div class="line" key={b.id}>
            <BotFace bot={b} name={b.name} size={36} />
            <b>{b.name}<small>{b.by === me.value ? <span class={cx('botstate', state)}>{state === 'on' ? t('bot.on') : state === 'bad' ? t('bot.failed') : state === 'away' ? t('bot.away') : t('bot.off')}</span> : t('bot.of', { name: nameOf(b.by ?? '', s) })} · {b.chs.map((x) => '#' + (channelOf(s, x)?.name ?? '…')).slice(0, 3).join(' ')}{b.chs.length > 3 && ` +${b.chs.length - 3}`}</small></b>
            {m && may && <Btn small onClick={() => void attempt(api.runBot(s.id, b.id, !(m.on && m.here)), why).then(load)}>{t(m.on && m.here ? 'bot.stop' : 'bot.start')}</Btn>}
            {m && may && <IconBtn n="edit" size={17} label={t('msg.edit')} onClick={() => editBot(s, readyBots.find((r) => r.kind === m.kind) ?? readyBots[readyBots.length - 1], b, m, load)} />}
            <IconBtn n="trash" danger size={17} label={t('ui.delete')} onClick={() => void confirmBox({ title: t('bot.deleteQ', { name: b.name }), ok: t('ui.delete'), danger: true }).then((x) => { if (x !== null) void attempt(api.dropBot(s.id, b.id), why).then(load); })} />
          </div>
        );
      })}</div>
    </>
  );
}

function editBot(s: Space, r: Ready, b: Bot | undefined, m: BotMine | undefined, done: () => void): void {
  openModal((close) => <BotEdit s={s} r={r} b={b} m={m} close={() => { close(); done(); }} />);
}
function BotEdit({ s, r, b, m, close }: { s: Space; r: Ready; b?: Bot; m?: BotMine; close: () => void }) {
  const rooms = orderedChannels(s).filter((c) => c.type !== 'category' && !c.locked);
  const [kind, setKind] = useState(r.kind);
  const [name, setName] = useState(b?.name ?? (r.kind === 'own' ? '' : t(r.name)));
  const [icon, setIcon] = useState<string | null>(null);
  const [desc, setDesc] = useState(b?.desc ?? '');
  const [chs, setChs] = useState<string[]>(b?.chs ?? rooms.slice(0, 1).map((c) => c.id));
  const [code, setCode] = useState(m?.code ?? r.code);
  const [config, setConfig] = useState<Record<string, any>>(() => m?.config ?? r.config(rooms[0]?.id ?? ''));
  const [id, setId] = useState(b?.id ?? '');
  const [busy, setBusy] = useState(false);
  const [now, setNow] = useState<BotMine | undefined>(m);
  const [tab, setTab] = useState<'main' | 'log'>('main');
  const look = async (x = id) => { if (x) setNow((await api.bots(s.id).catch(() => [])).find((y) => y.id === x)); };
  useEffect(() => { const x = setInterval(() => void look(), 1500); return () => clearInterval(x); }, [id]);
  const set = (p: Record<string, unknown>) => setConfig({ ...config, ...p });
  const own = kind === 'own';
  const save = async () => {
    setBusy(true);
    const x = await attempt(api.saveBot(s.id, { id, name: name.trim(), icon, desc: desc.trim(), chs, kind, code: own ? code : r.code, config, on: true }), why);
    setBusy(false);
    if (!x) return;
    setId(x);
    const state = (await api.bots(s.id).catch(() => [])).find((y) => y.id === x);
    setNow(state);
    if (state?.error) return setTab('log');
    toast(t('bot.running', { name: name.trim() }), 'ok');
    if (!own) close();
  };
  const inside = rooms.filter((c) => chs.includes(c.id));
  const where = <Field label={t('bot.where')}><Pick value={String(config.channel ?? '')} set={(channel) => { set({ channel }); if (!chs.includes(channel)) setChs([...chs, channel]); }} options={rooms.filter((c) => c.type !== 'forum').map((c) => ({ v: c.id, label: '#' + c.name }))} /></Field>;
  return (
    <Dialog title={t(b ? 'bot.edit' : 'bot.new')} sub={t(r.text)} size={own ? 'l' : 'm'} onClose={close} onSubmit={() => void save()} foot={<>
      {!own && <Btn kind="ghost" icon="terminal" onClick={() => { setKind('own'); setCode(r.code); }}>{t('bot.seeCode')}</Btn>}<span class="grow" />
      <Btn kind="ghost" onClick={close}>{t(id ? 'ui.close' : 'ui.cancel')}</Btn><Btn kind="primary" type="submit" busy={busy} disabled={!name.trim() || !chs.length}>{t('bot.save')}</Btn>
    </>}>
      {id && <Seg value={tab} set={setTab} options={[{ v: 'main', label: t('ch.general') }, { v: 'log', label: t('bot.log') }]} />}
      {tab === 'log' ? (
        <>
          {now?.error ? <Note kind="bad">{explain(now.error)}</Note> : now?.running ? <Note kind="ok">{t('bot.on')}</Note> : <Note kind="warn">{t('bot.off')}</Note>}
          <div class="botlog">{now?.log?.length ? [...now.log].reverse().map((l, i) => <p key={i} class={cx(l.bad && 'bad')}><time>{clock(l.at)}</time>{explain(l.text)}</p>) : <p class="dimmed">{t('bot.noLog')}</p>}</div>
        </>
      ) : (
        <>
          <div class="create-top"><IconPick value={icon ?? b?.icon ?? ''} set={setIcon} name={name || 'Bot'} /><Field label={t('bot.name')}><Input value={name} set={setName} maxLength={32} data-autofocus /></Field></div>
          {kind === 'welcome' && <>{where}<Field label={t('bot.say')} hint={t('bot.sayUser')}><Area value={config.text} set={(text) => set({ text })} maxLength={1000} /></Field></>}
          {kind === 'announce' && <>{where}<Field label={t('bot.often')}><Pick value={config.minutes} set={(minutes) => set({ minutes })} options={[30, 60, 180, 360, 720, 1440, 10080].map((n) => ({ v: n, label: n < 60 ? tn('time.minutes', n) : n < 1440 ? tn('time.hours', n / 60) : tn('time.days', n / 1440) }))} /></Field><Texts list={config.list} set={(list) => set({ list })} /></>}
          {kind === 'answers' && <Answers list={config.list} set={(list) => set({ list })} />}
          {kind === 'dice' && <Commands list={[config.dice, config.coin, config.pick]} help={config.help} />}
          {kind === 'remind' && <Commands list={[config.name]} help={[config.help]} />}
          {own && <>
            <Field label={t('com.desc')}><Input value={desc} set={setDesc} maxLength={200} /></Field>
            <Field label={t('bot.code')} hint={t('bot.codeHint')} right={`${num(Math.ceil(code.length / 1024))} / 64 KB`}><CodeArea value={code} set={setCode} /></Field>
          </>}
          <div class="field"><span class="field-label">{t('bot.channels')}<em>{num(inside.length)}</em></span>
            <div class="checks">{rooms.map((c) => <Check key={c.id} on={chs.includes(c.id)} set={(x) => setChs(x ? [...chs, c.id] : chs.filter((y) => y !== c.id))}><Icon n={chanIcon(c) as IconName} size={14} /> {c.name}</Check>)}</div>
            <span class="field-hint">{t('bot.channelsHint')}</span>
          </div>
          <Note>{t('bot.note')}</Note>
        </>
      )}
    </Dialog>
  );
}
/** The errors of a bot come as a code or as what its program said. */
const explain = (s: string) => (('err.' + s) in S ? why(s) : s);

const Commands = ({ list, help }: { list: string[]; help: string[] }) => <div class="lines">{list.map((x, i) => <div class="line" key={x}><Icon n="terminal" size={18} /><b>/{x}<small>{help[i]}</small></b></div>)}</div>;

function Texts({ list, set }: { list: string[]; set: (l: string[]) => void }) {
  return (
    <div class="field"><span class="field-label">{t('bot.texts')}</span>
      {list.map((x, i) => <span class="poll-line" key={i}><Area rows={2} value={x} maxLength={1000} set={(v) => set(list.map((y, j) => (j === i ? v : y)))} />{list.length > 1 && <IconBtn n="close" size={16} label={t('ui.remove')} onClick={() => set(list.filter((_, j) => j !== i))} />}</span>)}
      {list.length < 20 && <Btn small kind="ghost" icon="plus" onClick={() => set([...list, ''])}>{t('bot.addText')}</Btn>}
    </div>
  );
}
function Answers({ list, set }: { list: { when: string; say: string }[]; set: (l: { when: string; say: string }[]) => void }) {
  const put = (i: number, p: Partial<{ when: string; say: string }>) => set(list.map((y, j) => (j === i ? { ...y, ...p } : y)));
  return (
    <div class="field"><span class="field-label">{t('bot.answersList')}</span>
      {list.map((x, i) => (
        <div class="answer" key={i}>
          <Input value={x.when} set={(when) => put(i, { when })} maxLength={200} placeholder={t('bot.when')} aria-label={t('bot.when')} />
          <Area rows={2} value={x.say} set={(say) => put(i, { say })} maxLength={1000} placeholder={t('bot.say')} aria-label={t('bot.say')} />
          {list.length > 1 && <IconBtn n="close" size={16} label={t('ui.remove')} onClick={() => set(list.filter((_, j) => j !== i))} />}
        </div>
      ))}
      {list.length < 40 && <Btn small kind="ghost" icon="plus" onClick={() => set([...list, { when: '', say: '' }])}>{t('bot.addAnswer')}</Btn>}
      <span class="field-hint">{t('bot.whenHint')}</span>
    </div>
  );
}
function CodeArea({ value, set }: { value: string; set: (v: string) => void }) {
  const ref = useRef<HTMLTextAreaElement>(null);
  return <textarea ref={ref} class="input mono codearea" rows={14} value={value} spellcheck={false} maxLength={65000} onInput={(e) => set(e.currentTarget.value)} onKeyDown={(e) => {
    if (e.key !== 'Tab' || e.shiftKey) return;
    e.preventDefault(); // Tab writes; Esc and Shift+Tab leave the box
    const el = e.currentTarget;
    const at = el.selectionStart;
    set(value.slice(0, at) + '  ' + value.slice(el.selectionEnd));
    requestAnimationFrame(() => el.setSelectionRange(at + 2, at + 2));
  }} />;
}

/** The shape of a community, without its people or messages, for others to start from. */
export function TemplateRow({ s }: { s: Space }) {
  const [busy, setBusy] = useState(false);
  const copy = async () => { setBusy(true); const c = await attempt(api.templateCode(s.id), why); setBusy(false); if (c) void copyText(c, 'tpl.copied'); };
  return <Row title={t('tpl.share')} hint={t('tpl.shareHint')}><Btn icon="copy" busy={busy} onClick={() => void copy()}>{t('tpl.copy')}</Btn></Row>;
}
