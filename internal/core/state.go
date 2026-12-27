package core

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Permission bits. They fit in 32 bits so the interface can use plain numbers.
const (
	PAdmin uint32 = 1 << iota
	PManageSpace
	PManageRoles
	PManageChannels
	PKick
	PBan
	PInvite
	PNick
	PManageNicks
	PManageEmoji
	PTimeout
	PView
	PSend
	PAttach
	PReact
	PMentionAll
	PManageMessages
	PPin
	PConnect
	PSpeak
	PVideo
	PMuteMembers
	PEvents
	PAll = 1<<iota - 1
)

const (
	defaultPerms = PInvite | PNick | PView | PSend | PAttach | PReact | PConnect | PSpeak | PVideo
	// What a channel override may touch.
	channelPerms = PManageChannels | PInvite | PView | PSend | PAttach | PReact | PMentionAll | PManageMessages | PPin | PConnect | PSpeak | PVideo | PMuteMembers
	// What someone in timeout keeps.
	timeoutPerms = PView

	everyone  = "everyone"
	dmChannel = "dm"

	KindCommunity = "community"
	KindGroup     = "group"
	KindDM        = "dm"

	ChText     = "text"
	ChVoice    = "voice"
	ChCategory = "category"

	maxText     = 4000
	maxChannels = 300
	maxRoles    = 100
	maxEmojis   = 200
	maxGroup    = 100
)

type Meta struct {
	Name   string     `json:"name"`
	Icon   string     `json:"icon,omitempty"`
	Desc   string     `json:"desc,omitempty"`
	Banner string     `json:"banner,omitempty"`
	Color  string     `json:"color,omitempty"`
	Rules  string     `json:"rules,omitempty"`
	Public bool       `json:"public,omitempty"`
	Sys    string     `json:"sys,omitempty"` // channel for join and pin notices; "-" for none
	Door   string     `json:"-"`             // seed of the open invite of a public community
	Nodes  []PeerHint `json:"-"`
}

type Role struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Color   string `json:"color,omitempty"`
	Perms   uint32 `json:"perms"`
	Pos     int    `json:"pos"`
	Hoist   bool   `json:"hoist,omitempty"`
	Mention bool   `json:"mention,omitempty"`
}

type Override struct {
	Allow uint32 `json:"a,omitempty"`
	Deny  uint32 `json:"d,omitempty"`
}

type Channel struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Name   string `json:"name"`
	Topic  string `json:"topic,omitempty"`
	Parent string `json:"parent,omitempty"`
	Pos    int    `json:"pos"`
	Slow   int    `json:"slow,omitempty"`  // seconds between messages
	TTL    int64  `json:"ttl,omitempty"`   // messages disappear after this many seconds
	Limit  int    `json:"limit,omitempty"` // voice seats
	// Overrides by role ID or "u:"+user ID. nil means "same as the category".
	Ov map[string]Override `json:"ov"`

	kid string // current key when the channel is private
}

type Member struct {
	ID      string   `json:"id"`
	Nick    string   `json:"nick,omitempty"`
	Roles   []string `json:"roles,omitempty"`
	Joined  int64    `json:"joined"`
	Timeout int64    `json:"timeout,omitempty"`
	Hush    bool     `json:"hush,omitempty"` // others do not hear them in calls
	order   int
}

type Ban struct {
	ID     string `json:"id"`
	By     string `json:"by"`
	Reason string `json:"reason,omitempty"`
	At     int64  `json:"at"`
}

type Invite struct {
	Key     string `json:"key"`
	By      string `json:"by"`
	At      int64  `json:"at"`
	Exp     int64  `json:"exp,omitempty"`
	Max     int    `json:"max,omitempty"`
	Uses    int    `json:"uses"`
	Revoked bool   `json:"revoked,omitempty"`
}

type Emoji struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Data string `json:"data"`
	By   string `json:"by,omitempty"`
}

type Reaction struct {
	E string   `json:"e"`
	U []string `json:"u"`
}

type Message struct {
	ID     string     `json:"id"`
	Ch     string     `json:"ch"`
	From   string     `json:"from"`
	At     int64      `json:"at"`
	Kind   string     `json:"kind,omitempty"`
	Text   string     `json:"text"`
	Reply  string     `json:"reply,omitempty"`
	Files  []File     `json:"files,omitempty"`
	Poll   *Poll      `json:"poll,omitempty"`
	React  []Reaction `json:"react,omitempty"`
	Edited int64      `json:"edited,omitempty"`
	Pinned bool       `json:"pinned,omitempty"`
	Dur    int64      `json:"dur,omitempty"`
	NoPing bool       `json:"noping,omitempty"`

	Thread   string    `json:"th,omitempty"` // first message of the thread it is in
	Title    string    `json:"title,omitempty"`
	Previews []Preview `json:"previews,omitempty"`
	Bot      string    `json:"bot,omitempty"`
	BotName  string    `json:"botName,omitempty"` // in case the bot is taken away later

	ev     *Event
	editBy *Event
}

