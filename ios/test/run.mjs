// Uses the app like a person would, in a simulated iPhone, with a computer as the other one.
// On a Mac, after ios/build.sh and the Debug build: node ios/test/run.mjs <Vholta.app> <test copy for computers>
import { execFileSync, spawn } from 'node:child_process';
import { mkdirSync, readFileSync, rmSync } from 'node:fs';
import { cpus, loadavg } from 'node:os';
import { resolve } from 'node:path';
import { chromium } from 'playwright-core';
import { Phone, device, shots, sim, until, wait } from './phone.mjs';

const [app, exe] = process.argv.slice(2).map((x) => resolve(x));
const began = Date.now(), only = process.env.ONLY?.split(',');
let fails = 0, engine;
const load = () => loadavg().map((x) => x.toFixed(0)).join(' ') + ' for ' + cpus().length; // those machines are shared, and sometimes slow
const step = async (name, f, needed = false) => {
  if (only && !only.some((x) => name.includes(x))) return;
  const at = ((Date.now() - began) / 1000).toFixed(0).padStart(4) + 's';
  try {
    const r = await f();
    console.log(at, 'ok  ', name, r === undefined ? '' : JSON.stringify(r));
  } catch (e) {
    fails++;
    console.log(at, 'FAIL', name, '::', String(e.message).split('\n')[0], '(load ' + load() + ')');
    phone.shot(`fail-${fails}-phone`);
    await pc?.screenshot({ path: `${shots}/fail-${fails}-pc.png` }).catch(() => {});
    if (needed) {
      console.log(phone.log().slice(-6000), '\n--- system\n', phone.system());
      engine?.kill();
      process.exit(1);
    }
  }
};

const { id, system } = device(process.env.MODEL ?? 'iPhone 18 Pro');
if (!app) process.exit(0); // it starts while the app is being built, because the first time takes minutes
sim('bootstatus', id, '-b');
sim('status_bar', id, 'override', '--time', '9:41', '--batteryState', 'charged', '--batteryLevel', '100', '--cellularBars', '4');
sim('install', id, app);
for (const x of ['microphone', 'camera']) sim('privacy', id, 'grant', x, 'app.vholta');
const phone = new Phone(id, 'phone');
console.log('iOS', system);

// The computer
const port = 19050, dir = resolve('build/ios/test/pc');
rmSync(dir, { recursive: true, force: true });
mkdirSync(dir, { recursive: true });
engine = spawn(exe, [], { cwd: process.cwd(), env: { ...process.env, VHOLTA_BRIDGE: `127.0.0.1:${port}`, VHOLTA_DATA_DIR: dir }, stdio: ['ignore', 'ignore', 'ignore'] });
const ask = async (m, ...a) => {
  const r = await fetch(`http://127.0.0.1:${port}/bridge/call/${m}`, { method: 'POST', body: JSON.stringify(a) }), x = await r.text();
  if (!r.ok) throw new Error(m + ': ' + x);
  return JSON.parse(x);
};
let pc;
const boot = () => phone.ask('Boot'), space = async (id) => (await boot()).snapshot.spaces.find((s) => s.id === id);
let dm, me, ana;

