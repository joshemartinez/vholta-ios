package core

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"time"
)

// ThreadView is a thread, or a post of a forum, as lists and messages show it.
type ThreadView struct {
	ID     string   `json:"id"`
	Ch     string   `json:"ch"`
	Name   string   `json:"name,omitempty"` // empty when its first message was deleted
	By     string   `json:"by,omitempty"`
	At     int64    `json:"at,omitempty"`
	N      int      `json:"n"`
	Last   int64    `json:"last,omitempty"`
	Closed bool     `json:"closed,omitempty"`
	Follow bool     `json:"follow,omitempty"`
	Unread int      `json:"unread,omitempty"`
	Pings  int      `json:"pings,omitempty"`
	Notify string   `json:"notify,omitempty"`
	Who    []string `json:"who,omitempty"` // the last people who wrote

	Root *MessageView `json:"root,omitempty"` // only in lists
}

// follows tells whether a thread is ours: we started it, wrote in it or asked to follow it.
func (e *Engine) follows(s *Space, t *Thread) bool {
	if t == nil {
		return false
	}
	if en := e.entries[s.ID]; en != nil {
		switch en.ChMute[roomName(t.Ch, t.ID)] {
		case "all", "mentions":
			return true
		case "none":
			return false
		}
	}
	if t.who[e.me] > 0 {
		return true
	}
	root := s.st.msgs[t.ID]
	return root != nil && root.From == e.me && (t.n > 0 || s.st.forum(t.Ch))
}

func (e *Engine) threadView(s *Space, t *Thread) *ThreadView {
	room := roomName(t.Ch, t.ID)
	v := &ThreadView{ID: t.ID, Ch: t.Ch, Name: t.Name, N: t.n, Last: t.last, Closed: t.Closed, Follow: e.follows(s, t)}
	if root := s.st.msgs[t.ID]; root != nil {
		v.By, v.At = root.From, root.At
		if v.Name == "" {
			v.Name = root.Title
		}
		if v.Name == "" {
			v.Name = clip(oneLine(root.Text), 80)
		}
		if v.Name == "" && len(root.Files) > 0 {
			v.Name = root.Files[0].Name
		}
		if v.Name == "" && root.Poll != nil {
			v.Name = clip(oneLine(root.Poll.Q), 80)
		}
	}
	u := e.unread(s, room)
	v.Unread, v.Pings = u.N, u.Pings
	if en := e.entries[s.ID]; en != nil {
		v.Notify = en.ChMute[room]
	}
	if v.Pings > 0 && v.Notify != "none" { // someone called us there
		v.Follow = true
	}
	list := s.st.lists[room]
	for i := len(list) - 1; i >= 0 && len(v.Who) < 3 && i > len(list)-30; i-- {
		if from := list[i].From; indexOf(v.Who, from) < 0 && !isNotice(list[i].Kind) {
			v.Who = append(v.Who, from)
		}
	}
	return v
}

// threadsShown are the ones that go under their channel in the sidebar.
func (e *Engine) threadsShown(s *Space) map[string][]*ThreadView {
	out := map[string][]*ThreadView{}
	week := time.Now().Add(-7 * 24 * time.Hour).UnixMilli()
	for _, t := range s.st.Threads {
		if t.Closed || t.n == 0 && !s.st.forum(t.Ch) {
			continue
		}
		c := s.st.Channels[t.Ch]
		if c == nil || !s.st.can(e.me, c, 0, PView) {
			continue
		}
		v := e.threadView(s, t)
		if v.Follow && (max(v.Last, v.At) > week || v.Unread > 0) {
			out[t.Ch] = append(out[t.Ch], v)
		}
	}
	for ch, list := range out {
		sort.Slice(list, func(i, j int) bool { return max(list[i].Last, list[i].At) > max(list[j].Last, list[j].At) })
		out[ch] = list[:min(len(list), 12)]
	}
	return out
}

type ThreadQuery struct {
	Text   string `json:"text"`
	Sort   string `json:"sort"`   // "" by last message, "new" by date, "busy" by number of messages
	Closed bool   `json:"closed"` // the closed ones instead of the open ones
	Skip   int    `json:"skip"`
}

type ThreadPage struct {
	List  []*ThreadView `json:"list"`
	Total int           `json:"total"`
}

