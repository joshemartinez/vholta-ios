package core

import (
	"encoding/binary"
	"encoding/json"
	"sort"
	"time"
)

// Voice keeps who is in which channel and passes call signaling and private-mode audio. The sound
// and video themselves are handled by the interface (WebRTC) unless they must stay inside the mesh.

type VoiceFlags struct {
	Muted  bool   `json:"m,omitempty"`
	Deaf   bool   `json:"d,omitempty"`
	Cam    bool   `json:"c,omitempty"`
	Screen bool   `json:"s,omitempty"`
	Relay  bool   `json:"r,omitempty"` // private mode: audio only through encrypted links
	Sess   string `json:"x,omitempty"` // changes every time someone joins
	Need   bool   `json:"n,omitempty"` // cannot reach someone directly: a middle would help
	Offer  int    `json:"o,omitempty"` // can be in the middle, and how well
	Via    string `json:"v,omitempty"` // who is in the middle for this person
}

type voiceMsg struct {
	S  string `json:"sp"`
	Ch string `json:"ch"` // empty: left
	VoiceFlags
	At int64 `json:"at"` // when they joined
}

type voiceUser struct {
	user  string
	dev   string // the device that is in the call
	ch    string
	flags VoiceFlags
	at    int64
	seen  time.Time
}

type VoiceUser struct {
	User string `json:"user"`
	Ch   string `json:"ch"`
	At   int64  `json:"at"`
	VoiceFlags
	Hush  bool `json:"q,omitempty"` // may not speak here
	Blind bool `json:"b,omitempty"` // may not show video here
}

type voiceState struct {
	space string
	ch    string
	flags VoiceFlags
	at    int64
	next  time.Time
	users map[string]map[string]*voiceUser // space -> user
	rings map[string]time.Time             // space|user -> last ring
	media callMedia
}

func (v *voiceState) init() {
	v.users, v.rings, v.media.bad = map[string]map[string]*voiceUser{}, map[string]time.Time{}, map[string]time.Time{}
}

func (e *Engine) tellVoice(s *Space, m voiceMsg) {
	if s.Kind == KindDM {
		if e.around(s.Peer) {
			e.send(s.Peer, "vs", m)
		}
		e.sendOwn(e.me, "vs", m)
	} else {
		e.floodSigned(s, "vs", m)
	}
}

func (e *Engine) voiceBeat() {
	s := e.spaces[e.voice.space]
	if s == nil {
		return
	}
	e.tellVoice(s, voiceMsg{s.ID, e.voice.ch, e.voice.flags, e.voice.at})
	wait := 8 * time.Second
	if e.cfg.Fast {
		wait = time.Second
	}
	e.voice.next = time.Now().Add(wait)
}

// JoinVoice enters a voice channel, or a call in a conversation.
func (e *Engine) JoinVoice(space, ch string, flags VoiceFlags) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, c, err := e.chat(space, ch)
	if err != nil {
		return err
	}
	if !s.st.can(e.me, c, time.Now().UnixMilli(), PView|PConnect) {
		return errNoPerm
	}
	if c.Limit > 0 && !s.st.can(e.me, c, 0, PMuteMembers) {
		n := 0
		for _, u := range e.voice.users[space] {
			if u.ch == ch {
				n++
			}
		}
		if n >= c.Limit {
			return errNoRoom
		}
	}
	if e.voice.space != "" && (e.voice.space != space || e.voice.ch != ch) {
		e.leaveVoiceLocked()
	}
	e.leaveMiddle("") // the window was opened again: start over
	flags.Sess, flags.Via, flags.Offer = randID(6), "", e.lend()
	flags.Need = flags.Need || e.callPolicy() == "always"
	clear(e.voice.media.bad)
	e.voice.space, e.voice.ch, e.voice.flags, e.voice.at = space, ch, flags, time.Now().UnixMilli()
	e.voiceBeat()
	e.voiceChanged(space)
	if s.Kind != KindCommunity { // our other devices stop ringing
		e.sendOwn(e.me, "ring", map[string]any{"s": space})
	}
	return nil
}

// around tells whether someone can hear us right now.
func (e *Engine) around(user string) bool {
	x := e.people.known[user]
	return x != nil && x.status != "" || e.node.LinkTo(user) != nil
}

func (e *Engine) SetVoice(flags VoiceFlags) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.voice.space == "" {
		return
	}
	flags.Sess, flags.Via, flags.Offer = e.voice.flags.Sess, e.voice.flags.Via, e.lend()
	flags.Need = flags.Need || e.callPolicy() == "always"
	e.voice.flags = flags
	e.voiceBeat()
	e.voiceChanged(e.voice.space)
	e.callSync(time.Now())
}

func (e *Engine) lend() int {
	if e.cfg.Lend == nil {
		return 0
	}
	return e.cfg.Lend()
}

func (e *Engine) callSecond(now time.Time) {
	e.callSync(now)
	limit := 24 * time.Second
	if e.cfg.Fast {
		limit = 16 * time.Second
	}
	e.hub.second(now, limit)
}

func (e *Engine) LeaveVoice() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.leaveVoiceLocked()
}