func (m *Message) less(o *Message) bool {
	if m.At != o.At {
		return m.At < o.At
	}
	return m.ID < o.ID
}

// State is what a space looks like after replaying its events.
type State struct {
	Kind     string
	Owner    string
	Meta     Meta
	Closed   bool
	Roles    map[string]*Role
	Channels map[string]*Channel
	Members  map[string]*Member
	Past     map[string]bool // everyone who was ever a member
	Bans     map[string]*Ban
	Invites  map[string]*Invite
	Emojis   map[string]*Emoji
	Kid      string // current space key
	Stale    bool   // someone who knows the current key is not a member any more
	KeyAt    int64  // when the current key was made
	since    int    // messages written with it

	Threads map[string]*Thread // by first message
	Assets  map[string]*Asset
	Plans   map[string]*Plan
	Bots    map[string]*Bot
	Auto    *Automod
	hidden  []Hidden
	recent  map[string][]int64 // author -> when they wrote lately

	msgs   map[string]*Message
	lists  map[string][]*Message // by room: a channel, or a thread of it
	gone   map[string]bool
	lastBy map[string]int64 // room|author -> last message time, for slow mode
	joins  int

	cleared map[string]bool // rooms that lost messages since the interface was last told
}

func newState(kind string) *State {
	return &State{
		Kind: kind, Roles: map[string]*Role{}, Channels: map[string]*Channel{}, Members: map[string]*Member{},
		Past: map[string]bool{}, Bans: map[string]*Ban{}, Invites: map[string]*Invite{}, Emojis: map[string]*Emoji{},
		msgs: map[string]*Message{}, lists: map[string][]*Message{}, gone: map[string]bool{}, lastBy: map[string]int64{},
		Threads: map[string]*Thread{}, Assets: map[string]*Asset{}, Plans: map[string]*Plan{}, Bots: map[string]*Bot{}, recent: map[string][]int64{}, cleared: map[string]bool{},
	}
}

func newDMState(a, b string) *State {
	st := newState(KindDM)
	st.Roles[everyone] = &Role{ID: everyone, Name: everyone, Perms: defaultPerms | PPin}
	st.Channels[dmChannel] = &Channel{ID: dmChannel, Type: ChText}
	for i, u := range []string{a, b} {
		st.Members[u] = &Member{ID: u, order: i}
		st.Past[u] = true
	}
	return st
}

// ---------------------------------------------------------------------------
// Permissions
// ---------------------------------------------------------------------------

func (st *State) base(user string) uint32 {
	m := st.Members[user]
	if m == nil {
		return 0
	}
	if user == st.Owner {
		return PAll
	}
	var p uint32
	if r := st.Roles[everyone]; r != nil {
		p = r.Perms
	}
	for _, id := range m.Roles {
		if r := st.Roles[id]; r != nil {
			p |= r.Perms
		}
	}
	if p&PAdmin != 0 {
		return PAll
	}
	return p
}

func (st *State) overrides(ch *Channel) map[string]Override {
	if ch.Ov == nil && ch.Parent != "" {
		if cat := st.Channels[ch.Parent]; cat != nil {
			return cat.Ov
		}
	}
	return ch.Ov
}

// permsAt gives the rights of user in a channel at a moment (timeouts depend on the time).
func (st *State) permsAt(user string, ch *Channel, at int64) uint32 {
	p := st.base(user)
	if p == PAll || p == 0 {
		return p
	}
	m := st.Members[user]
	if ch != nil {
		ov := st.overrides(ch)
		if o, ok := ov[everyone]; ok {
			p = p&^o.Deny | o.Allow
		}
		var allow, deny uint32
		for _, id := range m.Roles {
			if o, ok := ov[id]; ok {
				allow |= o.Allow
				deny |= o.Deny
			}
		}
		p = p&^deny | allow
		if o, ok := ov["u:"+user]; ok {
			p = p&^o.Deny | o.Allow
		}
		if p&PView == 0 {
			return 0
		}
	}
	if m.Timeout > at {
		p &= timeoutPerms
	}
	return p
}

func (st *State) can(user string, ch *Channel, at int64, need uint32) bool {
	return st.permsAt(user, ch, at)&need == need
}