// Threads lists the threads of a channel, or the posts of a forum.
func (e *Engine) Threads(space, ch string, q ThreadQuery) (*ThreadPage, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, c, err := e.chat(space, ch)
	if err != nil {
		return nil, err
	}
	if !s.st.can(e.me, c, 0, PView) {
		return nil, errNoPerm
	}
	words := strings.Fields(fold(q.Text))
	out := &ThreadPage{List: []*ThreadView{}}
	type item struct {
		t  *Thread
		at int64
		up bool
	}
	var all []item
	for _, t := range s.st.Threads {
		if t.Ch != ch || t.Closed != q.Closed {
			continue
		}
		root := s.st.msgs[t.ID]
		if len(words) > 0 {
			text := t.Name
			if root != nil {
				text += " " + root.Title + " " + root.Text
			}
			text = fold(text)
			ok := true
			for _, w := range words {
				ok = ok && strings.Contains(text, w)
			}
			if !ok {
				continue
			}
		}
		it := item{t: t, at: t.last}
		if root != nil {
			it.up = root.Pinned
			if q.Sort == "new" || it.at == 0 {
				it.at = root.At
			}
		}
		all = append(all, it)
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.up != b.up {
			return a.up
		}
		if q.Sort == "busy" && a.t.n != b.t.n {
			return a.t.n > b.t.n
		}
		if a.at != b.at {
			return a.at > b.at
		}
		return a.t.ID < b.t.ID
	})
	out.Total = len(all)
	for i := max(0, q.Skip); i < len(all) && len(out.List) < 40; i++ {
		v := e.threadView(s, all[i].t)
		if root := s.st.msgs[v.ID]; root != nil {
			v.Root = e.view(s, root)
			v.Root.Side = nil
		}
		out.List = append(out.List, v)
	}
	return out, nil
}

// Thread gives one, also when nobody answered yet.
func (e *Engine) Thread(space, room string) (*ThreadView, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, c, err := e.chat(space, room)
	if err != nil {
		return nil, err
	}
	if !s.st.can(e.me, c, 0, PView) {
		return nil, errNoPerm
	}
	_, id := splitRoom(room)
	t, root := s.st.Threads[id], s.st.msgs[id]
	if t == nil && root == nil || root != nil && root.Ch != c.ID {
		return nil, errors.New("no_message")
	}
	if t == nil {
		t = &Thread{ID: id, Ch: c.ID}
	}
	v := e.threadView(s, t)
	if root != nil {
		v.Root = e.view(s, root)
		v.Root.Side = nil
	}
	return v, nil
}

// SetThread gives a thread a name, closes it or opens it again.
func (e *Engine) SetThread(space, room string, name *string, closed *bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, c, err := e.chat(space, room)
	if err != nil {
		return err
	}
	ch, id := splitRoom(room)
	b := &bThread{Ch: ch, ID: id, Closed: closed}
	if name != nil {
		n := clip(oneLine(*name), maxTitle)
		if a := s.st.Auto; a != nil && !s.st.can(e.me, c, time.Now().UnixMilli(), PManageMessages) {
			if rule := a.reads(n); rule != "" {
				return errors.New("mod_" + rule)
			}
		}
		if s.st.private(c) {
			if b.Enc, err = s.sealChannel(ch, c.kid, &bMsg{Title: n}); err != nil {
				return err
			}
			b.Kid = c.kid
		} else {
			b.Name = &n
		}
	}
	if !s.st.mayThread(e.me, c, id, time.Now().UnixMilli()) {
		return errNoPerm
	}
	_, err = e.act(s, "thread", b)
	return err
}

func (st *State) mayThread(who string, c *Channel, id string, at int64) bool {
	if st.can(who, c, at, PView|PManageMessages) {
		return true
	}
	root := st.msgs[id]
	return root != nil && root.From == who && st.can(who, c, at, PView|PSend)
}

// DeleteThread erases a whole thread for whoever may delete the messages of others. Its author can
// only take away what is theirs.
func (e *Engine) DeleteThread(space, room string) error {
	e.mu.Lock()
	s, c, err := e.chat(space, room)
	if err != nil {
		e.mu.Unlock()
		return err
	}
	_, id := splitRoom(room)
	mod := s.st.can(e.me, c, time.Now().UnixMilli(), PManageMessages)
	var ids []string
	if root := s.st.msgs[id]; root != nil && (mod || root.From == e.me) {
		ids = append(ids, id)
	}
	for _, m := range s.st.lists[room] {
		if m.ev.Type == "msg" && (mod || m.From == e.me) {
			ids = append(ids, m.ID)
		}
	}
	e.mu.Unlock()
	if id == "" || len(ids) == 0 {
		return errNoPerm
	}
	return e.Delete(space, ids)
}