func (e *Engine) leaveVoiceLocked() {
	id := e.voice.space
	if id == "" {
		return
	}
	e.leaveMiddle("")
	if s := e.spaces[id]; s != nil {
		e.tellVoice(s, voiceMsg{S: id})
	}
	e.voice.space, e.voice.ch, e.voice.media.why = "", "", time.Time{}
	e.voiceChanged(id)
}

func (e *Engine) voiceSecond(now time.Time) {
	if e.voice.space != "" && now.After(e.voice.next) {
		e.voiceBeat()
	}
	limit := 26 * time.Second
	if e.cfg.Fast {
		limit = 4 * time.Second
	}
	for id, users := range e.voice.users {
		for u, x := range users {
			if now.Sub(x.seen) > limit {
				delete(users, u)
				e.voiceChanged(id)
			}
		}
	}
}

func (e *Engine) onVoiceState(s *Space, at string, body json.RawMessage) {
	user, dev := userOf(at), deviceOf(at)
	var m voiceMsg
	if json.Unmarshal(body, &m) != nil {
		return
	}
	users := e.voice.users[s.ID]
	if users == nil {
		users = map[string]*voiceUser{}
		e.voice.users[s.ID] = users
	}
	old := users[user]
	if m.Ch == "" {
		if old != nil && old.dev == dev {
			delete(users, user)
			e.voiceChanged(s.ID)
			e.callSync(time.Now())
		}
		return
	}
	if old != nil && old.dev != dev && old.at > m.At {
		return // they moved to another device; this is the one they left
	}
	c := s.st.Channels[m.Ch]
	if c == nil || !s.st.can(user, c, time.Now().UnixMilli(), PView|PConnect) {
		return
	}
	if user == e.me && e.voice.space == s.ID {
		if m.At <= e.voice.at {
			return
		}
		e.leaveVoiceLocked() // we went on with the call in another device
		e.emit("voice.moved", s.ID)
	}
	if len(m.Via) > 120 || len(m.Sess) > 40 {
		return
	}
	users[user] = &voiceUser{user: user, dev: dev, ch: m.Ch, flags: m.VoiceFlags, at: m.At, seen: time.Now()}
	if old == nil || old.dev != dev || old.ch != m.Ch || old.flags != m.VoiceFlags {
		if (old == nil || old.dev != dev) && e.voice.space == s.ID { // answer newcomers at once so they see us
			e.voiceBeat()
		}
		e.voiceChanged(s.ID)
		if e.voice.space == s.ID {
			e.callSync(time.Now())
			if m.Via != "" && (old == nil || old.flags.Via != m.Via) {
				e.node.poke()
			}
		}
	}
}

func (e *Engine) voiceView(space string) []VoiceUser {
	out := []VoiceUser{}
	s := e.spaces[space]
	add := func(user, ch string, at int64, flags VoiceFlags) {
		v := VoiceUser{User: user, Ch: ch, At: at, VoiceFlags: flags}
		if s != nil && s.Kind == KindCommunity {
			p := s.st.permsAt(user, s.st.Channels[ch], 0)
			m := s.st.Members[user]
			v.Hush, v.Blind = p&PSpeak == 0 || m != nil && m.Hush, p&PVideo == 0
		}
		out = append(out, v)
	}
	for u, x := range e.voice.users[space] {
		if u != e.me || e.voice.space != space {
			add(u, x.ch, x.at, x.flags)
		}
	}
	if e.voice.space == space {
		add(e.me, e.voice.ch, e.voice.at, e.voice.flags)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At < out[j].At
		}
		return out[i].User < out[j].User
	})
	return out
}

func (e *Engine) voiceViews() map[string]any {
	out := map[string]any{}
	for id := range e.spaces {
		if list := e.voiceView(id); len(list) > 0 {
			out[id] = list
		}
	}
	return out
}

// voiceCheck looks again at who may be in the calls of a space after its rules or its people changed.
func (e *Engine) voiceCheck(s *Space) {
	now := time.Now().UnixMilli()
	may := func(user, ch string) bool {
		c := s.st.Channels[ch]
		return c != nil && s.st.can(user, c, now, PView|PConnect)
	}
	users := e.voice.users[s.ID]
	mine := e.voice.space == s.ID
	if len(users) == 0 && !mine {
		return
	}
	for u, x := range users {
		if !may(u, x.ch) {
			delete(users, u)
		}
	}
	if mine && !may(e.me, e.voice.ch) {
		e.leaveVoiceLocked()
		e.emit("voice.out", s.ID)
		return
	}
	e.voiceChanged(s.ID)
	if mine {
		e.callSync(time.Now())
	}
}

func (e *Engine) voiceChanged(space string) {
	e.emit("voice", map[string]any{"space": space, "users": e.voiceView(space)})
}

type voiceSignal struct {
	S  string          `json:"s"`
	Ch string          `json:"ch"`
	D  json.RawMessage `json:"d"`
}

