import { Phone, device, sim, wait } from './phone.mjs';
import { resolve } from 'node:path';
const { id, system } = device(process.env.MODEL);
console.log('Simulator', system);
sim('bootstatus', id, '-b');
sim('install', id, resolve(process.argv[2]));
const phone = new Phone(id, 'layout');
phone.open();
await phone.ready();
await phone.see('.gate-card');
const errors = [];
async function check(name) {
  await wait(350);
  const result = await phone.run(() => {
    const bad = [];
    if (document.querySelector('.titlebar .wordmark')) bad.push('wordmark');
    for (const e of document.querySelectorAll('body *')) {
      if (!e.clientWidth || e.closest('.boot,.tip,.crop') || getComputedStyle(e).visibility === 'hidden' || e.matches('input,textarea,select,video,canvas,svg,svg *,img')) continue;
      const r = e.getBoundingClientRect();
      if (r.left >= innerWidth || r.right <= 0) continue;
      const overflow = e.scrollWidth - e.clientWidth;
      if (['auto', 'scroll'].includes(getComputedStyle(e).overflowX) && overflow > 2) bad.push(e.className + '+' + overflow);
      if (e.matches('.btn,.ibtn,.top,.top-tools,.tabs,.way,.sheet,.dlg,.pop,.picker,.composer,.composer-row,.stage,.irc-tools,.panel,.menu') && (r.right > innerWidth + 1 || r.left < -1)) bad.push(e.className + ' ' + r.left + '..' + r.right);
    }
    return {width:innerWidth,height:innerHeight,bad};
  });
  console.log(name, JSON.stringify(result));
  if (result.bad.length) errors.push(name);
  phone.shot(name);
}
await check('welcome');
await phone.click('.gate-card .btn.primary');
await phone.write('.gate-card input:not([type=checkbox])','Prueba de pantalla');
await check('profile');
await phone.click('.gate-card form .btn.primary');
await phone.see('.looks');
await check('looks');
await phone.click('.gate-foot .btn.primary');
await phone.see('.shell .rail','',90000);
await wait(500);
await phone.click('.dlg-foot .btn.primary');
await check('friends');
const b = await phone.ask('Boot');
await phone.ask('SaveSettings', {...b.settings,tor:false,language:'es',motion:false});
for(const style of ['vholta','modern','retro','irc']) {
  await phone.click('.burger');
  await phone.click('.mecard .ibtn:last-child');
  await phone.click('.sheet-nav .chan','',4);
  await phone.click('.looks button','',['vholta','modern','retro','irc'].indexOf(style));
  await check(style+'-settings');
  await phone.click('.sheet-main > header .ibtn:last-child');
  await phone.run(()=>document.querySelector('.veil')?.click());
  await check(style+'-friends');
  if(style==='irc') {
    await phone.click('.irc-toggle');
    await check('irc-toolbar');
    await phone.click('.irc-toggle');
  }
  await phone.click('.burger');
  await phone.click('.side .chan','',3);
  await check(style+'-network');
  await phone.click('.burger');
  await phone.click('.side .chan','',2);
  await check(style+'-explore');
  await phone.click('.home .top-tools .btn.primary');
  await check(style+'-create');
  await phone.click('.dlg-head .ibtn');
  await phone.click('.burger');
  await phone.click('.side .chan','',0);
  await wait(250);
}
console.log('layout errors',errors);
if(errors.length) process.exitCode=1;