// private tells whether a channel is hidden from the everyone role, which means it is encrypted
// with its own key.
func (st *State) private(ch *Channel) bool {
	ov := st.overrides(ch)
	if ov == nil || st.Kind != KindCommunity {
		return false
	}
	var p uint32
	if r := st.Roles[everyone]; r != nil {
		p = r.Perms
	}
	o := ov[everyone]
	p = p&^o.Deny | o.Allow
	return p&(PView|PAdmin) == 0
}

// viewers lists the members who may read a channel.
func (st *State) viewers(ch *Channel) []string {
	var out []string
	for id := range st.Members {
		if st.permsAt(id, ch, 0)&PView != 0 {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

func (st *State) top(user string) int {
	if user == st.Owner {
		return 1 << 30
	}
	top := 0
	if m := st.Members[user]; m != nil {
		for _, id := range m.Roles {
			if r := st.Roles[id]; r != nil && r.Pos > top {
				top = r.Pos
			}
		}
	}
	return top
}

// outranks is required to act on another person.
func (st *State) outranks(actor, target string) bool {
	return target != st.Owner && actor != target && st.top(actor) > st.top(target)
}

// ---------------------------------------------------------------------------
// Replay
// ---------------------------------------------------------------------------

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n]))
}

func okImage(data string, max int) bool {
	if data == "" {
		return true
	}
	if len(data) > max {
		return false
	}
	for _, p := range []string{"data:image/webp;base64,", "data:image/png;base64,", "data:image/jpeg;base64,", "data:image/gif;base64,"} {
		if strings.HasPrefix(data, p) {
			_, err := base64.StdEncoding.DecodeString(data[len(p):])
			return err == nil
		}
	}
	return false
}

func okColor(c string) bool {
	if c == "" {
		return true
	}
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	_, err := hex.DecodeString(c[1:])
	return err == nil
}

func joinProof(space, user string) []byte { return []byte(space + "|" + user) }