await step('it opens', async () => {
  phone.open();
  await wait(1200);
  phone.shot('01-loading');
  await phone.ready();
  await phone.see('.gate-card');
  phone.shot('02-welcome');
  return phone.run(() => ({
    agent: navigator.userAgent, secure: isSecureContext, width: innerWidth, height: innerHeight, dpr: devicePixelRatio, origin: location.origin,
    has: Object.fromEntries(['AudioEncoder', 'AudioDecoder', 'VideoEncoder', 'VideoDecoder', 'MediaStreamTrackProcessor', 'MediaStreamTrackGenerator', 'VideoFrame', 'AudioWorkletNode', 'RTCPeerConnection'].map((x) => [x, x in window])),
    media: !!navigator.mediaDevices?.getUserMedia,
  }));
}, true);
await step('codecs', () => phone.run(async () => {
  const v = async (codec) => { const e = await VideoEncoder.isConfigSupported({ codec, width: 640, height: 480, bitrate: 5e5, framerate: 24, latencyMode: 'realtime', bitrateMode: 'variable' }).then((x) => x.supported, (e) => String(e)); const d = await VideoDecoder.isConfigSupported({ codec }).then((x) => x.supported, (e) => String(e)); return [e, d]; };
  const a = (o) => AudioEncoder.isConfigSupported({ codec: 'opus', sampleRate: 48000, numberOfChannels: 1, bitrate: 28000, ...o }).then((x) => x.supported, (e) => String(e));
  return { vp8: await v('vp8'), vp9: await v('vp09.00.51.08'), opus: await a({}), opus60: await a({ opus: { frameDuration: 60000, application: 'voip' } }) };
}));
await step('a new account, by hand', async () => {
  await phone.click('.gate-card .btn.primary');
  await phone.see('.gate-card form');
  await phone.write('.gate-card input:not([type=checkbox])', 'Teléfono');
  await wait(300);
  phone.shot('03-name');
  await phone.click('.gate-card form .btn.primary');
  const t0 = Date.now();
  await phone.see('.gate-card .themes .theme.own');
  if (await phone.run(() => !!document.querySelector('.looks') || document.documentElement.dataset.look !== 'vholta')) {
    throw Error('The iPhone setup must use the default interface');
  }
  await phone.click('.theme.t-green');
  await until(async () => (await boot()).settings.theme === 'green', 'color saved');
  await phone.click('.gate-foot .btn.primary');
  await phone.see('.shell .rail', '', 90000);
  const seconds = Math.round((Date.now() - t0) / 1000);
  await wait(600);
  phone.shot('04-ways');
  await phone.click('.dlg-foot .btn.primary');
  await wait(600);
  phone.shot('05-home');
  const b = await boot();
  me = b.snapshot.me.id;
  return { seconds, load: load(), version: b.version, platform: b.platform, device: b.device, sealed: b.vault, tor: b.tor.binaryFound, bridges: b.tor.bridgesAvailable, bluetooth: b.nearby.btHardware, lan: b.nearby.lan };
}, true);