func (e *Engine) onVoice(at, typ string, body json.RawMessage) {
	from := userOf(at)
	switch typ {
	case "vs":
		id := dmSpaceID(e.me, from)
		if from == e.me {
			var m voiceMsg
			_ = json.Unmarshal(body, &m)
			id = m.S
		}
		if s := e.spaces[id]; s != nil && s.Kind == KindDM {
			e.onVoiceState(s, at, body)
		}
	case "vk":
		e.onCallKey(at, body)
	case "vsig":
		var m voiceSignal
		if json.Unmarshal(body, &m) != nil || m.S != e.voice.space || m.Ch != e.voice.ch || from == e.me {
			return
		}
		if x := e.voice.users[m.S][from]; x != nil && x.dev != deviceOf(at) {
			return
		}
		if s := e.spaces[m.S]; s == nil || !s.st.can(from, s.st.Channels[m.Ch], time.Now().UnixMilli(), PView|PConnect) {
			return
		}
		e.emit("voice.signal", map[string]any{"from": from, "space": m.S, "ch": m.Ch, "data": m.D})
	case "ring":
		var m struct {
			S  string `json:"s"`
			On bool   `json:"on"`
			No bool   `json:"no"` // declined
		}
		if json.Unmarshal(body, &m) != nil {
			return
		}
		s := e.spaces[m.S]
		if from == e.me { // answered or declined in another device
			if s != nil {
				e.emit("ring", map[string]any{"space": m.S, "from": from, "on": false, "no": false, "quiet": true})
			}
			return
		}
		// A friend can call before either person has sent a message.
		if s == nil && m.On && e.isFriend(from) && m.S == dmSpaceID(e.me, from) {
			var err error
			s, err = e.dm(from)
			if err != nil {
				return
			}
			e.touch(s.ID)
		}
		if s == nil || s.Kind == KindCommunity || s.st.Members[from] == nil || e.people.requests[m.S] {
			return
		}
		key := m.S + "|" + from
		if m.On {
			if time.Since(e.voice.rings[key]) < 2*time.Second {
				return
			}
			e.voice.rings[key] = time.Now()
		} else {
			delete(e.voice.rings, key)
		}
		ring := map[string]any{"space": m.S, "from": from, "on": m.On, "no": m.No, "quiet": e.people.status == "dnd" || e.level(s, dmChannel) == "none"}
		if m.On {
			ring["caller"] = e.callerName(s, from)
			if u := e.voice.users[m.S][from]; u != nil {
				ring["video"] = u.flags.Cam
			}
		}
		e.emit("ring", ring)
	}
}

func (e *Engine) callerName(s *Space, user string) string {
	name := e.userView(user).Name
	if member := s.st.Members[user]; member != nil && member.Nick != "" {
		name = member.Nick
	}
	if s.Kind == KindGroup && s.st.Meta.Name != "" {
		name += " · " + s.st.Meta.Name
	}
	return name
}

// Signal passes WebRTC negotiation to someone in the same call.
func (e *Engine) Signal(user string, data json.RawMessage) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.voice.space == "" || len(data) > 64<<10 {
		return false
	}
	if x := e.voice.users[e.voice.space][user]; x != nil {
		user = address(user, x.dev)
	}
	return e.send(user, "vsig", voiceSignal{e.voice.space, e.voice.ch, data})
}

// Ring makes the other people of a conversation hear a call, or stops it.
func (e *Engine) Ring(space string, on, declined bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.spaces[space]
	if s == nil || s.Kind == KindCommunity {
		return
	}
	for u := range s.st.Members {
		if u != e.me {
			e.send(u, "ring", map[string]any{"s": space, "on": on, "no": declined})
		}
	}
	if declined {
		e.sendOwn(e.me, "ring", map[string]any{"s": space})
	}
}

// SendAudio carries a piece of encoded voice to people in the call without revealing any address.
func (e *Engine) SendAudio(users []string, data []byte) {
	if len(data) == 0 || len(data) > 24<<10 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.voice.space == "" {
		return
	}
	head := append([]byte{byte(len(e.voice.space))}, e.voice.space...)
	buf := binary.BigEndian.AppendUint64(head, uint64(time.Now().UnixMilli()))
	buf = append(buf, data...)
	for _, u := range users {
		x := e.voice.users[e.voice.space][u]
		if x == nil {
			continue
		}
		at := address(u, x.dev)
		if l := e.node.LinkTo(at); l != nil {
			if len(l.high) < 60 { // late sound is worse than no sound
				l.Send(prioHigh, frAudio, buf)
			}
		} else {
			e.send(at, "va", blobFar{buf})
		}
	}
}

func (e *Engine) onAudio(at string, data []byte) {
	if len(data) < 1 || len(data) < 1+int(data[0])+8 {
		return
	}
	n := 1 + int(data[0])
	space := string(data[1:n])
	e.mu.Lock()
	from := userOf(at)
	x := e.voice.users[space][from]
	ok := e.voice.space == space && x != nil && x.ch == e.voice.ch && x.dev == deviceOf(at)
	e.mu.Unlock()
	if ok {
		e.emit("voice.audio", map[string]any{"from": from, "at": binary.BigEndian.Uint64(data[n:]), "data": data[n+8:]})
	}
}