// apply replays one event. It returns false when the event has no effect, for example because its
// author had no permission. The same events always give the same state on every node.
func (st *State) apply(s *Space, ev *Event) bool {
	if ev.void || st.Closed {
		return false
	}
	who, at := ev.Author, ev.TS
	if isMessageType(ev.Type) {
		return st.applyMessage(s, ev)
	}
	if ev.val == nil && ev.Type != "leave" && ev.Type != "close" {
		return false
	}
	community := st.Kind == KindCommunity
	has := func(p uint32) bool { return st.permsAt(who, nil, at)&p != 0 }

	switch b := ev.val.(type) {
	case *bGenesis:
		if st.Owner != "" || ev.Seq != 1 || (b.Kind != KindCommunity && b.Kind != KindGroup) {
			return false
		}
		st.Kind, st.Owner = b.Kind, who
		st.Meta.Name = clip(b.Name, 60)
		if okImage(b.Icon, 96<<10) {
			st.Meta.Icon = b.Icon
		}
		perms := defaultPerms
		if b.Kind == KindGroup {
			perms |= PPin
			st.Channels[dmChannel] = &Channel{ID: dmChannel, Type: ChText}
		}
		st.Roles[everyone] = &Role{ID: everyone, Name: everyone, Perms: perms}
		st.enter(who, at)
		if b.Kind == KindGroup {
			for i, u := range b.Members {
				if i < maxGroup-1 && ValidUserID(u) {
					st.enter(u, at)
				}
			}
		}
		return true

	case *bMeta:
		if community && !has(PManageSpace) || !community && st.Members[who] == nil {
			return false
		}
		m := &st.Meta
		if b.Name != nil && clip(*b.Name, 60) != "" {
			m.Name = clip(*b.Name, 60)
		} else if b.Name != nil && !community {
			m.Name = ""
		}
		if b.Icon != nil && okImage(*b.Icon, 96<<10) {
			m.Icon = *b.Icon
		}
		if b.Desc != nil {
			m.Desc = clip(*b.Desc, 300)
		}
		if b.Banner != nil && okImage(*b.Banner, 160<<10) {
			m.Banner = *b.Banner
		}
		if b.Color != nil && okColor(*b.Color) {
			m.Color = *b.Color
		}
		if b.Public != nil {
			m.Public = *b.Public
		}
		if b.Sys != nil {
			m.Sys = *b.Sys
		}
		if b.Rules != nil {
			m.Rules = clip(*b.Rules, 2000)
		}
		if b.Door != nil && len(*b.Door) <= 64 {
			m.Door = *b.Door
		}
		if b.Nodes != nil {
			list := []PeerHint{}
			for _, h := range *b.Nodes {
				if ValidUserID(h.User) && len(list) < 4 {
					list = append(list, h)
				}
			}
			m.Nodes = list
		}
		if c := st.Channels[dmChannel]; b.TTL != nil && !community && c != nil {
			next := *c
			next.TTL = max(0, min(*b.TTL, 366*86400))
			if next.TTL != c.TTL {
				st.Channels[dmChannel] = &next
				st.notice(s, ev, "ttl", strconv.FormatInt(next.TTL, 10))
			}
		}
		return true

	case *Channel:
		if !community || !has(PManageChannels) || b.ID == "" || len(b.ID) > 24 || b.ID == dmChannel {
			return false
		}
		old := st.Channels[b.ID]
		if old == nil && len(st.Channels) >= maxChannels {
			return false
		}
		if b.Type != ChText && b.Type != ChVoice && b.Type != ChForum && b.Type != ChCategory || old != nil && old.Type != b.Type {
			return false
		}
		c := &Channel{ID: b.ID, Type: b.Type, Name: clip(b.Name, 60), Topic: clip(b.Topic, 1000), Pos: b.Pos, Parent: b.Parent,
			Slow: max(0, min(b.Slow, 21600)), TTL: max(0, min(b.TTL, 366*86400)), Limit: max(0, min(b.Limit, 99))}
		if c.Name == "" {
			return false
		}
		if p := st.Channels[c.Parent]; p == nil || p.Type != ChCategory || c.Type == ChCategory {
			c.Parent = ""
		}
		mine := st.base(who)
		if b.Ov != nil {
			c.Ov = map[string]Override{}
			for k, o := range b.Ov {
				if len(c.Ov) >= 200 || len(k) > 80 {
					break
				}
				o.Allow &= channelPerms
				o.Deny &= channelPerms &^ o.Allow
				if mine != PAll { // nobody can hand out rights they do not have
					var before uint32
					if old != nil {
						before = old.Ov[k].Allow
					}
					o.Allow &= mine | before
				}
				c.Ov[k] = o
			}
		}
		if old != nil {
			c.kid = old.kid
		}
		st.Channels[c.ID] = c
		return true

	case *Role:
		if !community || !has(PManageRoles) || b.ID == "" || len(b.ID) > 24 {
			return false
		}
		old, top, mine := st.Roles[b.ID], st.top(who), st.base(who)
		if old == nil && len(st.Roles) >= maxRoles {
			return false
		}
		r := *b
		r.Name, r.Perms = clip(r.Name, 40), r.Perms&PAll
		if !okColor(r.Color) {
			r.Color = ""
		}
		if mine != PAll {
			var before uint32
			if old != nil {
				before = old.Perms
			}
			if (r.Perms^before)&^mine != 0 {
				return false
			}
		}
		if r.ID == everyone {
			r.Name, r.Pos, r.Hoist, r.Color = everyone, 0, false, ""
		} else {
			if old != nil && old.Pos >= top || r.Name == "" {
				return false
			}
			r.Pos = max(1, min(r.Pos, 1000000))
			if r.Pos >= top {
				r.Pos = max(1, top-1)
			}
		}
		st.Roles[r.ID] = &r
		return true

	case *bOrder:
		if !community {
			return false
		}
		if ev.Type == "ch.order" {
			if !has(PManageChannels) {
				return false
			}
			for _, o := range *b {
				c := st.Channels[o.ID]
				if c == nil {
					continue
				}
				n := *c
				n.Pos = o.Pos
				if p := st.Channels[o.Parent]; c.Type != ChCategory && (o.Parent == "" || p != nil && p.Type == ChCategory) {
					n.Parent = o.Parent
				}
				st.Channels[o.ID] = &n
			}
			return true
		}
		if !has(PManageRoles) {
			return false
		}
		top := st.top(who)
		for _, o := range *b {
			if r := st.Roles[o.ID]; r != nil && r.ID != everyone && r.Pos < top && o.Pos < top && o.Pos > 0 {
				n := *r
				n.Pos = o.Pos
				st.Roles[o.ID] = &n
			}
		}
		return true

	case *bID:
		switch ev.Type {
		case "ch.del":
			if !community || !has(PManageChannels) || st.Channels[b.ID] == nil {
				return false
			}
			delete(st.Channels, b.ID)
			for room, list := range st.lists {
				if ch, _ := splitRoom(room); ch == b.ID {
					for _, m := range list {
						delete(st.msgs, m.ID)
					}
					delete(st.lists, room)
				}
			}
			for id, t := range st.Threads {
				if t.Ch == b.ID {
					delete(st.Threads, id)
				}
			}
			for id, c := range st.Channels {
				if c.Parent == b.ID {
					n := *c
					n.Parent = ""
					st.Channels[id] = &n
				}
			}
			return true
		case "role.del":
			r := st.Roles[b.ID]
			if !community || !has(PManageRoles) || r == nil || r.ID == everyone || r.Pos >= st.top(who) {
				return false
			}
			delete(st.Roles, b.ID)
			for id, m := range st.Members {
				if i := indexOf(m.Roles, b.ID); i >= 0 {
					n := *m
					n.Roles = append(append([]string{}, m.Roles[:i]...), m.Roles[i+1:]...)
					st.Members[id] = &n
				}
			}
			return true
		case "emoji.del":
			e := st.Emojis[b.ID]
			if e == nil || !has(PManageEmoji) && e.By != who {
				return false
			}
			delete(st.Emojis, b.ID)
			return true
		case "inv.del":
			inv := st.Invites[b.ID]
			if inv == nil || !has(PManageSpace) && inv.By != who {
				return false
			}
			n := *inv
			n.Revoked = true
			st.Invites[b.ID] = &n
			return true
		}
		return st.applyExtra(s, ev, has)

	case *bThread, *Asset, *Automod, *Plan, *Bot:
		return st.applyExtra(s, ev, has)

	case *bKey:
		if b.Kid == "" || len(b.Kid) > 32 {
			return false
		}
		if ev.Type == "key" {
			if community && !has(PKick|PBan|PManageSpace) || !community && st.Members[who] == nil {
				return false
			}
			st.Kid, st.Stale, st.KeyAt, st.since = b.Kid, false, at, 0
			return true
		}
		c := st.Channels[b.Ch]
		if !community || c == nil || !has(PManageChannels|PManageRoles|PKick|PBan) {
			return false
		}
		n := *c
		n.kid = b.Kid
		st.Channels[b.Ch] = &n
		return true

	case *bJoin:
		inv := st.Invites[b.Inv]
		if !community || inv == nil || inv.Revoked || st.Bans[who] != nil || st.Members[who] != nil {
			return false
		}
		if inv.Exp > 0 && at > inv.Exp+10*60*1000 || inv.Max > 0 && inv.Uses >= inv.Max {
			return false
		}
		sig, err := b64.DecodeString(b.Sig)
		if err != nil || !Verify(b.Inv, "join", joinProof(s.ID, who), sig) {
			return false
		}
		n := *inv
		n.Uses++
		st.Invites[b.Inv] = &n
		st.enter(who, at)
		s.rejoined(who)
		st.notice(s, ev, "join", "")
		return true

	case *bInvite:
		if !community || !has(PInvite|PManageSpace) || !ValidUserID(b.Key) || st.Invites[b.Key] != nil || len(st.Invites) >= 1000 {
			return false
		}
		st.Invites[b.Key] = &Invite{Key: b.Key, By: who, At: at, Exp: b.Exp, Max: max(0, b.Max)}
		return true

	case *Emoji:
		if !community || !has(PManageEmoji) || b.ID == "" || len(b.ID) > 24 || len(st.Emojis) >= maxEmojis || !okImage(b.Data, 160<<10) || b.Data == "" {
			return false
		}
		name := strings.Map(func(r rune) rune {
			if r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
				return r
			}
			return -1
		}, b.Name)
		if len(name) < 2 || len(name) > 32 {
			return false
		}
		st.Emojis[b.ID] = &Emoji{ID: b.ID, Name: name, Data: b.Data, By: who}
		return true

	case *bUser:
		return st.applyUser(s, ev, b, community, has)
	}

	switch ev.Type {
	case "leave":
		if st.Members[who] == nil || community && who == st.Owner {
			return false
		}
		delete(st.Members, who)
		st.Stale = true
		if who == st.Owner { // a group passes to its oldest member
			st.Owner = ""
			var next *Member
			for _, m := range st.Members {
				if next == nil || m.order < next.order {
					next = m
				}
			}
			if next != nil {
				st.Owner = next.ID
			}
		}
		st.notice(s, ev, "leave", "")
		return true
	case "close":
		if who != st.Owner {
			return false
		}
		st.Closed = true
		return true
	}
	return false
}

