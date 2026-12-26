// A simulated iPhone that can be told what to do.
import { execFileSync } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';

export const wait = (ms) => new Promise((r) => setTimeout(r, ms));
export async function until(f, why, ms = 15000) {
  const end = Date.now() + ms;
  let last;
  while (Date.now() < end) {
    try { const v = await f(); if (v) return v; } catch (e) { last = e; }
    await wait(150);
  }
  throw new Error('timeout: ' + why + (last ? ' (' + last.message + ')' : ''));
}
export const shots = resolve('build/ios/shots');
mkdirSync(shots, { recursive: true });
export const sim = (...a) => execFileSync('xcrun', ['simctl', ...a], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], maxBuffer: 1 << 26 }).trim();

/** The newest system there is, on the wanted model. */
export function device(model) {
  const { runtimes, devicetypes, devices } = JSON.parse(sim('list', '-j'));
  for (const [r, list] of Object.entries(devices)) {
    const old = list.find((d) => d.name === 'Vholta ' + model && d.isAvailable);
    if (old) return { id: old.udid, system: r.replace(/.*iOS-/, '').replace('-', '.') };
  }
  const order = (a, b) => a.version.localeCompare(b.version, 'en', { numeric: true });
  const list = runtimes.filter((r) => r.isAvailable && r.platform === 'iOS').sort(order).reverse();
  for (const r of list) {
    const type = (r.supportedDeviceTypes ?? devicetypes).find((d) => d.name === model);
    if (type) {
      const id = sim('create', 'Vholta ' + model, type.identifier, r.identifier);
      sim('boot', id);
      return { id, system: r.version };
    }
  }
  throw new Error('No ' + model + ' in ' + list.map((r) => r.version));
}

export class Phone {
  n = 0;
  constructor(id, name) {
    this.id = id;
    this.name = name;
    this.dir = resolve('build/ios/test', name);
    rmSync(this.dir, { recursive: true, force: true });
    mkdirSync(this.dir, { recursive: true });
  }
  open(env = {}, again = false) {
    if (!again) rmSync(join(this.dir, 'ready'), { force: true });
    const out = join(this.dir, again ? 'log-again.txt' : 'log.txt');
    const e = { ...process.env, SIMCTL_CHILD_VHOLTA_TEST: this.dir };
    for (const k in env) e['SIMCTL_CHILD_' + k] = env[k];
    execFileSync('xcrun', ['simctl', 'launch', ...(again ? [] : ['--terminate-running-process']), `--stdout=${out}`, `--stderr=${out}`, this.id, 'app.vholta'], { env: e, stdio: 'pipe' });
  }
  /** Its process, or nothing when it is not running. */
  pid = () => sim('spawn', this.id, 'launchctl', 'list').split('\n').find((l) => l.includes('app.vholta'))?.split(/\s+/).find((x) => /^\d+$/.test(x)) ?? '';
  /** Why the system closed it. */
  why() {
    try { return sim('spawn', this.id, 'log', 'show', '--style', 'compact', '--last', '3m', '--predicate', 'eventMessage CONTAINS "vholta" AND (process == "runningboardd" OR process == "SpringBoard" OR process == "launchd_sim" OR process == "ReportCrash")').split('\n').filter((l) => /terminat|exit|kill|suspend|crash|expir|jetsam|signal|status/i.test(l)).slice(-50).map((l) => l.slice(0, 420)).join('\n'); } catch (e) { return String(e.message).slice(0, 300); }
  }
  ready = () => until(() => existsSync(join(this.dir, 'ready')), this.name + ' shows the page', 90000);
  close() { sim('terminate', this.id, 'app.vholta'); }
  shot(name) { try { sim('io', this.id, 'screenshot', join(shots, name + '.png')); } catch (e) { console.log('no picture', String(e.message).slice(0, 200)); } }
  /** What the system says about the app. */
  system() {
    try { return sim('spawn', this.id, 'log', 'show', '--style', 'compact', '--last', '3m', '--predicate', 'process == "Vholta" AND (messageType == error OR messageType == fault OR subsystem == "com.apple.WebKit")').split('\n').slice(-60).join('\n'); } catch (e) { return String(e.message).slice(0, 300); }
  }
  log = () => (existsSync(join(this.dir, 'log.txt')) ? readFileSync(join(this.dir, 'log.txt'), 'utf8') : '');

  /** Runs a function in the page. */
  async run(f, ...args) {
    const name = join(this.dir, String(++this.n)), code = `return await (${f})(...${JSON.stringify(args)});`;
    writeFileSync(name + '.tmp', code);
    renameSync(name + '.tmp', name + '.js');
    const raw = await until(() => existsSync(name + '.json') && readFileSync(name + '.json', 'utf8'), 'answer to ' + String(f).slice(0, 80), 40000);
    const r = JSON.parse(raw);
    if ('error' in r) throw new Error(r.error);
    return r.ok;
  }
  /** Calls the engine as the page does. */
  ask = (name, ...args) => this.run((name, args) => new Promise((ok, no) => {
    const old = window.__vholta.done, id = 1e6 + Math.floor(Math.random() * 1e6);
    window.__vholta.done = (i, good, v) => { if (i !== id) return old(i, good, v); window.__vholta.done = old; if (good) ok(v); else no(new Error(v)); };
    window.VholtaPhone.call(id, name, JSON.stringify(args));
  }), name, args);
  /** Waits for something visible, and gives its text. */
  see = (css, text = '', ms = 15000) => until(() => this.run((css, text) => {
    const x = [...document.querySelectorAll(css)].find((x) => x.textContent.includes(text) && x.getClientRects().length);
    return x ? x.textContent.slice(0, 200) || ' ' : '';
  }, css, text), `${this.name} shows ${css} ${text}`, ms);
  async click(css, text = '', nth = 0) {
    await this.see(css, text);
    await this.run((css, text, nth) => [...document.querySelectorAll(css)].filter((x) => x.textContent.includes(text) && x.getClientRects().length).at(nth).click(), css, text, nth);
  }
  write = (css, text) => this.run((css, text) => {
    const x = document.querySelector(css), p = x.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    x.focus();
    Object.getOwnPropertyDescriptor(p, 'value').set.call(x, text);
    x.dispatchEvent(new Event('input', { bubbles: true }));
  }, css, text);
}