// ---------------------------------------------------------------------------
// Stickers, GIFs and sounds
// ---------------------------------------------------------------------------

// PutAsset adds a sticker, a GIF or a sound whose file is already here.
func (e *Engine) PutAsset(space string, a Asset) (string, error) {
	room, ok := assetRoom[a.Kind]
	if !ok {
		return "", errBadEvent
	}
	if a.File.Size > room.size {
		return "", errors.New("file_too_large")
	}
	a.File.Thumb, a.File.Wave, a.File.Voice, a.File.Spoil = "", "", false, false
	if !okFile(&a.File, room.size, room.mime) {
		return "", errors.New("bad_file")
	}
	a.ID, a.Name = randID(9), clip(oneLine(a.Name), 32)
	if a.Name == "" {
		return "", errors.New("bad_name")
	}
	err := e.with(space, PManageEmoji, func(s *Space) error {
		if _, err := e.act(s, "asset.put", &a); err != nil {
			return err
		}
		if s.st.Assets[a.ID] == nil {
			return errors.New("too_many")
		}
		e.keepElsewhere(s, []File{a.File})
		return nil
	})
	return a.ID, err
}

func (e *Engine) DeleteAsset(space, id string) error {
	return e.with(space, 0, func(s *Space) error {
		_, err := e.act(s, "asset.del", &bID{ID: id})
		return err
	})
}

func (e *Engine) Asset(space, id string) (File, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.spaces[space]; s != nil {
		if a := s.st.Assets[id]; a != nil {
			return a.File, nil
		}
	}
	return File{}, errors.New("no_file")
}

// ---------------------------------------------------------------------------
// Filters, events and bots
// ---------------------------------------------------------------------------

func (e *Engine) SetAutomod(space string, a Automod) error {
	return e.with(space, PManageSpace, func(s *Space) error {
		_, err := e.act(s, "automod", &a)
		return err
	})
}

func (e *Engine) PutPlan(space string, p Plan) (string, error) {
	p.Going, p.By = nil, ""
	if strings.TrimSpace(p.Title) == "" {
		return "", errEmpty
	}
	if p.ID == "" {
		p.ID = randID(9)
		if p.At < time.Now().Add(-time.Minute).UnixMilli() {
			return "", errors.New("past_date")
		}
	}
	err := e.with(space, 0, func(s *Space) error {
		old := s.st.Plans[p.ID]
		if s.st.permsAt(e.me, nil, time.Now().UnixMilli())&PEvents == 0 && (old == nil || old.By != e.me) {
			return errNoPerm
		}
		if c := s.st.Channels[p.Ch]; p.Ch != "" && (c == nil || s.st.private(c)) {
			return errors.New("private_channel")
		}
		if _, err := e.act(s, "plan.put", &p); err != nil {
			return err
		}
		if s.st.Plans[p.ID] == nil || s.st.Plans[p.ID] == old {
			return errors.New("bad_date")
		}
		return nil
	})
	return p.ID, err
}

func (e *Engine) DeletePlan(space, id string) error {
	return e.with(space, 0, func(s *Space) error {
		_, err := e.act(s, "plan.del", &bID{ID: id})
		return err
	})
}

func (e *Engine) GoToPlan(space, id string, on bool) error {
	return e.with(space, 0, func(s *Space) error {
		p := s.st.Plans[id]
		if p == nil {
			return errors.New("gone")
		}
		if on == (indexOf(p.Going, e.me) >= 0) {
			return nil
		}
		_, err := e.act(s, "plan.go", &bGo{id, on})
		if err == nil {
			e.touch(s.ID)
		}
		return err
	})
}