func (st *State) applyUser(s *Space, ev *Event, b *bUser, community bool, has func(uint32) bool) bool {
	who, at := ev.Author, ev.TS
	if !ValidUserID(b.User) {
		return false
	}
	target := st.Members[b.User]
	switch ev.Type {
	case "add":
		if community || st.Kind == KindDM || st.Members[who] == nil || target != nil || len(st.Members) >= maxGroup {
			return false
		}
		st.enter(b.User, at)
		st.notice(s, ev, "add", b.User)
		return true
	case "kick", "ban":
		need := PKick
		if ev.Type == "ban" {
			need = PBan
		}
		if community {
			if !has(need) || target != nil && !st.outranks(who, b.User) || b.User == st.Owner {
				return false
			}
		} else if who != st.Owner || b.User == who || ev.Type == "ban" {
			return false
		}
		if target == nil && (ev.Type == "kick" || st.Bans[b.User] != nil) {
			return false
		}
		st.Stale = st.Stale || target != nil
		delete(st.Members, b.User)
		if ev.Type == "ban" {
			st.Bans[b.User] = &Ban{ID: b.User, By: who, Reason: clip(b.Reason, 300), At: at}
		}
		s.cutOff(ev, b)
		if target != nil {
			st.notice(s, ev, ev.Type, b.User)
		}
		return true
	case "unban":
		if !community || !has(PBan) || st.Bans[b.User] == nil {
			return false
		}
		delete(st.Bans, b.User)
		return true
	case "timeout":
		if !community || !has(PTimeout) || target == nil || !st.outranks(who, b.User) {
			return false
		}
		n := *target
		n.Timeout = min(b.Until, at+28*86400*1000)
		st.Members[b.User] = &n
		return true
	case "hush": // nobody hears them in the calls of the community until someone allows it again
		if !community || !has(PMuteMembers) || target == nil || !st.outranks(who, b.User) || target.Hush == (b.Until > 0) {
			return false
		}
		n := *target
		n.Hush = b.Until > 0
		st.Members[b.User] = &n
		return true
	case "roles":
		if !community || !has(PManageRoles) || target == nil {
			return false
		}
		top := st.top(who)
		keep := map[string]bool{}
		for _, id := range target.Roles { // roles above mine cannot be taken away
			if r := st.Roles[id]; r != nil && r.Pos >= top {
				keep[id] = true
			}
		}
		for _, id := range b.Roles {
			if r := st.Roles[id]; r != nil && id != everyone && r.Pos < top {
				keep[id] = true
			}
		}
		n := *target
		n.Roles = make([]string, 0, len(keep))
		for id := range keep {
			n.Roles = append(n.Roles, id)
		}
		sort.Strings(n.Roles)
		st.Members[b.User] = &n
		return true
	case "nick":
		if target == nil || !community {
			return false
		}
		if b.User == who && !has(PNick|PManageNicks) || b.User != who && !(has(PManageNicks) && st.outranks(who, b.User)) {
			return false
		}
		n := *target
		n.Nick = clip(b.Nick, 32)
		st.Members[b.User] = &n
		return true
	case "owner":
		if who != st.Owner || target == nil {
			return false
		}
		st.Owner = b.User
		return true
	}
	return false
}