execFileSync('say', ['-o', dir + '/voice.wav', '--data-format=LEI16@48000', 'Hello, this is the computer speaking to the phone. One, two, three, four, five, six, seven, eight.']);
const chrome = await chromium.launch({ channel: 'chrome', headless: true, args: ['--use-fake-device-for-media-stream', '--use-fake-ui-for-media-stream', '--autoplay-policy=no-user-gesture-required', `--use-file-for-fake-audio-capture=${dir}/voice.wav`] });
await step('the computer', async () => {
  const b = await until(() => ask('Boot'), 'the engine of the computer');
  await ask('SaveSettings', { ...b.settings, tor: false, direct: false, directAsked: true, bluetooth: false, btAuto: false, lan: true, lanAuto: true, language: 'es', port: 18950 });
  await ask('Create', { name: 'Ana', avatar: '', color: '', bio: '', password: '', old: '' });
  ana = (await ask('Boot')).snapshot.me.id;
  pc = await (await chrome.newContext({ viewport: { width: 1180, height: 780 }, permissions: ['microphone', 'camera'] })).newPage();
  pc.setDefaultTimeout(20000);
  pc.on('pageerror', (e) => { fails++; console.log('PAGEERROR', String(e.stack).slice(0, 300)); });
  await pc.addInitScript(() => { // a camera with something that moves
    const old = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
    navigator.mediaDevices.getUserMedia = (o) => {
      if (!o.video) return old(o);
      const c = document.createElement('canvas');
      c.width = 1280; c.height = 720;
      const x = c.getContext('2d');
      let n = 0;
      setInterval(() => { x.fillStyle = '#1c8a4a'; x.fillRect(0, 0, 1280, 720); x.fillStyle = '#fff'; x.fillRect((n += 9) % 1280, 400, 120, 120); }, 33);
      return Promise.resolve(c.captureStream(30));
    };
  });
  await pc.goto(`http://127.0.0.1:${port}/`);
  await pc.waitForSelector('.shell .rail');
}, true);
await step('they become friends', async () => {
  await phone.ask('AddFriend', await ask('MyCode'), '');
  await until(async () => (await ask('Boot')).snapshot.friends.some((f) => f.state === 'in'), 'the request arrives', 30000);
  await ask('AcceptFriend', me);
  await until(async () => (await boot()).snapshot.friends.some((f) => f.id === ana && f.state === 'friend'), 'friends', 20000);
  return (await boot()).snapshot.net;
}, true);
const openChat = async (picture) => {
  await phone.click('.burger');
  await wait(500);
  if (picture) phone.shot(picture);
  await phone.click('.side .chan.dm');
  await phone.see('.composer textarea');
};
await step('messages in both directions', async () => {
  dm = await ask('OpenDM', me);
  await ask('Send', dm, 'dm', { text: 'hola desde el **ordenador**' });
  await until(async () => (await space(dm))?.last, 'the message arrives');
  await openChat('06-drawer');
  await phone.see('.msg-text', 'hola desde el ordenador');
  await phone.write('.composer textarea', 'hola desde el iPhone 👋');
  await wait(300);
  await phone.run(() => [...document.querySelectorAll('.composer button')].at(-1).click());
  await pc.click('.rail-dm, .chan.dm');
  await pc.waitForSelector('.msg-text >> text=hola desde el iPhone');
  await wait(500);
  phone.shot('06-chat');
});
await step('iOS notifications', async () => {
  const delivered = () => phone.run(() => new Promise((resolve) => {
    const old = window.__vholta.done;
    const id = 700000;
    window.__vholta.done = (i, ok, value) => {
      if (i !== id) return old(i, ok, value);
      window.__vholta.done = old;
      resolve(value);
    };
    window.webkit.messageHandlers.vholta.postMessage({ op: 'testNotices', id });
  }));
  await until(() => phone.run(() => window.VholtaPhone.allowed('notices')), 'notification permission');
  await phone.click('.burger');
  await phone.click('.sico.home');
  await phone.see('.main.home');
  const send = async (text) => await ask('Send', dm, 'dm', { text });
  const first = await send('en primer plano');
  await until(async () => JSON.stringify(await space(dm)).includes('en primer plano'), 'foreground message');
  if ((await delivered()).some(n => n.id === first.id)) throw Error('foreground alert');
  sim('launch', id, 'com.apple.Preferences');
  await wait(300);
  const a = await send('aviso uno ||secreto||');
  const b = await send('aviso dos');
  await wait(1600);
  phone.open({}, true);
  await phone.see('.main.home');
  const items = await until(async () => {
    const list = await delivered();
    return list.some(n => n.id === a.id) && list.some(n => n.id === b.id) && list;
  }, 'two delivered notifications', 20000);
  const one = items.find(n => n.id === a.id), two = items.find(n => n.id === b.id);
  if (one.room !== two.room || one.room !== dm + '/dm' || one.category !== 'vholta.message' ||
      one.text.includes('secreto') || two.text !== 'aviso dos' || two.tag !== dm + '/dm/' + b.id) {
    throw Error('wrong preview, group or destination');
  }
  await phone.run(tag => window.__vholta.events([{ t: 'open', d: tag }]), two.tag);
  await phone.see('.msg-text', 'aviso dos');
  await phone.ask('MarkRead', dm, 'dm');
  await until(async () => !(await delivered()).some(n => n.room === one.room), 'read notices cleared');
  console.log('Notifications grouped, spoiler hidden, destination opened and notices cleared');
});
await step('send with keyboard open', async () => {
  const text = 'Mensaje con el teclado abierto';
  await phone.write('.composer textarea', Array(12).fill(text).join('\n'));
  const pressed = await phone.run(() => {
    const field = document.querySelector('.composer textarea');
    const button = document.querySelector('.composer .send');
    const down = new MouseEvent('mousedown', { bubbles: true, cancelable: true });
    button.dispatchEvent(down);
    button.click();
    return down.defaultPrevented && document.activeElement === field;
  });
  if (!pressed) throw Error('Send lost the keyboard focus');
  await phone.see('.msgs .msg:last-child', text);
  await phone.write('.composer textarea', 'Último mensaje');
  await phone.click('.composer .send');
  await phone.see('.msgs .msg:last-child', 'Último mensaje');
  await until(() => phone.run(() => {
    const list = document.querySelector('.msgs');
    const last = list.querySelector('.msg:last-child').getBoundingClientRect();
    const visible = list.getBoundingClientRect();
    return document.activeElement === document.querySelector('.composer textarea') &&
      last.top >= visible.top - 1 && last.bottom <= visible.bottom + 1 &&
      list.scrollHeight - list.scrollTop - list.clientHeight <= 1;
  }), 'last message visible with the composer focused');
  phone.shot('06-keyboard');
});
await step('mobile controls', async () => {
  await phone.click('.top-tools .ibtn:last-child');
  await phone.click('.menu > button[data-sub]');
  await phone.click('.menu-head .ibtn:first-child');
  await phone.click('.menu-head .ibtn:last-child');
  await phone.click('.msgs .msg:last-child .message-actions');
  await phone.see('.menu-emojis');
  phone.shot('07-message-menu');
  await phone.click('.menu-head .ibtn:last-child');
  await phone.click('.composer-side > .ibtn:first-of-type');
  await phone.click('.picker footer .btn');
  await phone.click('.burger');
  await phone.click('.mecard-who');
  await phone.see('.menu-head');
  if (await phone.run(() => document.querySelector('kbd') !== null || /Ctrl\s*\+/i.test(document.body.innerText))) {
    throw Error('Desktop shortcut visible in the iPhone interface');
  }
  phone.shot('08-profile-menu');
  await phone.click('.menu-head .ibtn:last-child');
  await phone.click('.mecard > .ibtn:last-child');
  await phone.click('.sheet-nav .chan', 'Appearance');
  await phone.see('.sheet-body .theme.t-green.on');
  if (await phone.run(() => !!document.querySelector('.looks') || document.documentElement.dataset.look !== 'vholta')) {
    throw Error('Only colors should be selectable on iPhone');
  }
  phone.shot('09-appearance');
  await phone.click('.sheet-body .theme.t-kordus');
  await until(async () => (await boot()).settings.theme === 'kordus', 'original color restored');
  await phone.click('.sheet-main header .ibtn:last-child');
  await phone.click('.veil');
});
await step('fixed mobile style', async () => {
  const original = (await boot()).settings;
  for (const style of ['modern', 'retro', 'irc']) {
    const saved = await phone.ask('SaveSettings', { ...original, style, theme: 'amber', fontSize: 18 });
    if (saved.style !== 'vholta' || saved.theme !== 'amber' || saved.fontSize !== 18) {
      throw Error('Mobile settings must preserve colors and text size while ignoring other styles');
    }
  }
  await phone.ask('SaveSettings', original);
});
await step('a picture and a video come out of the sealed store', async () => {
  const png = readFileSync('ios/Vholta/Assets.xcassets/AppIcon.appiconset/icon.png').toString('base64');
  await pc.evaluate(async (b) => {
    const send = async (name, blob) => {
      const t = new DataTransfer();
      t.items.add(new File([blob], name, { type: blob.type }));
      document.querySelector('.composer textarea').dispatchEvent(new ClipboardEvent('paste', { clipboardData: t, bubbles: true, cancelable: true }));
      await new Promise((r) => setTimeout(r, 1200));
      document.querySelector('.composer textarea').dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
      await new Promise((r) => setTimeout(r, 1200));
    };
    await send('icono.png', new Blob([Uint8Array.from(atob(b), (c) => c.charCodeAt(0))], { type: 'image/png' }));
    const c = document.createElement('canvas');
    c.width = 640; c.height = 360;
    const x = c.getContext('2d');
    let n = 0;
    const paint = setInterval(() => { x.fillStyle = '#1c8a4a'; x.fillRect(0, 0, 640, 360); x.fillStyle = '#fff'; x.fillRect((n += 9) % 640, 200, 60, 60); }, 33);
    let clip;
    for (const kind of ['video/mp4;codecs=avc1.42E01E', 'video/webm;codecs=vp8']) { // some machines say that they can, and give nothing
      if (!MediaRecorder.isTypeSupported(kind)) continue;
      const r = new MediaRecorder(c.captureStream(30), { mimeType: kind }), got = [];
      r.ondataavailable = (e) => got.push(e.data);
      const end = new Promise((ok) => { r.onstop = r.onerror = ok; });
      r.start(500);
      await new Promise((ok) => setTimeout(ok, 3000));
      if (r.state !== 'inactive') r.stop();
      await end;
      clip = new File(got, 'clip.' + (kind.includes('mp4') ? 'mp4' : 'webm'), { type: kind.split(';')[0] });
      if (clip.size > 2000) break;
    }
    clearInterval(paint);
    await send(clip.name, clip);
  }, png);
  const pic = await until(() => phone.run(() => { const i = document.querySelector('.pic img'); return i?.complete && i.naturalWidth ? [i.naturalWidth, i.src.slice(0, 40)] : 0; }), 'the picture', 25000);
  const video = await until(() => phone.run(async () => {
    const v = document.querySelector('.pic.video video');
    if (!v) { document.querySelector('.pic.video button')?.click(); return 0; }
    if (v.readyState < 2) { v.load(); await v.play().catch(() => 0); await new Promise((r) => setTimeout(r, 1500)); }
    return v.readyState >= 2 ? [v.videoWidth, v.currentTime > 0, v.currentSrc.slice(-24)] : v.error ? ['error ' + v.error.message] : 0;
  }), 'the video', 25000);
  phone.shot('07-media');
  return { pic, video };
});
await step('a file goes from the phone', async () => {
  await phone.run(async () => {
    const t = new DataTransfer();
    t.items.add(new File([new Uint8Array(1500000).fill(7)], 'notas.bin', { type: 'application/octet-stream' }));
    document.querySelector('.composer textarea').dispatchEvent(new ClipboardEvent('paste', { clipboardData: t, bubbles: true, cancelable: true }));
  });
  await wait(1500);
  await phone.run(() => [...document.querySelectorAll('.composer button')].at(-1).click());
  await pc.waitForSelector('.fcard >> text=notas.bin', { timeout: 20000 });
});

