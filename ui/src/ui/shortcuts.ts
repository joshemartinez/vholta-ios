import type { Key } from '../i18n';

export const shortcuts: { name: Key; keys: { keys: string; text: Key }[] }[] = [
  { name: 'keys.move', keys: [
    { keys: 'Ctrl K', text: 'keys.find' }, { keys: 'Alt ↑ ↓', text: 'keys.channels' }, { keys: 'Alt Shift ↑ ↓', text: 'keys.unread' }, { keys: 'Ctrl Alt ↑ ↓', text: 'keys.spaces' }, { keys: 'Alt ← →', text: 'keys.back' }, { keys: 'Ctrl F', text: 'keys.search' }, { keys: 'Esc', text: 'keys.read' },
  ] },
  { name: 'keys.write', keys: [
    { keys: 'Enter', text: 'keys.send' }, { keys: 'Shift Enter', text: 'keys.line' }, { keys: '↑', text: 'keys.edit' }, { keys: 'Ctrl B', text: 'fmt.bold' }, { keys: 'Ctrl I', text: 'fmt.italic' }, { keys: 'Ctrl U', text: 'fmt.underline' },
  ] },
  { name: 'keys.voice', keys: [{ keys: 'Ctrl Shift M', text: 'keys.mute' }, { keys: 'Ctrl Shift D', text: 'keys.deafen' }] },
  { name: 'keys.app', keys: [{ keys: 'Ctrl ,', text: 'set.title' }, { keys: 'Ctrl Shift L', text: 'lock.now' }, { keys: 'Ctrl Shift N', text: 'space.create' }, { keys: 'Ctrl /', text: 'set.keys' }] },
];