func (st *State) enter(user string, at int64) {
	st.joins++
	st.Members[user] = &Member{ID: user, Joined: at, order: st.joins}
	st.Past[user] = true
}

// notice adds a system line such as "X joined" to the notices channel.
func (st *State) notice(s *Space, ev *Event, kind, target string) {
	ch := st.sysChannel()
	if ch == "" {
		return
	}
	st.insert(&Message{ID: ev.ID, Ch: ch, From: ev.Author, At: ev.when(), Kind: kind, Text: target, ev: ev})
}

func (st *State) sysChannel() string {
	if st.Kind != KindCommunity {
		return dmChannel
	}
	if st.Meta.Sys == "-" {
		return ""
	}
	if c := st.Channels[st.Meta.Sys]; c != nil && c.Type == ChText {
		return c.ID
	}
	var best *Channel
	for _, c := range st.Channels {
		if c.Type == ChText && !st.private(c) && (best == nil || st.channelLess(c, best)) {
			best = c
		}
	}
	if best == nil {
		return ""
	}
	return best.ID
}

// channelLess is the order used in the sidebar: loose channels first, then category by category.
func (st *State) channelLess(a, b *Channel) bool {
	pa, pb := -1, -1
	if p := st.Channels[a.Parent]; p != nil {
		pa = p.Pos
	}
	if p := st.Channels[b.Parent]; p != nil {
		pb = p.Pos
	}
	if pa != pb {
		return pa < pb
	}
	if a.Parent != b.Parent {
		return a.Parent < b.Parent
	}
	if a.Pos != b.Pos {
		return a.Pos < b.Pos
	}
	return a.ID < b.ID
}

// when is the time shown for an event. A clock that runs ahead is corrected with the arrival time.
func (ev *Event) when() int64 {
	if ev.rx > 0 && ev.TS > ev.rx+2*60*1000 {
		return ev.rx
	}
	return ev.TS
}

func (st *State) insert(m *Message) {
	room := m.room()
	list := st.lists[room]
	i := len(list)
	for i > 0 && m.less(list[i-1]) {
		i--
	}
	list = append(list, nil)
	copy(list[i+1:], list[i:])
	list[i] = m
	st.lists[room] = list
	st.msgs[m.ID] = m
	st.since++
	st.counted(m, 1)
}

