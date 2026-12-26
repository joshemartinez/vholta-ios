import { api } from '../api';
import { roomOfMsg } from '../store';
import type { Msg } from '../types';

/** After "mark as unread" the open channel must not mark itself as read again until we leave it. */
class Reader {
  private held = '';
  hold(space: string, m: Msg): void { this.held = space + '/' + roomOfMsg(m); }
  release(room: string): void { if (this.held === room) this.held = ''; }
  read(space: string, ch: string): void {
    if (this.held !== space + '/' + ch) void api.markRead(space, ch);
  }
}
export const reader = new Reader();
