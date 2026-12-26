package core

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"hash/fnv"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Views are what the interface sees. Pictures are given as paths served from memory, so the same
// image is not sent again with every change.

type ChannelView struct {
	Channel
	Perms   uint32 `json:"perms"`
	Private bool   `json:"private,omitempty"`
	Locked  bool   `json:"locked,omitempty"` // allowed to read but still without the key
	N       int    `json:"n,omitempty"`
	Pings   int    `json:"pings,omitempty"`
	Last    int64  `json:"last,omitempty"`
	Notify  string `json:"notify,omitempty"`

	Threads []*ThreadView `json:"threads,omitempty"` // the ones we follow
}

type EmojiView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	By   string `json:"by"`
}

type SpaceView struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"`
	Name     string         `json:"name"`
	Icon     string         `json:"icon,omitempty"`
	Banner   string         `json:"banner,omitempty"`
	Desc     string         `json:"desc,omitempty"`
	Rules    string         `json:"rules,omitempty"`
	Color    string         `json:"color,omitempty"`
	Owner    string         `json:"owner,omitempty"`
	Public   bool           `json:"public,omitempty"`
	Sys      string         `json:"sys,omitempty"`
	Peer     string         `json:"peer,omitempty"`
	Joining  string         `json:"joining,omitempty"` // "waiting" or why it is stuck
	Request  bool           `json:"request,omitempty"`
	Hidden   bool           `json:"hidden,omitempty"`
	Perms    uint32         `json:"perms"`
	Channels []*ChannelView `json:"channels"`
	Roles    []*Role        `json:"roles"`
	Members  []*Member      `json:"members"`
	Emojis   []EmojiView    `json:"emojis,omitempty"`
	Mute     int64          `json:"mute,omitempty"`
	Notify   string         `json:"notify,omitempty"`
	Last     int64          `json:"last"`
	Preview  string         `json:"preview,omitempty"`
	Acked    uint64         `json:"acked"`
	Created  int64          `json:"created,omitempty"`
	Nodes    []string       `json:"nodes,omitempty"` // always-on nodes that keep the sealed log

	Assets []*Asset `json:"assets,omitempty"`
	Plans  []*Plan  `json:"plans,omitempty"`
	Bots   []*Bot   `json:"bots,omitempty"`
	Auto   *Automod `json:"auto,omitempty"`
}

type UserView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Tag      string `json:"tag"`
	Avatar   string `json:"avatar,omitempty"`
	Banner   string `json:"banner,omitempty"`
	Bio      string `json:"bio,omitempty"`
	Color    string `json:"color,omitempty"`
	Pronouns string `json:"pronouns,omitempty"`
	Status   string `json:"status"` // online, idle, dnd, offline (invisible only for ourselves)
	Text     string `json:"text,omitempty"`
	Link     string `json:"link,omitempty"` // how we are connected right now: lan, net, tor, bt, mesh
	Seen     int64  `json:"seen,omitempty"`
}

type FriendView struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Since int64  `json:"since"`
	Note  string `json:"note,omitempty"`
	Msg   string `json:"msg,omitempty"`
	Sure  int64  `json:"sure,omitempty"`
}

type LinkView struct {
	User    string `json:"user"`
	Device  string `json:"device,omitempty"`
	Kind    string `json:"kind"`
	Since   int64  `json:"since"`
	RTT     int64  `json:"rtt"`
	Inbound bool   `json:"inbound"`
}

type NetView struct {
	Port    int        `json:"port"`
	Links   []LinkView `json:"links"`
	Around  int        `json:"around"` // people reachable through others
	Mail    int        `json:"mail"`   // sealed messages kept for friends who are away
	Pending int        `json:"pending"`
	Near    int        `json:"near"` // neighbours we do not know, only for passing sealed packets
	Kept    int        `json:"kept"` // sealed files kept for others
	KeptB   int64      `json:"keptBytes"`
	Sent    int        `json:"relayed"` // packets passed on, and how many copies were saved
	Saved   int        `json:"saved"`
}

