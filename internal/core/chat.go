package core

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// Draft is what the interface sends when someone presses Enter.
type Draft struct {
	Text   string `json:"text"`
	Reply  string `json:"reply,omitempty"`
	Kind   string `json:"kind,omitempty"` // "", me, roll
	Files  []File `json:"files,omitempty"`
	Poll   *Poll  `json:"poll,omitempty"`
	NoPing bool   `json:"noping,omitempty"`
	Dur    int64  `json:"dur,omitempty"`

	Title    string    `json:"title,omitempty"` // of a new post in a forum
	Previews []Preview `json:"previews,omitempty"`
	bot      string
}

// chat finds a room: a channel, or a thread of it.
func (e *Engine) chat(space, room string) (*Space, *Channel, error) {
	s, err := e.space(space)
	if err != nil {
		return nil, nil, err
	}
	if s.st.Members[e.me] == nil {
		return nil, nil, errNoPerm
	}
	ch, _ := splitRoom(room)
	c := s.st.Channels[ch]
	if c == nil || c.Type == ChCategory {
		return nil, nil, errors.New("no_channel")
	}
	return s, c, nil
}

func (e *Engine) Send(space, room string, d Draft) (*Message, error) {
	d.Text = strings.TrimRight(strings.TrimLeft(d.Text, "\n"), " \n\t")
	if d.Text == "" && len(d.Files) == 0 && d.Poll == nil && d.Kind != "call" {
		return nil, errEmpty
	}
	if len([]rune(d.Text)) > maxText {
		return nil, errors.New("too_long")
	}
	switch d.Kind {
	case "", "me", "roll", "call", AssetSticker:
	default:
		d.Kind = ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sendLocked(space, room, d)
}

func (e *Engine) sendLocked(space, room string, d Draft) (*Message, error) {
	s, c, err := e.chat(space, room)
	if err != nil {
		return nil, err
	}
	ch, thread := splitRoom(room)
	now := s.stamp(time.Now().UnixMilli())
	need := PView | PSend
	if len(d.Files) > 0 {
		need |= PAttach
	}
	if !s.st.can(e.me, c, now, need) {
		return nil, errNoPerm
	}
	mod := s.st.can(e.me, c, now, PManageMessages)
	if c.Slow > 0 && !mod {
		if last := s.st.lastBy[room+"|"+e.me]; last > 0 && now-last < int64(c.Slow)*1000 {
			return nil, errors.New("slow_down")
		}
	}
	if thread != "" {
		root, t := s.st.msgs[thread], s.st.Threads[thread]
		if root == nil && t == nil || root != nil && (root.ev.Type != "msg" || root.Thread != "") || s.Kind != KindCommunity {
			return nil, errors.New("no_message")
		}
		if t != nil && t.Closed && !mod {
			return nil, errors.New("thread_closed")
		}
	} else if c.Type == ChForum && clip(oneLine(d.Title), maxTitle) == "" {
		return nil, errors.New("no_title")
	}
	b := &bMsg{Ch: ch, Kind: d.Kind, Text: d.Text, Reply: d.Reply, Files: d.Files, Poll: d.Poll, Dur: d.Dur,
		Thread: thread, Previews: okPreviews(d.Previews, d.Text), Bot: d.bot}
	if c.Type == ChForum && thread == "" {
		b.Title = clip(oneLine(d.Title), maxTitle)
	}
	if rule := s.st.filter(e.me, c, now, b); rule != "" {
		return nil, errors.New("mod_" + rule)
	}
	if d.NoPing {
		no := false
		b.Ping = &no
	}
	if s.st.private(c) {
		enc, err := s.sealChannel(ch, c.kid, b)
		if err != nil {
			e.askKeys(s)
			return nil, err
		}
		b = &bMsg{Ch: ch, Kid: c.kid, Enc: enc}
	}
	ev, err := e.act(s, "msg", b)
	if err != nil {
		return nil, err
	}
	m := s.st.msgs[ev.ID]
	if m == nil {
		return nil, errNoPerm
	}
	if d.bot == "" {
		e.readUpTo(s, room, m)
	}
	if len(d.Files) > 0 {
		e.keepElsewhere(s, d.Files)
	}
	if e.people.requests[s.ID] { // answering a stranger accepts the conversation
		delete(e.people.requests, s.ID)
		e.peopleSoon()
	}
	if en := e.entries[s.ID]; en.Hidden {
		en.Hidden = false
		e.saveSoon()
	}
	if s.Kind != KindCommunity {
		e.touch(s.ID)
	}
	return m, nil
}

func (e *Engine) message(space, id string) (*Space, *Message, error) {
	s, err := e.space(space)
	if err != nil {
		return nil, nil, err
	}
	m := s.st.msgs[id]
	if m == nil {
		return nil, nil, errors.New("no_message")
	}
	return s, m, nil
}

func (e *Engine) Edit(space, id, text string) error {
	text = strings.TrimSpace(text)
	if len([]rune(text)) > maxText {
		return errors.New("too_long")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s, m, err := e.message(space, id)
	if err != nil {
		return err
	}
	if m.From != e.me || m.ev.Type != "msg" {
		return errNoPerm
	}
	if text == "" && len(m.Files) == 0 {
		return errEmpty
	}
	if text == m.Text {
		return nil
	}
	return e.edit(s, m, text, false)
}

func (e *Engine) edit(s *Space, m *Message, text string, bare bool) error {
	c := s.st.Channels[m.Ch]
	if a := s.st.Auto; a != nil && !s.st.can(e.me, c, time.Now().UnixMilli(), PManageMessages) {
		if rule := a.reads(text); rule != "" {
			return errors.New("mod_" + rule)
		}
	}
	b := &bEdit{ID: m.ID, Text: text, Bare: bare}
	if c != nil && s.st.private(c) {
		enc, err := s.sealChannel(m.Ch, c.kid, &bMsg{Text: text, Bare: bare})
		if err != nil {
			return err
		}
		b = &bEdit{ID: m.ID, Kid: c.kid, Enc: enc}
	}
	_, err := e.act(s, "edit", b)
	return err
}

// DropPreviews takes away the pictures of the links of a message of ours.
func (e *Engine) DropPreviews(space, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, m, err := e.message(space, id)
	if err != nil {
		return err
	}
	if m.From != e.me || m.ev.Type != "msg" {
		return errNoPerm
	}
	return e.edit(s, m, m.Text, true)
}

func (e *Engine) Delete(space string, ids []string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.space(space)
	if err != nil {
		return err
	}
	var ok []string
	for _, id := range ids {
		m := s.st.msgs[id]
		if m == nil {
			continue
		}
		if m.From == e.me || s.Kind == KindCommunity && s.st.can(e.me, s.st.Channels[m.Ch], time.Now().UnixMilli(), PManageMessages) {
			ok = append(ok, id)
		}
	}
	if len(ok) == 0 {
		return errNoPerm
	}
	for len(ok) > 0 {
		n := min(len(ok), 200)
		if _, err := e.act(s, "del", &bDel{IDs: ok[:n]}); err != nil {
			return err
		}
		ok = ok[n:]
	}
	return nil
}

func (e *Engine) React(space, id, emoji string, on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, m, err := e.message(space, id)
	if err != nil {
		return err
	}
	if !s.st.can(e.me, s.st.Channels[m.Ch], time.Now().UnixMilli(), PView|PReact) {
		return errNoPerm
	}
	_, err = e.act(s, "react", &bReact{ID: id, Emoji: emoji, On: on})
	return err
}

func (e *Engine) Pin(space, id string, on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, m, err := e.message(space, id)
	if err != nil {
		return err
	}
	c, now := s.st.Channels[m.Ch], time.Now().UnixMilli()
	if !s.st.can(e.me, c, now, PPin) && !s.st.can(e.me, c, now, PManageMessages) {
		return errNoPerm
	}
	_, err = e.act(s, "pin", &bPin{ID: id, On: on})
	return err
}

func (e *Engine) Typing(space, ch string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, _, err := e.chat(space, ch)
	if err != nil || e.people.status == "invisible" || !e.once("typ|"+space+ch, 5*time.Second) {
		return
	}
	b := map[string]string{"ch": ch}
	if s.Kind == KindDM {
		if e.around(s.Peer) {
			e.send(s.Peer, "typ", b)
		}
	} else {
		e.floodSigned(s, "typ", b)
	}
}

func (e *Engine) onTyping(user, space string, body json.RawMessage) {
	var b struct {
		Ch string `json:"ch"`
	}
	if json.Unmarshal(body, &b) != nil {
		return
	}
	if space == "" {
		space, b.Ch = dmSpaceID(e.me, user), dmChannel
	}
	s := e.spaces[space]
	if s == nil || len(b.Ch) > 64 {
		return
	}
	ch, _ := splitRoom(b.Ch)
	if c := s.st.Channels[ch]; c == nil || !s.st.can(user, c, time.Now().UnixMilli(), PSend) {
		return
	}
	e.emit("typing", map[string]string{"space": space, "ch": b.Ch, "user": user})
}

// ---------------------------------------------------------------------------
// Reading
// ---------------------------------------------------------------------------

type Page struct {
	Msgs   []*MessageView `json:"msgs"`
	Older  bool           `json:"older"`
	Newer  bool           `json:"newer"`
	ReadAt int64          `json:"readAt"`
	ReadID string         `json:"readId,omitempty"`
}

type MessageView struct {
	*Message
	Seq  uint64 `json:"seq,omitempty"` // of our own messages, to show whether anyone has them
	Ping bool   `json:"ping,omitempty"`
	Have []bool `json:"have,omitempty"` // which of its files are on this device

	Side *ThreadView `json:"thread,omitempty"` // the thread that hangs from it
}

func (e *Engine) view(s *Space, m *Message) *MessageView {
	v := &MessageView{Message: m, Ping: m.From != e.me && e.mentionsMe(s, m)}
	if m.From == e.me && m.ev.Device == s.device {
		v.Seq = m.ev.Seq
	}
	for _, f := range m.Files {
		v.Have = append(v.Have, e.HasFile(f.ID))
	}
	if t := s.st.Threads[m.ID]; t != nil && m.Thread == "" {
		v.Side = e.threadView(s, t)
	}
	return v
}

// Messages returns a page of a room: the latest, or around, before or after a message.
func (e *Engine) Messages(space, ch, dir, id string, limit int) (*Page, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, c, err := e.chat(space, ch)
	if err != nil {
		return nil, err
	}
	if !s.st.can(e.me, c, 0, PView) {
		return nil, errNoPerm
	}
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	list := s.st.lists[ch]
	from, to := max(0, len(list)-limit), len(list)
	if id != "" {
		at := len(list)
		if m := s.st.msgs[id]; m != nil {
			at = sort.Search(len(list), func(i int) bool { return !list[i].less(m) })
		} else if dir == "around" {
			return nil, errors.New("no_message")
		}
		switch dir {
		case "before":
			from, to = max(0, at-limit), at
		case "after":
			from, to = min(len(list), at+1), min(len(list), at+1+limit)
		case "around":
			from, to = max(0, at-limit/2), min(len(list), at+limit/2)
		}
	}
	p := &Page{Msgs: make([]*MessageView, 0, to-from), Older: from > 0, Newer: to < len(list)}
	for _, m := range list[from:to] {
		p.Msgs = append(p.Msgs, e.view(s, m))
	}
	r := e.reads[space+"|"+ch]
	p.ReadAt, p.ReadID = r.At, r.ID
	return p, nil
}

func (e *Engine) MessageByID(space, id string) (*MessageView, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, m, err := e.message(space, id)
	if err != nil {
		return nil, err
	}
	if c := s.st.Channels[m.Ch]; !s.st.can(e.me, c, 0, PView) {
		return nil, errNoPerm
	}
	return e.view(s, m), nil
}

func (e *Engine) Pins(space, ch string) []*MessageView {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []*MessageView{}
	s, c, err := e.chat(space, ch)
	if err != nil || !s.st.can(e.me, c, 0, PView) {
		return out
	}
	list := s.st.lists[ch]
	for i := len(list) - 1; i >= 0 && len(out) < 100; i-- {
		if list[i].Pinned {
			out = append(out, e.view(s, list[i]))
		}
	}
	return out
}

func (e *Engine) readUpTo(s *Space, ch string, m *Message) {
	key := s.ID + "|" + ch
	r := e.reads[key]
	if m.At > r.At || m.At == r.At && m.ID > r.ID {
		e.reads[key] = mark{m.At, m.ID}
		e.saveSoon()
	}
	e.unreadChanged(s, ch)
}

// MarkRead marks a channel as read up to its last message, or a whole space when ch is empty.
func (e *Engine) MarkRead(space, ch string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.spaces[space]
	if s == nil {
		return
	}
	for room, list := range s.st.lists {
		if ch != "" && room != ch || len(list) == 0 {
			continue
		}
		if _, thread := splitRoom(room); thread != "" && ch == "" && !e.follows(s, s.st.Threads[thread]) {
			continue
		}
		e.readUpTo(s, room, list[len(list)-1])
	}
}

// ReadNotice acknowledges only what was visible in the notification, even if newer messages arrived.
func (e *Engine) ReadNotice(space, room, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, c, err := e.chat(space, room)
	if err != nil {
		return err
	}
	m := s.st.msgs[id]
	if m == nil || m.room() != room || !s.st.can(e.me, c, 0, PView) {
		return errNoPerm
	}
	e.readUpTo(s, room, m)
	return nil
}

// MarkUnread puts the mark right before a message.
func (e *Engine) MarkUnread(space, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, m, err := e.message(space, id)
	if err != nil {
		return err
	}
	list := s.st.lists[m.room()]
	i := sort.Search(len(list), func(i int) bool { return !list[i].less(m) })
	r := mark{At: m.At - 1}
	if i > 0 {
		r = mark{list[i-1].At, list[i-1].ID}
	}
	e.reads[space+"|"+m.room()] = r
	e.saveSoon()
	e.unreadChanged(s, m.room())
	return nil
}

type Unread struct {
	Space string `json:"space"`
	Ch    string `json:"ch"`
	N     int    `json:"n"`
	Pings int    `json:"pings"`
	Last  int64  `json:"last"`
}

func (e *Engine) unread(s *Space, ch string) Unread {
	out := Unread{Space: s.ID, Ch: ch}
	list := s.st.lists[ch]
	if len(list) > 0 {
		out.Last = list[len(list)-1].At
	}
	r := e.reads[s.ID+"|"+ch]
	if r.At == 0 && strings.Contains(ch, "/") { // a thread never opened: what was said before us does not count
		if m := s.st.Members[e.me]; m != nil {
			r.At = m.Joined
		}
	}
	for i := len(list) - 1; i >= 0 && out.N < 500; i-- {
		m := list[i]
		if m.At < r.At || m.At == r.At && m.ID <= r.ID {
			break
		}
		if m.From == e.me || isNotice(m.Kind) {
			continue
		}
		out.N++
		if s.Kind != KindCommunity || e.mentionsMe(s, m) {
			out.Pings++
		}
	}
	return out
}

func isNotice(kind string) bool {
	switch kind {
	case "join", "leave", "add", "kick", "ban", "pin", "plan":
		return true
	}
	return false
}

func (e *Engine) unreadChanged(s *Space, room string) {
	ch, thread := splitRoom(room)
	c := s.st.Channels[ch]
	if c == nil || !s.st.can(e.me, c, 0, PView) {
		return
	}
	if thread == "" {
		e.emit("unread", e.unread(s, ch))
	} else if t := s.st.Threads[thread]; t != nil {
		e.emit("thread", map[string]any{"space": s.ID, "thread": e.threadView(s, t)})
	}
}

func (e *Engine) mentionsMe(s *Space, m *Message) bool {
	if m.Reply != "" && !m.NoPing {
		if o := s.st.msgs[m.Reply]; o != nil && o.From == e.me {
			return true
		}
	}
	if !strings.Contains(m.Text, "@") {
		return false
	}
	if strings.Contains(m.Text, "<@"+e.me+">") {
		return true
	}
	me := s.st.Members[e.me]
	if me == nil {
		return false
	}
	for _, id := range me.Roles {
		if r := s.st.Roles[id]; r != nil && strings.Contains(m.Text, "<@&"+id+">") && (r.Mention || s.st.base(m.From)&PMentionAll != 0) {
			return true
		}
	}
	if strings.Contains(m.Text, "@everyone") || strings.Contains(m.Text, "@here") {
		return s.Kind != KindDM && s.st.can(m.From, s.st.Channels[m.Ch], 0, PMentionAll)
	}
	return false
}

// ---------------------------------------------------------------------------
// Telling the interface
// ---------------------------------------------------------------------------

type msgEvent struct {
	Space string       `json:"space"`
	Ch    string       `json:"ch"`
	Msg   *MessageView `json:"msg"`
	New   bool         `json:"new,omitempty"`
}

type Notice struct {
	Space string       `json:"space"`
	Ch    string       `json:"ch"`
	Msg   *MessageView `json:"msg"`
	Ping  bool         `json:"ping"`
	Title string       `json:"-"` // native notifications can arrive while the web view is suspended
}

func (e *Engine) changed(s *Space, evs []*Event, replayed, mine bool) {
	if s.Kind != KindDM && e.outside(s, evs) {
		return
	}
	bulk := replayed || len(evs) > 80
	if bulk {
		e.emit("reload", s.ID)
		e.touch(s.ID)
		e.voiceCheck(s)
	}
	now := time.Now().UnixMilli()
	unread := map[string]bool{}
	show := func(id string, isNew bool) {
		m := s.st.msgs[id]
		if m == nil || !s.st.can(e.me, s.st.Channels[m.Ch], 0, PView) {
			return
		}
		if isNew {
			unread[m.room()] = true
		}
		if !bulk {
			e.emit("msg", msgEvent{s.ID, m.room(), e.view(s, m), isNew})
		}
	}
	threads := map[string]bool{}
	for _, ev := range evs {
		if b, ok := ev.val.(*bMeta); ok && b.Nodes != nil {
			for _, n := range s.st.Meta.Nodes { // from now on it keeps what we write
				if l := e.node.LinkTo(n.User); l != nil {
					e.syncTopic(s, l)
				}
			}
			e.node.poke()
		}
		switch ev.Type {
		case "msg":
			show(ev.ID, true)
			m := s.st.msgs[ev.ID]
			if m != nil && m.Thread != "" {
				threads[m.Thread] = true
			}
			if m == nil {
				continue
			}
			if m.From == e.me {
				if m.Bot == "" {
					e.hearBots(s, m)
				}
				continue
			}
			if en := e.entries[s.ID]; en != nil && en.Hidden {
				en.Hidden = false
				e.touch(s.ID)
				e.saveSoon()
			}
			if s.Kind != KindCommunity {
				e.touch(s.ID)
			}
			if now-m.At < 3*60*1000 && s.st.can(e.me, s.st.Channels[m.Ch], 0, PView) {
				e.notify(s, m)
			}
			delete(e.typing, s.ID+m.Ch+m.From)
			e.hearBots(s, m)
		case "edit":
			if b, _ := ev.val.(*bEdit); b != nil {
				show(b.ID, false)
			}
		case "react":
			if b, _ := ev.val.(*bReact); b != nil {
				show(b.ID, false)
			}
		case "pin":
			if b, _ := ev.val.(*bPin); b != nil {
				show(b.ID, false)
				show(ev.ID, true)
			}
		case "del":
			if b, _ := ev.val.(*bDel); b != nil && !bulk {
				e.emit("msg.del", map[string]any{"space": s.ID, "ids": b.IDs})
			}
			for room := range s.st.cleared {
				unread[room] = true
				if _, thread := splitRoom(room); thread != "" {
					threads[thread] = true
				}
			}
		case "thread":
			if b, _ := ev.val.(*bThread); b != nil {
				threads[b.ID] = true
				unread[roomName(b.Ch, b.ID)] = true
			}
		case "join":
			e.touch(s.ID)
			show(ev.ID, true)
			if !bulk && now-ev.when() < 3*60*1000 && s.st.Members[ev.Author] != nil {
				e.hearJoin(s, ev.Author)
			}
		default:
			e.touch(s.ID)
			show(ev.ID, true)
			if !bulk {
				e.voiceCheck(s)
			}
		}
	}
	clear(s.st.cleared)
	for id := range threads {
		show(id, false) // the line under the first message
	}
	if !bulk {
		for ch := range unread {
			e.unreadChanged(s, ch)
		}
	}
}

// outside notices that we were removed or that the community was closed.
func (e *Engine) outside(s *Space, evs []*Event) bool {
	en := e.entries[s.ID]
	if en == nil || en.Joining != nil || en.Fresh {
		return false
	}
	if s.st.Closed {
		if en.Closed == 0 {
			en.Closed = time.Now().UnixMilli() // kept for a while so late members learn about it
			if i := indexOf(e.rail, s.ID); i >= 0 {
				e.rail = append(e.rail[:i:i], e.rail[i+1:]...)
			}
			if e.voice.space == s.ID {
				e.leaveVoiceLocked()
			}
			e.save()
			e.emit("removed", map[string]string{"space": s.ID, "name": s.st.Meta.Name, "by": s.st.Owner, "kind": "close"})
			e.touch(s.ID)
		}
		return true
	}
	if s.st.Members[e.me] != nil {
		return false
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if b, ok := evs[i].val.(*bUser); ok && b.User == e.me && (evs[i].Type == "kick" || evs[i].Type == "ban") {
			name, kind, by := s.st.Meta.Name, evs[i].Type, evs[i].Author
			e.forget(s.ID)
			e.emit("removed", map[string]string{"space": s.ID, "name": name, "by": by, "kind": kind, "reason": clip(b.Reason, 300)})
			return true
		}
	}
	return false
}

func (e *Engine) level(s *Space, ch string) string {
	en := e.entries[s.ID]
	if en == nil {
		return "all"
	}
	if en.Mute < 0 || en.Mute > time.Now().UnixMilli() {
		return "none"
	}
	if v := en.ChMute[ch]; v != "" {
		return v
	}
	if parent, thread := splitRoom(ch); thread != "" {
		if e.level(s, parent) == "none" {
			return "none"
		}
		if e.follows(s, s.st.Threads[thread]) {
			return "all"
		}
		return "mentions"
	}
	if en.Notify != "" {
		return en.Notify
	}
	if s.Kind == KindCommunity {
		return "mentions"
	}
	return "all"
}

func (e *Engine) notify(s *Space, m *Message) {
	if e.people.requests[s.ID] {
		return // strangers wait quietly in the requests list
	}
	ping := s.Kind != KindCommunity || e.mentionsMe(s, m)
	switch e.level(s, m.room()) {
	case "none":
		return
	case "mentions":
		if !ping {
			return
		}
	}
	if e.people.status == "dnd" {
		return
	}
	title := e.callerName(s, m.From)
	if m.Bot != "" {
		title = m.BotName
	}
	if s.Kind == KindCommunity {
		title += " · #" + s.st.Channels[m.Ch].Name + " (" + s.st.Meta.Name + ")"
	}
	e.emit("notify", Notice{s.ID, m.room(), e.view(s, m), ping, title})
}

// SetNotify changes what a space or one of its channels notifies. mute is minutes, -1 for ever.
func (e *Engine) SetNotify(space, ch, level string, mute int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en := e.entries[space]
	if en == nil {
		return errNoSpace
	}
	if ch != "" {
		if en.ChMute == nil {
			en.ChMute = map[string]string{}
		}
		if level == "" {
			delete(en.ChMute, ch)
		} else {
			en.ChMute[ch] = level
		}
	} else {
		if level != "keep" {
			en.Notify = level
		}
		switch {
		case mute < 0:
			en.Mute = -1
		case mute == 0:
			en.Mute = 0
		default:
			en.Mute = time.Now().Add(time.Duration(mute) * time.Minute).UnixMilli()
		}
	}
	e.save()
	e.touch(space)
	return nil
}

func (e *Engine) touchSync(s *Space) {
	n := 0
	for _, l := range s.logs {
		n += len(l)
	}
	e.emit("syncing", map[string]any{"space": s.ID, "events": n})
}

// ---------------------------------------------------------------------------
// Search
// ---------------------------------------------------------------------------

type Query struct {
	Space  string `json:"space"`
	Ch     string `json:"ch"`
	Text   string `json:"text"`
	From   string `json:"from"`
	Has    string `json:"has"` // file, image, link, audio, poll
	Pinned bool   `json:"pinned"`
	Pings  bool   `json:"pings"`
	Before int64  `json:"before"`
	After  int64  `json:"after"`
	Skip   int    `json:"skip"`
	Limit  int    `json:"limit"`
}

type Hit struct {
	Space string       `json:"space"`
	Msg   *MessageView `json:"msg"`
}

type Results struct {
	Hits  []Hit `json:"hits"`
	Total int   `json:"total"`
}

func (q *Query) match(e *Engine, s *Space, m *Message, words []string) bool {
	if isNotice(m.Kind) || q.From != "" && m.From != q.From || q.Pinned && !m.Pinned ||
		q.Before > 0 && m.At >= q.Before || q.After > 0 && m.At < q.After {
		return false
	}
	switch q.Has {
	case "file":
		if len(m.Files) == 0 {
			return false
		}
	case "image", "audio", "video":
		ok := false
		for _, f := range m.Files {
			ok = ok || strings.HasPrefix(f.Mime, q.Has+"/")
		}
		if !ok {
			return false
		}
	case "link":
		if !strings.Contains(m.Text, "://") {
			return false
		}
	case "poll":
		if m.Poll == nil {
			return false
		}
	}
	if q.Pings && !e.mentionsMe(s, m) {
		return false
	}
	if len(words) > 0 {
		text := fold(m.Text + " " + m.Title)
		for _, f := range m.Files {
			text += " " + fold(f.Name)
		}
		if m.Poll != nil {
			text += " " + fold(m.Poll.Q+" "+strings.Join(m.Poll.Opts, " "))
		}
		for _, w := range words {
			if !strings.Contains(text, w) {
				return false
			}
		}
	}
	return true
}

var unaccent = strings.NewReplacer("á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n", "à", "a", "è", "e", "ì", "i",
	"ò", "o", "ù", "u", "â", "a", "ê", "e", "î", "i", "ô", "o", "û", "u", "ä", "a", "ë", "e", "ï", "i", "ö", "o", "ç", "c", "ã", "a", "õ", "o", "ё", "е")

func fold(s string) string { return unaccent.Replace(strings.ToLower(s)) }

// Search looks through everything on this device. Nothing leaves it.
func (e *Engine) Search(q Query) Results {
	if q.Limit <= 0 || q.Limit > 100 {
		q.Limit = 25
	}
	words := strings.Fields(fold(q.Text))
	e.mu.Lock()
	defer e.mu.Unlock()
	var all []Hit
	for id, s := range e.spaces {
		if q.Space != "" && id != q.Space || s.st.Closed {
			continue
		}
		for room, list := range s.st.lists {
			ch, _ := splitRoom(room)
			c := s.st.Channels[ch]
			if q.Ch != "" && ch != q.Ch && room != q.Ch || c == nil || !s.st.can(e.me, c, 0, PView) {
				continue
			}
			for _, m := range list {
				if q.match(e, s, m, words) {
					all = append(all, Hit{id, &MessageView{Message: m}})
				}
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[j].Msg.less(all[i].Msg.Message) })
	out := Results{Total: len(all), Hits: []Hit{}}
	if q.Skip < len(all) {
		out.Hits = all[q.Skip:min(len(all), q.Skip+q.Limit)]
	}
	for i, h := range out.Hits {
		out.Hits[i].Msg = e.view(e.spaces[h.Space], h.Msg.Message)
	}
	return out
}