// planSecond reminds of what the user said they would go to: ten minutes before and when it starts.
func (e *Engine) planSecond(now time.Time) {
	if e.keeper.on {
		return
	}
	at := now.UnixMilli()
	for id, s := range e.spaces {
		for _, p := range s.st.Plans {
			left := p.At - at
			if left > 10*60_000 || left < -5*60_000 || indexOf(p.Going, e.me) < 0 {
				continue
			}
			stage := "soon"
			if left <= 0 {
				stage = "now"
			}
			key := "plan|" + id + p.ID + stage + itoa(int(p.At/60_000))
			if _, told := e.told[key]; told {
				continue
			}
			e.told[key] = p.At
			if stage == "soon" && left < 60_000 || e.level(s, p.Ch) == "none" {
				continue
			}
			e.emit("plan", map[string]any{"space": id, "plan": p, "stage": stage})
		}
	}
	for k, t := range e.told {
		if at-t > 3600_000 {
			delete(e.told, k)
		}
	}
}

func (e *Engine) PutBot(space string, b Bot) (string, error) {
	if b.ID == "" {
		b.ID = randID(9)
	}
	if clip(oneLine(b.Name), 32) == "" {
		return "", errors.New("bad_name")
	}
	if !okImage(b.Icon, 64<<10) {
		return "", errors.New("bad_image")
	}
	err := e.with(space, PManageSpace, func(s *Space) error {
		if old := s.st.Bots[b.ID]; old == nil && len(s.st.Bots) >= maxBots {
			return errors.New("too_many")
		} else if old != nil && old.By != e.me {
			return errNoPerm
		}
		_, err := e.act(s, "bot.put", &b)
		return err
	})
	return b.ID, err
}

func (e *Engine) DeleteBot(space, id string) error {
	return e.with(space, 0, func(s *Space) error {
		if s.st.Bots[id] == nil {
			return nil
		}
		_, err := e.act(s, "bot.del", &bID{ID: id})
		return err
	})
}

// BotOf gives a bot of ours as the community knows it.
func (e *Engine) BotOf(space, id string) *Bot {
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.spaces[space]; s != nil {
		if b := s.st.Bots[id]; b != nil && b.By == e.me {
			n := *b
			return &n
		}
	}
	return nil
}

// Heard is what a bot gets to know: only from the channels it is allowed in.
type Heard struct {
	Space string
	Bot   string
	Kind  string // msg, join
	ID    string
	Ch    string // room
	ChN   string
	Text  string
	From  string
	Name  string
	At    int64
}

func (e *Engine) hearBots(s *Space, m *Message) {
	if e.cfg.Heard == nil || m.Bot != "" || isNotice(m.Kind) || m.Kind == "call" || len(s.st.Bots) == 0 || time.Now().UnixMilli()-m.At > 60_000 {
		return
	}
	for _, b := range s.st.Bots {
		if b.By == e.me && indexOf(b.Channels, m.Ch) >= 0 {
			e.cfg.Heard(Heard{s.ID, b.ID, "msg", m.ID, m.room(), s.st.Channels[m.Ch].Name, m.Text, m.From, e.shownName(s, m.From), m.At})
		}
	}
}

func (e *Engine) hearJoin(s *Space, user string) {
	if e.cfg.Heard == nil {
		return
	}
	for _, b := range s.st.Bots {
		if b.By == e.me {
			e.cfg.Heard(Heard{Space: s.ID, Bot: b.ID, Kind: "join", From: user, Name: e.shownName(s, user), At: time.Now().UnixMilli()})
		}
	}
}

func (e *Engine) shownName(s *Space, user string) string {
	if m := s.st.Members[user]; m != nil && m.Nick != "" {
		return m.Nick
	}
	return e.userView(user).Name
}

// BotSay writes as a bot of ours.
func (e *Engine) BotSay(space, bot, room, text, reply string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, c, err := e.chat(space, room)
	if err != nil {
		return err
	}
	if s.st.bot(bot, e.me, c.ID) == nil {
		return errors.New("bot_channel")
	}
	text = clip(text, maxText)
	if text == "" {
		return errEmpty
	}
	_, err = e.sendLocked(space, room, Draft{Text: text, Reply: reply, bot: bot, NoPing: true})
	return err
}