const heard = (n = 2) => until(() => phone.run((n) => document.querySelectorAll('.tile.talking').length >= n, n), 'everybody speaks, on the phone', 15000);
const calls = async (name, way) => {
  await step(`${name}: voice`, async () => {
    await pc.click('.top-tools .ibtn >> nth=0');
    await until(() => phone.run(async (space) => {
      const fallback = document.querySelector('.incoming .yes');
      if (fallback) { fallback.click(); return true; }
      return window.__vholta.systemCall('answer', space);
    }, dm), 'accept incoming call', 20000);
    await pc.waitForFunction(() => document.querySelectorAll('.stage .tile').length === 2);
    await until(() => phone.run((way) => document.querySelector(`.tile .path.${way}`) && 1, way), 'the way is ' + way, 25000);
    await heard();
    await until(() => pc.evaluate(() => document.querySelectorAll('.tile.talking').length === 2), 'everybody speaks, on the computer', 15000);
    phone.shot(`08-${way}-voice`);
  });
  if (way === 'private') return;
  await step(`${name}: video from the computer`, async () => {
    await pc.click('.callbar .round >> nth=2');
    await until(() => phone.run(() => document.querySelector('.tile.person.video video')?.videoWidth ?? 0), 'the picture', 20000);
    await wait(1200);
    phone.shot(`09-${way}-video`);
    return phone.run(async () => { const v = document.querySelector('.tile.video video'); let n = 0, go = true; const f = () => { n++; if (go) v.requestVideoFrameCallback(f); }; v.requestVideoFrameCallback(f); await new Promise((r) => setTimeout(r, 2000)); go = false; return { fps: Math.round(n / 2), width: v.videoWidth }; });
  });
  await step(`${name}: video from the phone`, async () => {
    await pc.click('.callbar .round >> nth=2');
    await wait(800);
    await phone.run(() => document.querySelectorAll('.callbar .round')[2].click());
    await pc.waitForFunction(() => [...document.querySelectorAll('.tile.person.video video')].some((v) => v.videoWidth), null, { timeout: 20000 });
    await wait(1200);
    phone.shot(`10-${way}-camera`);
    await pc.screenshot({ path: `${shots}/10-${way}-camera-pc.png` });
    let r = { fps: 0 };
    for (let i = 0; i < 6 && r.fps < 5; i++) r = await pc.evaluate(async () => { const v = document.querySelector('.tile.video video'); let n = 0, go = true; const f = () => { n++; if (go) v.requestVideoFrameCallback(f); }; v.requestVideoFrameCallback(f); await new Promise((r) => setTimeout(r, 2000)); go = false; return { fps: Math.round(n / 2), width: v.videoWidth }; });
    if (r.fps < 5) throw new Error(JSON.stringify(r));
    return r;
  });
};
const hang = () => step('hang up', async () => {
  await phone.run(() => document.querySelector('.round.hang').click());
  await pc.waitForSelector('.calldock', { state: 'detached' });
  await wait(1500);
});
// The pages read the settings when they open.
const change = async (o) => {
  for (const x of [ask, phone.ask]) await x('SaveSettings', { ...(await x('Boot')).settings, ...o });
  await pc.reload();
  await phone.run(() => { window.old = true; setTimeout(() => location.reload(), 50); });
  await until(() => phone.run(() => !window.old && !!document.querySelector('.shell .rail')), 'the page again', 30000);
  await openChat();
  await pc.click('.chan.dm');
  await pc.waitForSelector('.composer textarea');
};
const callCases = [
  ['direct call', 'direct'],
  ['call through the other', 'relay', 'nobody sees addresses', { privateCall: true }],
  ['call inside the links', 'private', 'nobody in the middle', { privateCall: true, callRelay: 'off' }],
];
for (const [name, way, setup, options] of callCases) {
  if (only && !only.some((x) => name.includes(x) || x.startsWith(name))) continue;
  if (setup) await step(setup, () => change(options));
  await calls(name, way);
  await hang();
}