// Snapshot is everything the interface needs to start.
type Snapshot struct {
	Seq      uint64             `json:"seq"` // last event already included
	Me       *UserView          `json:"me"`
	Spaces   []*SpaceView       `json:"spaces"`
	Rail     []string           `json:"rail"`
	Folders  []json.RawMessage  `json:"folders"`
	Users    []*UserView        `json:"users"`
	Friends  []FriendView       `json:"friends"`
	Net      NetView            `json:"net"`
	Policy   string             `json:"policy"`
	Voice    map[string]any     `json:"voice"`
	Boards   []*Board           `json:"boards"`
	Files    map[string]float64 `json:"files"`
	Profile  Profile            `json:"profile"`
	NeedName bool               `json:"needName"`
	Nodes    []NodeView         `json:"nodes"`
}

func stamp(s string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return strconv.FormatUint(uint64(h.Sum32()), 36)
}

func (e *Engine) spaceView(id string) *SpaceView {
	en := e.entries[id]
	if en == nil {
		return nil
	}
	s := e.spaces[id]
	v := &SpaceView{ID: id, Kind: en.Kind, Peer: en.Peer, Mute: en.Mute, Notify: en.Notify, Hidden: en.Hidden,
		Request: e.people.requests[id], Channels: []*ChannelView{}, Roles: []*Role{}, Members: []*Member{}, Created: en.Added}
	if en.Joining != nil {
		v.Name, v.Joining = en.Joining.Name, "waiting"
		if en.Joining.Error != "" {
			v.Joining = en.Joining.Error
		}
		if s != nil {
			v.Joining = "syncing"
			v.Icon = e.iconURL(s)
		}
		return v
	}
	if s == nil || s.st.Closed {
		return nil
	}
	if en.Fresh {
		v.Name, v.Joining, v.Icon = s.st.Meta.Name, "syncing", e.iconURL(s)
		return v
	}
	st := s.st
	m := st.Meta
	v.Name, v.Desc, v.Rules, v.Color, v.Public, v.Sys, v.Owner = m.Name, m.Desc, m.Rules, m.Color, m.Public, m.Sys, st.Owner
	v.Icon = e.iconURL(s)
	for _, n := range m.Nodes {
		v.Nodes = append(v.Nodes, n.User)
	}
	if m.Banner != "" {
		v.Banner = "/x/banner/" + id + "?v=" + stamp(m.Banner)
	}
	v.Perms = st.base(e.me)
	threads := e.threadsShown(s)
	v.Acked = e.acked[id][s.device]
	for cid, c := range st.Channels {
		p := st.permsAt(e.me, c, time.Now().UnixMilli())
		if p&PView == 0 && c.Type != ChCategory {
			continue
		}
		cv := &ChannelView{Channel: *c, Perms: p, Private: st.private(c), Notify: en.ChMute[cid], Threads: threads[cid]}
		if c.Type != ChCategory {
			u := e.unread(s, cid)
			cv.N, cv.Pings, cv.Last = u.N, u.Pings, u.Last
			cv.Locked = cv.Private && c.kid != "" && s.chKeys[cid][c.kid] == nil
			if u.Last > v.Last {
				v.Last = u.Last
			}
		}
		v.Channels = append(v.Channels, cv)
	}
	sort.Slice(v.Channels, func(i, j int) bool { return st.channelLess(&v.Channels[i].Channel, &v.Channels[j].Channel) })
	for _, r := range st.Roles {
		v.Roles = append(v.Roles, r)
	}
	sort.Slice(v.Roles, func(i, j int) bool {
		if v.Roles[i].Pos != v.Roles[j].Pos {
			return v.Roles[i].Pos > v.Roles[j].Pos
		}
		return v.Roles[i].ID < v.Roles[j].ID
	})
	for _, m := range st.Members {
		v.Members = append(v.Members, m)
	}
	sort.Slice(v.Members, func(i, j int) bool { return v.Members[i].order < v.Members[j].order })
	for _, em := range st.Emojis {
		v.Emojis = append(v.Emojis, EmojiView{em.ID, em.Name, "/x/emoji/" + id + "/" + em.ID, em.By})
	}
	sort.Slice(v.Emojis, func(i, j int) bool { return v.Emojis[i].Name < v.Emojis[j].Name })
	for _, a := range st.Assets {
		v.Assets = append(v.Assets, a)
	}
	sort.Slice(v.Assets, func(i, j int) bool {
		if v.Assets[i].Name != v.Assets[j].Name {
			return v.Assets[i].Name < v.Assets[j].Name
		}
		return v.Assets[i].ID < v.Assets[j].ID
	})
	for _, b := range st.Bots {
		if st.Members[b.By] != nil {
			n := *b
			if b.Icon != "" {
				n.Icon = "/x/bot/" + id + "/" + b.ID + "?v=" + stamp(b.Icon)
			}
			v.Bots = append(v.Bots, &n)
		}
	}
	sort.Slice(v.Bots, func(i, j int) bool { return v.Bots[i].Name+v.Bots[i].ID < v.Bots[j].Name+v.Bots[j].ID })
	v.Plans, v.Auto = st.sortedPlans(time.Now().UnixMilli()), st.Auto
	if s.Kind != KindCommunity {
		if list := st.lists[dmChannel]; len(list) > 0 {
			for i := len(list) - 1; i >= 0; i-- {
				if m := list[i]; m.Text != "" && (m.Kind == "" || m.Kind == "me" || m.Kind == "roll") {
					v.Preview = clip(oneLine(m.Text), 80)
				} else if len(m.Files) > 0 {
					if v.Preview = m.Files[0].Name; m.Files[0].Voice {
						v.Preview = "\x01" // the interface says it in its language
					}
				} else if m.Poll != nil {
					v.Preview = clip(oneLine(m.Poll.Q), 80)
				} else {
					continue // notices are not part of what was said
				}
				break
			}
		}
		if v.Last == 0 {
			v.Last = en.Added
		}
	}
	return v
}

