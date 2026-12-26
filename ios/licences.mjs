// Gathers the licences of everything that travels inside the app: node ios/licences.mjs <out>
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url)), root = resolve(here, '..');
const bar = '='.repeat(70), out = [];
const texts = (dir) => readdirSync(dir, { withFileTypes: true }).filter((f) => f.isFile() && /^(licen[cs]e|copying|notice)/i.test(f.name)).map((f) => readFileSync(join(dir, f.name), 'utf8').trim());
const add = (name, list) => { if (!list.length) throw new Error('No licence in ' + name); out.push(`${bar}\n${name}\n${bar}\n\n${list.join('\n\n')}`); };

const mods = execFileSync('go', ['list', '-modfile=go.ios.mod', '-deps', '-f', '{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}', '.'],
  { cwd: root, encoding: 'utf8', maxBuffer: 1 << 26, env: { ...process.env, GOOS: 'ios', GOARCH: 'arm64', CGO_ENABLED: '1' } });
for (const line of [...new Set(mods.split(/\r?\n/).filter(Boolean))].sort()) {
  const [path, version, dir] = line.split('\t');
  // The parts of lyrebird under the GPL (obfs4 and meek) are not inside: see internal/pt.
  add(`${path} ${version}`, path.endsWith('/lyrebird') ? [readFileSync(join(dir, 'LICENSE'), 'utf8').trim()] : texts(dir));
}
add('Go', [readFileSync(join(execFileSync('go', ['env', 'GOROOT'], { encoding: 'utf8' }).trim(), 'LICENSE'), 'utf8').trim()]);

const ui = join(root, 'ui'), { dependencies } = JSON.parse(readFileSync(join(ui, 'package.json'), 'utf8'));
for (const name of [...Object.keys(dependencies), '@preact/signals-core', 'emojibase-data']) {
  const dir = [join(ui, 'node_modules', name), join(ui, 'node_modules', '@preact', 'signals', 'node_modules', name)].find(existsSync);
  const found = texts(dir);
  add(name, found.length ? found : [`${JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8')).license}`]);
}
add('Outfit and Figtree (fonts)', ['Copyright 2021 The Outfit Project Authors (https://github.com/Outfitio/Outfit-Fonts)\nCopyright 2022 The Figtree Project Authors (https://github.com/erikdkennedy/figtree)\n\nLicensed under the SIL Open Font License, Version 1.1: https://openfontlicense.org']);
writeFileSync(resolve(process.argv[2]), 'Vholta carries inside the work of all these people. Thank you.\n\n' + readFileSync(join(here, 'Licences-Tor.txt'), 'utf8').trim() + '\n\n\n' + out.join('\n\n\n') + '\n');
console.log(out.length, 'licences');