await step('settings', async () => {
  for (const [n, name] of [['net', 'Red'], ['voice', 'Voz'], ['data', 'Datos']]) {
    await phone.run((name) => {
      if (!document.querySelector('.settings, .set-nav, .set')) [...document.querySelectorAll('button')].find((b) => /Ajustes|Settings/.test(b.getAttribute('aria-label') ?? b.textContent))?.click();
    }, name);
    await wait(700);
    phone.shot('11-settings-' + n);
    break;
  }
});
await step('Tor starts inside the app', async () => {
  const t0 = Date.now();
  await until(async () => (await boot()).tor.bootstrapped, 'Tor', 120000);
  await until(async () => (await boot()).tor.published, 'the onion address', 90000);
  return { seconds: Math.round((Date.now() - t0) / 1000), transport: (await boot()).tor.transport };
});
await step('Tor off and on, and through a bridge', async () => {
  const was = phone.pid(), took = {};
  const set = async (o) => phone.ask('SaveSettings', { ...(await boot()).settings, ...o });
  for (let i = 0; i < 4; i++) { await set({ tor: false }); await set({ tor: true }); }
  for (const [name, o, on] of [['off', { tor: false }, false], ['on', { tor: true }, true], ['snowflake', { torBridges: 'snowflake' }, true], ['direct', { torBridges: 'direct' }, true]]) {
    const t0 = Date.now();
    await set(o);
    await until(async () => { const t = (await boot()).tor; return on ? t.bootstrapped && (!o.torBridges || t.transport === name) : !t.running; }, 'Tor ' + name, 120000);
    took[name] = Math.round((Date.now() - t0) / 1000);
  }
  await set({ torBridges: 'auto' });
  if (phone.pid() !== was) throw new Error('the app was closed');
  return took;
});
await step('it opens again with the same account', async () => {
  phone.close();
  await wait(500);
  phone.open();
  await phone.ready();
  await phone.see('.shell .rail', '', 20000);
  if ((await boot()).snapshot.me.id !== me) throw new Error('another account');
  await until(async () => (await boot()).snapshot.net.links?.length || (await boot()).snapshot.friends[0].online, 'linked again', 30000).catch(() => 0);
  await ask('Send', dm, 'dm', { text: 'después de reiniciar' });
  await until(async () => (await space(dm)).last?.text?.includes('después') || JSON.stringify(await space(dm)).includes('después'), 'a message after opening again', 40000);
});
await step('frozen in the background, it comes back', async () => {
  const was = phone.pid(), life = [];
  sim('launch', id, 'com.apple.Preferences');
  await wait(4000);
  await ask('Send', dm, 'dm', { text: 'aviso mientras estás fuera' });
  await wait(3000);
  phone.shot('12-notice');
  for (let i = 0; i < 9; i++) {
    life.push(phone.pid() === was);
    await wait(4500);
  }
  await ask('Send', dm, 'dm', { text: 'mensaje durante el sueño' });
  await wait(3000);
  const now = phone.pid();
  phone.open({}, true);
  const t0 = Date.now();
  await until(async () => JSON.stringify(await space(dm)).includes('durante el sueño'), 'the message that waited', 60000);
  const seconds = Math.round((Date.now() - t0) / 1000);
  if (now !== was) throw new Error(`it was closed: ${was} ${now} ${life}`);
  await ask('Send', dm, 'dm', { text: 'y otro al volver' });
  await until(async () => JSON.stringify(await space(dm)).includes('otro al volver'), 'a message after coming back', 20000);
  const tor = await until(async () => { const t = (await boot()).tor; return t.bootstrapped && t; }, 'Tor again', 120000), back = Math.round((Date.now() - t0) / 1000);
  const published = await until(async () => {
    const state = (await boot()).tor;
    return state.published && state.onionAddr && state;
  }, 'the onion address again', 120000).catch(async (err) => {
    const state = (await boot()).tor;
    console.log('Tor after wake', JSON.stringify({
      transport: state.transport, running: state.running, progress: state.progress,
      address: !!state.onionAddr, published: state.published, error: state.error,
      attempt: state.attempt, seconds, back,
    }));
    throw err;
  });
  if (!published.bootstrapped) throw Error('Tor lost its circuit after publishing');
  phone.shot('13-back');
  return { seconds, tor: back, onion: Math.round((Date.now() - t0) / 1000), transport: tor.transport };
});
await step('mobile lock screen', async () => {
  const password = 'test password';
  await phone.ask('SetPassword', '', password);
  await phone.ask('SetPin', password, '1234');
  await phone.ask('Lock');
  // The test changed the vault directly, so reload its saved state before checking the keypad.
  phone.open();
  await phone.ready();
  await phone.see('.pinpad');
  const fits = await phone.run(() => {
    const body = document.querySelector('.gate-body');
    const controls = body.querySelectorAll('.pin-dots, .pin-keys button, .pinpad > .btn, .linkish');
    return !body.querySelector('.gate-mark, h1, .gate-card > p') &&
      body.scrollHeight <= body.clientHeight && body.scrollWidth <= body.clientWidth &&
      [...controls].every(el => {
        const rect = el.getBoundingClientRect();
        return rect.top >= 0 && rect.bottom <= innerHeight && rect.left >= 0 && rect.right <= innerWidth;
      });
  });
  if (!fits) throw Error('The PIN screen must fit without scrolling');
  phone.shot('14-pin');
  await phone.click('.pinpad .btn');
  await phone.see('.gate-card input[type=password]');
  await phone.click('.gate-card form .btn:last-child');
  for (const digit of '1234') await phone.click('.pin-keys button', digit);
  await phone.see('.shell .rail', '', 60000);
});
if (fails) console.log('--- why\n' + phone.why());
const log = phone.log();
if (/panic|fatal error/i.test(log)) fails++;
console.log('--- what the page complained about\n' + [...new Set(log.split('\n'))].slice(-60).join('\n').slice(-6000));
console.log(fails ? fails + ' FAILURES' : 'ALL OK');
await chrome.close();
engine.kill();
process.exit(fails ? 1 : 0);