func (e *Engine) iconURL(s *Space) string {
	if s.st.Meta.Icon == "" {
		return ""
	}
	return "/x/icon/" + s.ID + "?v=" + stamp(s.st.Meta.Icon)
}

func (e *Engine) userView(user string) *UserView {
	v := &UserView{ID: user, Tag: ShortTag(user), Status: "offline"}
	var p Profile
	if user == e.me {
		p, v.Status, v.Text = e.people.me, e.shownStatus(), e.people.text
		if v.Status == "idle" && e.people.status == "online" { // busy in another device
			if x := e.people.known[e.me]; x != nil && x.status == "online" {
				v.Status = "online"
			}
		}
	} else if x := e.people.known[user]; x != nil {
		p, v.Seen, v.Text = x.profile, x.Seen, x.text
		if x.status != "" {
			v.Status = x.status
			v.Link = "mesh"
		}
		if l := e.node.LinkTo(user); l != nil {
			v.Link = l.Kind
		}
	}
	v.Name, v.Bio, v.Color, v.Pronouns = p.Name, p.Bio, p.Color, p.Pronouns
	if v.Name == "" {
		v.Name = "Anon-" + v.Tag
	}
	if p.Avatar != "" {
		v.Avatar = "/x/avatar/" + user + "?v=" + stamp(p.Avatar)
	}
	if p.Banner != "" {
		v.Banner = "/x/cover/" + user + "?v=" + stamp(p.Banner)
	}
	return v
}

