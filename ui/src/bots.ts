import { t } from './i18n';
import type { IconName } from './icons';
import type { Key } from './i18n';

// The bots that come ready to use. Each one is a small program that anyone can read and change; what
// they say is in their configuration, in the language of whoever makes them.

export interface Ready {
  kind: string; icon: IconName; name: Key; text: Key; code: string;
  /** What it starts with. `ch` is the first channel it is allowed in. */
  config: (ch: string) => Record<string, unknown>;
}

export const readyBots: Ready[] = [
  {
    kind: 'welcome', icon: 'hand', name: 'bot.welcome', text: 'bot.welcomeText',
    config: (ch) => ({ channel: ch, text: t('bot.welcomeSay') }),
    code: `bot.on('join', (person) => {
  bot.send(config.channel, config.text.replace(/\\{user\\}/g, person.mention));
});
`,
  },
  {
    kind: 'dice', icon: 'dice', name: 'bot.dice', text: 'bot.diceText',
    config: () => ({ dice: t('bot.cDice'), coin: t('bot.cCoin'), pick: t('bot.cPick'), help: [t('bot.hDice'), t('bot.hCoin'), t('bot.hPick')], sides: [t('bot.heads'), t('bot.tails')] }),
    code: `const roll = (n) => 1 + Math.floor(Math.random() * n);

bot.command(config.dice, config.help[0], (msg, args) => {
  const said = args[0] || '1d6';
  const m = /^(\\d{0,2})d(\\d{1,4})$/i.exec(said) || (/^\\d{1,4}$/.test(said) ? ['', '1', said] : null);
  if (!m || Number(m[2]) < 1) return msg.reply('/' + config.dice + ' 2d6');
  const all = [];
  for (let i = 0; i < Math.min(20, Number(m[1]) || 1); i++) all.push(roll(Number(m[2])));
  msg.reply('🎲 ' + all.join(' + ') + (all.length > 1 ? ' = **' + all.reduce((a, b) => a + b) + '**' : ''));
});

bot.command(config.coin, config.help[1], (msg) => msg.reply('🪙 ' + config.sides[roll(2) - 1]));

bot.command(config.pick, config.help[2], (msg) => {
  const list = msg.rest.split(',').map((x) => x.trim()).filter(Boolean);
  if (list.length > 1) msg.reply('👉 ' + list[roll(list.length) - 1]);
  else msg.reply('/' + config.pick + ' pizza, sushi, tacos');
});
`,
  },
  {
    kind: 'remind', icon: 'timer', name: 'bot.remind', text: 'bot.remindText',
    config: () => ({ name: t('bot.cRemind'), help: t('bot.hRemind'), how: t('bot.remindHow'), ok: t('bot.remindOk') }),
    code: `const units = { s: 1, m: 60, h: 3600, d: 86400 };
const list = bot.get('list', []);

const wait = (r) => bot.after(Math.max(1, (r.at - Date.now()) / 1000), () => {
  list.splice(list.indexOf(r), 1);
  bot.set('list', list);
  bot.send(r.channel, '⏰ ' + r.who + ' ' + r.text);
});
list.forEach(wait); // the ones from last time

bot.command(config.name, config.help, (msg, args) => {
  const m = /^(\\d{1,4})([smhd])$/i.exec(args[0] || '');
  const text = args.slice(1).join(' ');
  const seconds = m ? Number(m[1]) * units[m[2].toLowerCase()] : 0;
  if (!seconds || seconds > 30 * 86400 || !text || list.length >= 200) return msg.reply(config.how);
  const r = { at: Date.now() + seconds * 1000, channel: msg.channel, who: msg.author.mention, text: text.slice(0, 500) };
  list.push(r);
  bot.set('list', list);
  wait(r);
  msg.reply(config.ok.replace('{t}', args[0]));
});
`,
  },
  {
    kind: 'answers', icon: 'message', name: 'bot.answers', text: 'bot.answersText',
    config: () => ({ list: [{ when: t('bot.answersWhen'), say: t('bot.answersSay') }] }),
    code: `const plain = (s) => ' ' + s.toLowerCase().normalize('NFD').replace(/[\\u0300-\\u036f]/g, '')
  .split(/[\\s.,;:!?¿¡()"'…]+/).filter(Boolean).join(' ') + ' ';

const list = config.list.map((x) => ({ say: x.say, when: x.when.split(',').map(plain).filter((w) => w.trim()) }));

bot.on('message', (msg) => {
  const said = plain(msg.text);
  const found = list.find((x) => x.when.some((w) => said.includes(w)));
  if (found) msg.reply(found.say.replace(/\\{user\\}/g, msg.author.mention));
});
`,
  },
  {
    kind: 'announce', icon: 'announce', name: 'bot.announce', text: 'bot.announceText',
    config: (ch) => ({ channel: ch, minutes: 1440, list: [t('bot.announceSay')] }),
    code: `const say = () => {
  const i = bot.get('next', 0) % config.list.length;
  bot.set('next', i + 1);
  bot.set('last', Date.now());
  bot.send(config.channel, config.list[i]);
};

// It keeps count even if the app was closed meanwhile.
const left = config.minutes * 60 - (Date.now() - bot.get('last', 0)) / 1000;
bot.after(Math.max(5, left), () => {
  say();
  bot.every(config.minutes, say);
});
`,
  },
  {
    kind: 'own', icon: 'terminal', name: 'bot.own', text: 'bot.ownText', config: () => ({}),
    code: `// bot.command(name, description, (msg, args) => …)
// bot.on('message' | 'join', …)   bot.every(minutes, …)   bot.after(seconds, …)
// bot.send(channel, text)   bot.get(key, default)   bot.set(key, value)   bot.log(…)
// msg.text   msg.author.name   msg.author.mention   msg.reply(text)   msg.react('👍')

bot.command('ping', '', (msg) => msg.reply('pong'));
`,
  },
];