func (st *State) remove(m *Message) {
	room := m.room()
	list := st.lists[room]
	i := sort.Search(len(list), func(i int) bool { return !list[i].less(m) })
	if i < len(list) && list[i] == m {
		st.lists[room] = append(list[:i:i], list[i+1:]...)
	}
	delete(st.msgs, m.ID)
	st.gone[m.ID], st.cleared[room] = true, true
	st.counted(m, -1)
}

func (st *State) applyMessage(s *Space, ev *Event) bool {
	who, at := ev.Author, ev.when()
	switch ev.Type {
	case "msg":
		if ev.val == nil { // erased
			st.gone[ev.ID] = true
			return false
		}
		b := ev.val.(*bMsg)
		c := st.Channels[b.Ch]
		if c == nil || c.Type == ChCategory || st.gone[ev.ID] || st.msgs[ev.ID] != nil {
			return false
		}
		need := PView | PSend
		if len(b.Files) > 0 {
			need |= PAttach
		}
		if !st.can(who, c, ev.TS, need) {
			return false
		}
		if c.TTL > 0 && time.Now().UnixMilli() > at+c.TTL*1000 {
			st.gone[ev.ID] = true
			return false
		}
		if b.Enc != nil {
			plain := s.openChannel(b.Ch, b.Kid, b.Enc)
			if plain == nil {
				return false // no key yet: it appears once someone hands it over
			}
			b = plain
		} else if st.private(c) && st.Kind == KindCommunity {
			return false // a private channel never carries readable text
		}
		mod := st.can(who, c, ev.TS, PManageMessages)
		if c.Slow > 0 && !mod {
			key := roomName(c.ID, b.Thread) + "|" + who
			if last := st.lastBy[key]; last > 0 && ev.TS-last < int64(c.Slow)*1000-1500 && ev.TS >= last {
				return false
			}
			st.lastBy[key] = ev.TS
		}
		if utf8.RuneCountInString(b.Text) > maxText || len(b.Files) > 10 || b.Text == "" && len(b.Files) == 0 && b.Poll == nil && b.Kind != "call" {
			return false
		}
		if b.Kind == "join" || b.Kind == "leave" || b.Kind == "add" || b.Kind == "kick" || b.Kind == "ban" || b.Kind == "pin" || b.Kind == "ttl" || b.Kind == "plan" {
			return false // reserved for real system lines
		}
		if b.Poll != nil && (len(b.Poll.Opts) < 2 || len(b.Poll.Opts) > 10) || b.Kind == AssetSticker && (len(b.Files) != 1 || b.Text != "") {
			return false
		}
		title := ""
		if b.Thread != "" {
			root, t := st.msgs[b.Thread], st.Threads[b.Thread]
			if st.Kind != KindCommunity || c.Type != ChText && c.Type != ChForum || len(b.Thread) > 32 || b.Kind == "call" ||
				root != nil && (root.Ch != c.ID || root.Thread != "") || t != nil && (t.Ch != c.ID || t.Closed && !mod) {
				return false
			}
		} else if c.Type == ChForum {
			if title = clip(oneLine(b.Title), maxTitle); title == "" || b.Kind != "" {
				return false
			}
		}
		botName := ""
		if b.Bot != "" {
			bot := st.bot(b.Bot, who, c.ID)
			if bot == nil {
				return false
			}
			botName = bot.Name
		}
		if rule := st.filter(who, c, ev.TS, b); rule != "" {
			st.hide(ev, c.ID, rule)
			return false
		}
		st.wrote(who, ev.TS)
		st.insert(&Message{ID: ev.ID, Ch: c.ID, From: who, At: at, Kind: b.Kind, Text: b.Text, Reply: b.Reply,
			Files: b.Files, Poll: b.Poll, Dur: b.Dur, NoPing: b.Ping != nil && !*b.Ping,
			Thread: b.Thread, Title: title, Previews: okPreviews(b.Previews, b.Text), Bot: b.Bot, BotName: botName, ev: ev})
		return true

	case "edit":
		b, _ := ev.val.(*bEdit)
		if b == nil {
			return false
		}
		m := st.msgs[b.ID]
		if m == nil || m.From != who || m.ev.Type != "msg" || m.Kind == "call" || m.editBy != nil && ev.before(m.editBy) {
			return false
		}
		text, bare := b.Text, b.Bare
		if b.Enc != nil {
			plain := s.openChannel(m.Ch, b.Kid, b.Enc)
			if plain == nil {
				return false
			}
			text, bare = plain.Text, plain.Bare
		} else if c := st.Channels[m.Ch]; c != nil && st.private(c) {
			return false
		}
		if utf8.RuneCountInString(text) > maxText || text == "" && len(m.Files) == 0 {
			return false
		}
		if a := st.Auto; a != nil && !st.can(who, st.Channels[m.Ch], ev.TS, PManageMessages) {
			if rule := a.reads(text); rule != "" {
				st.hide(ev, m.Ch, rule)
				return false
			}
		}
		n := *m
		n.Text, n.editBy = text, ev
		if text != m.Text {
			n.Edited = at
		}
		if n.Previews = okPreviews(m.Previews, text); bare {
			n.Previews = nil
		}
		st.replace(m, &n)
		return true

	case "del":
		b, _ := ev.val.(*bDel)
		if b == nil {
			return false
		}
		changed := false
		for i, id := range b.IDs {
			if i >= 200 {
				break
			}
			m := st.msgs[id]
			if m == nil || m.From != who && !st.can(who, st.Channels[m.Ch], ev.TS, PManageMessages) || st.Kind != KindCommunity && m.From != who {
				continue
			}
			st.remove(m)
			changed = true
		}
		return changed

	case "react":
		b, _ := ev.val.(*bReact)
		if b == nil || b.Emoji == "" || len(b.Emoji) > 64 {
			return false
		}
		m := st.msgs[b.ID]
		if m == nil || !st.can(who, st.Channels[m.Ch], ev.TS, PView|PReact) {
			return false
		}
		if m.Poll != nil && strings.HasPrefix(b.Emoji, "poll:") && m.Poll.Until > 0 && ev.TS > m.Poll.Until {
			return false
		}
		n := *m
		n.React = react(m.React, b.Emoji, who, b.On)
		if b.On && m.Poll != nil && !m.Poll.Multi && strings.HasPrefix(b.Emoji, "poll:") {
			for _, r := range m.React {
				if r.E != b.Emoji && strings.HasPrefix(r.E, "poll:") {
					n.React = react(n.React, r.E, who, false)
				}
			}
		}
		st.replace(m, &n)
		return true

	case "pin":
		b, _ := ev.val.(*bPin)
		if b == nil {
			return false
		}
		m := st.msgs[b.ID]
		if m == nil || m.Pinned == b.On || !st.can(who, st.Channels[m.Ch], ev.TS, PPin) && !st.can(who, st.Channels[m.Ch], ev.TS, PManageMessages) {
			return false
		}
		n := *m
		n.Pinned = b.On
		st.replace(m, &n)
		if b.On && !(m.Thread == "" && st.forum(m.Ch)) {
			st.insert(&Message{ID: ev.ID, Ch: m.Ch, Thread: m.Thread, From: who, At: at, Kind: "pin", Text: m.ID, ev: ev})
		}
		return true

	case "plan.go":
		b, _ := ev.val.(*bGo)
		return b != nil && st.goes(ev, b)
	}
	return false
}