func (e *Engine) friendViews() []FriendView {
	out := make([]FriendView, 0, len(e.people.friends))
	for u, f := range e.people.friends {
		out = append(out, FriendView{u, f.State, f.Since, f.Note, f.Msg, f.Sure})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (e *Engine) netView() NetView {
	v := NetView{Port: e.Port(), Links: []LinkView{}, Mail: len(e.people.mail), Pending: len(e.people.outbox),
		Near: e.node.Neighbours(), Kept: len(e.depot), KeptB: e.depotUsed()}
	v.Sent, v.Saved = e.node.traffic()
	for _, l := range e.node.Links() {
		v.Links = append(v.Links, LinkView{l.Peer, l.Device, l.Kind, l.Since.UnixMilli(), l.rtt.Load(), l.Inbound})
	}
	for u, x := range e.people.known {
		if x.status != "" && u != e.me && e.node.LinkTo(u) == nil {
			v.Around++
		}
	}
	return v
}

func (e *Engine) netTouched() {
	if !e.once("net", 300*time.Millisecond) {
		if _, ok := e.asked["net.later"]; !ok {
			e.asked["net.later"] = time.Now()
			time.AfterFunc(350*time.Millisecond, func() {
				e.mu.Lock()
				defer e.mu.Unlock()
				delete(e.asked, "net.later")
				if !e.closed {
					e.emit("net", e.netView())
				}
			})
		}
		return
	}
	e.emit("net", e.netView())
}

func (e *Engine) Net() NetView {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.netView()
}

func (e *Engine) Linked(user string) bool { return e.node.LinkTo(user) != nil }

// LinkedAround are the addresses of those we are linked to in the local network.
func (e *Engine) LinkedAround() (out []string) {
	e.node.mu.Lock()
	defer e.node.mu.Unlock()
	for _, list := range e.node.links {
		for _, l := range list {
			if l.Kind == KindLAN {
				if host, _, err := net.SplitHostPort(l.conn.RemoteAddr().String()); err == nil {
					out = append(out, host)
				}
			}
		}
	}
	return out
}

// Snapshot collects the whole state for a starting interface.
func (e *Engine) Snapshot() *Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := &Snapshot{Me: e.userView(e.me), Spaces: []*SpaceView{}, Rail: append([]string{}, e.rail...), Folders: e.folders,
		Users: []*UserView{}, Friends: e.friendViews(), Net: e.netView(), Policy: e.people.policy, Voice: e.voiceViews(),
		Boards: e.boardViews(), Files: e.files.progress(), Profile: e.people.me, NeedName: e.people.prof == nil, Nodes: e.nodeViews()}
	e.outMu.Lock()
	out.Seq = e.outN
	e.outMu.Unlock()
	for id := range e.entries {
		if v := e.spaceView(id); v != nil {
			out.Spaces = append(out.Spaces, v)
		}
	}
	sort.Slice(out.Spaces, func(i, j int) bool { return out.Spaces[i].ID < out.Spaces[j].ID })
	for u := range e.relevant() {
		if u != e.me {
			out.Users = append(out.Users, e.userView(u))
		}
	}
	sort.Slice(out.Users, func(i, j int) bool { return out.Users[i].ID < out.Users[j].ID })
	return out
}

func (e *Engine) User(user string) *UserView {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.userView(user)
}

// SetRail saves the order of the communities and their folders.
func (e *Engine) SetRail(rail []string, folders []json.RawMessage) {
	e.mu.Lock()
	defer e.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, id := range rail {
		if en := e.entries[id]; en != nil && en.Kind == KindCommunity && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range e.rail {
		if !seen[id] {
			out = append(out, id)
		}
	}
	e.rail = out
	if len(folders) <= 100 {
		e.folders = folders
	}
	e.saveSoon()
}

type InviteView struct {
	Invite
	Uses int `json:"uses"`
}

// Admin gathers what only the settings of a community show.
type Admin struct {
	Invites []*Invite `json:"invites"`
	Bans    []*Ban    `json:"bans"`
	Audit   []Audit   `json:"audit"`
}

type Audit struct {
	ID   string          `json:"id"`
	At   int64           `json:"at"`
	By   string          `json:"by"`
	Type string          `json:"type"`
	Body json.RawMessage `json:"body,omitempty"`
}

func (e *Engine) Admin(id string) (*Admin, error) {
	out := &Admin{Invites: []*Invite{}, Bans: []*Ban{}, Audit: []Audit{}}
	err := e.with(id, 0, func(s *Space) error {
		p := s.st.base(e.me)
		for _, inv := range s.st.Invites {
			if !inv.Revoked && (p&PManageSpace != 0 || inv.By == e.me) {
				out.Invites = append(out.Invites, inv)
			}
		}
		sort.Slice(out.Invites, func(i, j int) bool { return out.Invites[i].At > out.Invites[j].At })
		if p&PBan != 0 {
			for _, b := range s.st.Bans {
				out.Bans = append(out.Bans, b)
			}
			sort.Slice(out.Bans, func(i, j int) bool { return out.Bans[i].At > out.Bans[j].At })
		}
		if p&(PManageSpace|PManageRoles|PKick|PBan) == 0 {
			return nil
		}
		for _, h := range s.st.hidden { // what the filters kept out
			a := Audit{ID: h.ID, At: h.At, By: h.Who, Type: "filter"}
			a.Body, _ = json.Marshal(map[string]string{"rule": h.Rule, "ch": h.Ch})
			out.Audit = append(out.Audit, a)
		}
		for i := len(s.order) - 1; i >= 0 && len(out.Audit) < 500+len(s.st.hidden); i-- {
			ev := s.order[i]
			if ev.void || ev.Type == "msg" || ev.Type == "edit" || ev.Type == "react" || ev.Type == "key" || ev.Type == "ch.key" || ev.Type == "plan.go" ||
				ev.Type == "del" && !s.deletedOthers(ev) {
				continue
			}
			a := Audit{ID: ev.ID, At: ev.when(), By: ev.Author, Type: ev.Type}
			if len(ev.body) < 4000 && ev.Type != "join" && ev.Type != "meta" {
				a.Body = ev.body
			} else if m, ok := ev.val.(*bMeta); ok { // without pictures
				c := *m
				c.Icon, c.Banner, c.Door, c.Nodes = nil, nil, nil, nil
				a.Body, _ = json.Marshal(c)
			}
			out.Audit = append(out.Audit, a)
		}
		sort.SliceStable(out.Audit, func(i, j int) bool { return out.Audit[i].At > out.Audit[j].At })
		return nil
	})
	return out, err
}

func (s *Space) deletedOthers(del *Event) bool {
	b, _ := del.val.(*bDel)
	if b == nil {
		return false
	}
	for _, id := range b.IDs {
		for i := len(s.order) - 1; i >= 0; i-- {
			if s.order[i].ID == id {
				return s.order[i].Author != del.Author
			}
		}
	}
	return false
}

// Picture resolves the image paths used in the views: icon, banner, avatar, cover and emoji.
func (e *Engine) Picture(kind, id, sub string) (mime string, data []byte, err error) {
	e.mu.Lock()
	src := ""
	switch kind {
	case "icon", "banner", "emoji", "bot":
		if s := e.spaces[id]; s != nil {
			switch kind {
			case "icon":
				src = s.st.Meta.Icon
			case "banner":
				src = s.st.Meta.Banner
			case "emoji":
				if em := s.st.Emojis[sub]; em != nil {
					src = em.Data
				}
			case "bot":
				if b := s.st.Bots[sub]; b != nil {
					src = b.Icon
				}
			}
		}
	case "avatar", "cover":
		p := e.people.me
		if id != e.me {
			p = Profile{}
			if x := e.people.known[id]; x != nil {
				p = x.profile
			}
		}
		src = p.Avatar
		if kind == "cover" {
			src = p.Banner
		}
	case "board":
		if b := e.boards[id]; b != nil {
			src = b.Icon
		}
	}
	e.mu.Unlock()
	head, body, ok := strings.Cut(src, ";base64,")
	if !ok || !strings.HasPrefix(head, "data:image/") {
		return "", nil, errors.New("not_found")
	}
	data, err = base64.StdEncoding.DecodeString(body)
	return strings.TrimPrefix(head, "data:"), data, err
}