// BotReact answers with an emoji. Reactions belong to the owner, as bots have no identity of their own.
func (e *Engine) BotReact(space, bot, id, emoji string) error {
	e.mu.Lock()
	s, m, err := e.message(space, id)
	if err == nil && s.st.bot(bot, e.me, m.Ch) == nil {
		err = errors.New("bot_channel")
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	return e.React(space, id, emoji, true)
}

// BotRooms lists where a bot may write, by name.
func (e *Engine) BotRooms(space, bot string) map[string]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[string]string{}
	s := e.spaces[space]
	if s == nil {
		return out
	}
	for id, c := range s.st.Channels {
		if (c.Type == ChText || c.Type == ChVoice) && s.st.bot(bot, e.me, id) != nil {
			out[id] = c.Name
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Templates
// ---------------------------------------------------------------------------

// TemplateOf copies how a community is made, without its people or anything they said.
func (e *Engine) TemplateOf(space string) (*Template, error) {
	t := &Template{}
	err := e.with(space, PManageSpace, func(s *Space) error {
		st := s.st
		t.Name, t.Desc, t.Rules, t.Color, t.Auto = st.Meta.Name, st.Meta.Desc, st.Meta.Rules, st.Meta.Color, st.Auto
		for _, r := range st.Roles {
			t.Roles = append(t.Roles, *r)
		}
		sort.Slice(t.Roles, func(i, j int) bool { return t.Roles[i].Pos < t.Roles[j].Pos })
		for _, c := range st.Channels {
			n := *c
			if c.Ov != nil {
				n.Ov = map[string]Override{}
				for k, o := range c.Ov {
					if !strings.HasPrefix(k, "u:") {
						n.Ov[k] = o
					}
				}
			}
			t.Channels = append(t.Channels, n)
		}
		sort.Slice(t.Channels, func(i, j int) bool { return st.channelLess(&t.Channels[i], &t.Channels[j]) })
		return nil
	})
	return t, err
}

const templatePrefix = "vholta:t."

func squeeze(raw []byte) ([]byte, error) {
	var out bytes.Buffer
	w, err := flate.NewWriter(&out, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(raw); err != nil {
		return nil, err
	}
	err = w.Close()
	return out.Bytes(), err
}

func unsqueeze(raw []byte, most int64) ([]byte, error) {
	out, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(raw)), most+1))
	if err == nil && int64(len(out)) > most {
		err = errBadCode
	}
	return out, err
}

// Encode makes a code that others can use to start a community like this one.
func (t *Template) Encode() (string, error) {
	raw, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	small, err := squeeze(raw)
	if err != nil {
		return "", err
	}
	return templatePrefix + b64.EncodeToString(small), nil
}

func ParseTemplate(code string) (*Template, error) {
	code = strings.Join(strings.Fields(code), "")
	i := strings.Index(code, templatePrefix)
	if i < 0 || len(code) > 400_000 {
		return nil, errBadCode
	}
	raw, err := b64.DecodeString(code[i+len(templatePrefix):])
	if err != nil {
		return nil, errBadCode
	}
	if raw, err = unsqueeze(raw, 2<<20); err != nil {
		return nil, errBadCode
	}
	t := &Template{}
	if json.Unmarshal(raw, t) != nil || len(t.Channels) > maxChannels || len(t.Roles) > maxRoles {
		return nil, errBadCode
	}
	return t, nil
}

// fill gives a new community the roles, channels and rules of a template. Every ID is new.
func (e *Engine) fill(s *Space, t *Template) error {
	var fail error
	do := func(typ string, body any) {
		if fail == nil {
			_, fail = e.act(s, typ, body)
		}
	}
	ids := map[string]string{everyone: everyone}
	for i, r := range t.Roles {
		if i >= maxRoles {
			break
		}
		old := r.ID
		if r.ID != everyone {
			r.ID = randID(9)
		}
		ids[old] = r.ID
		do("role.put", &r)
	}
	for _, cats := range []bool{true, false} { // categories first
		for i, c := range t.Channels {
			if (c.Type == ChCategory) != cats || i >= maxChannels {
				continue
			}
			old, hidden := c.ID, false
			c.ID, c.Parent = randID(9), ids[c.Parent]
			ids[old] = c.ID
			if c.Ov != nil {
				ov := map[string]Override{}
				for k, o := range c.Ov {
					if id := ids[k]; id != "" {
						ov[id] = o
					}
					hidden = hidden || k == everyone && o.Deny&PView != 0
				}
				if hidden {
					ov["u:"+e.me] = Override{Allow: PView}
				}
				c.Ov = ov
			}
			do("ch.put", &c)
		}
	}
	if t.Desc != "" || t.Rules != "" || t.Color != "" {
		do("meta", &bMeta{Desc: &t.Desc, Rules: &t.Rules, Color: &t.Color})
	}
	if t.Auto != nil {
		do("automod", t.Auto)
	}
	if fail == nil {
		fail = e.fixChannelKeys(s)
	}
	return fail
}