// deleteOwn takes away only what its author wrote.
func (st *State) deleteOwn(ev *Event) (changed bool) {
	b, _ := ev.val.(*bDel)
	if b == nil {
		return false
	}
	for i, id := range b.IDs {
		if m := st.msgs[id]; i < 200 && m != nil && m.From == ev.Author {
			st.remove(m)
			changed = true
		}
	}
	return changed
}

func (st *State) replace(old, n *Message) {
	st.msgs[n.ID] = n
	list := st.lists[n.room()]
	i := sort.Search(len(list), func(i int) bool { return !list[i].less(old) })
	if i < len(list) && list[i] == old {
		list[i] = n
	}
}

func react(list []Reaction, emoji, who string, on bool) []Reaction {
	out := make([]Reaction, 0, len(list)+1)
	found := false
	for _, r := range list {
		if r.E != emoji {
			out = append(out, r)
			continue
		}
		found = true
		users := make([]string, 0, len(r.U)+1)
		for _, u := range r.U {
			if u != who {
				users = append(users, u)
			}
		}
		if on {
			users = append(users, who)
		}
		if len(users) > 0 {
			out = append(out, Reaction{emoji, users})
		}
	}
	if !found && on && len(out) < 60 {
		out = append(out, Reaction{emoji, []string{who}})
	}
	return out
}

func indexOf(list []string, v string) int {
	for i, x := range list {
		if x == v {
			return i
		}
	}
	return -1
}

// newInviteKey makes the one-purpose key an invite carries.
func newInviteKey() (pub string, seed []byte) {
	seed = randBytes(ed25519.SeedSize)
	return hex.EncodeToString(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)), seed
}

func inviteFromSeed(seed []byte) (*Identity, error) { return IdentityFromSeed(seed) }
