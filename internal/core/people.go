package core

import (
	"encoding/json"
	"errors"
	"math/rand"
	"net"
	"sort"
	"strings"
	"time"
)

// Profile is what a person tells others about themselves. It is signed and travels from friend to
// friend, so it can be seen while its owner is offline.
type Profile struct {
	Name     string `json:"name"`
	Avatar   string `json:"avatar,omitempty"`
	Banner   string `json:"banner,omitempty"`
	Bio      string `json:"bio,omitempty"`
	Color    string `json:"color,omitempty"`
	Pronouns string `json:"pronouns,omitempty"`
}

// deviceCard says how to reach and write to one device of a person. It never carries an internet
// address: only friends get that, and only from us directly.
type deviceCard struct {
	Dev    string     `json:"dev"`
	Onion  string     `json:"o,omitempty"`
	Key    *preKeyPub `json:"k,omitempty"`
	Beacon []byte     `json:"b,omitempty"`
	Nodes  []PeerHint `json:"nd,omitempty"` // always-on nodes that keep things for this person
	Gone   bool       `json:"gone,omitempty"`
}

type device struct {
	signed *Signed
	card   deviceCard
	lan    string // seen on the local network
	bt     string
	net    string // told by a friend
	rid    routeID
	talked bool  // they know we exist
	saidAt int64 // time of their last announcement
	status string
	text   string
	fresh  time.Time
}

type presence struct {
	Status string `json:"st"` // online, idle, dnd; empty means goodbye
	Text   string `json:"tx,omitempty"`
	Prof   int64  `json:"p,omitempty"` // versions of my cards
	Card   int64  `json:"a,omitempty"`
}

// cardVersion tells which cards of someone we have.
type cardVersion struct {
	P int64            `json:"p,omitempty"`
	D map[string]int64 `json:"d,omitempty"`
}

type Friend struct {
	State string `json:"state"` // friend, in, out, blocked
	Since int64  `json:"since"`
	Note  string `json:"note,omitempty"`
	Msg   string `json:"msg,omitempty"`
	Sure  int64  `json:"sure,omitempty"` // when we checked in person that it is really them
}

type person struct {
	Prof *Signed            `json:"prof,omitempty"`
	Addr *Signed            `json:"addr,omitempty"` // card of version 2.0, useful until they update
	Devs map[string]*Signed `json:"devs,omitempty"`
	Hint PeerHint           `json:"-"`
	Seen int64              `json:"seen,omitempty"` // last time they were around

	profile Profile
	devs    map[string]*device
	status  string
	text    string
	fresh   time.Time
}

type outItem struct {
	ID   string          `json:"id"`
	To   string          `json:"to"`
	T    string          `json:"t"`
	B    json.RawMessage `json:"b"`
	Exp  int64           `json:"exp"`
	next time.Time
	hops int
}

type mailItem struct {
	ID   string `json:"id"`
	To   string `json:"to"`
	From string `json:"from"` // who asked us to carry it
	Exp  int64  `json:"exp"`
	Data []byte `json:"d"`
	next time.Time
}

type people struct {
	away     bool
	known    map[string]*person
	friends  map[string]*Friend
	outbox   []*outItem
	mail     []*mailItem
	done     []string // posts already handled
	me       Profile
	prof     *Signed
	card     *Signed // of this device
	mine     deviceCard
	status   string
	text     string
	policy   string // who may write to me: all, members, friends
	saveAt   time.Time
	presAt   time.Time
	beats    int
	requests map[string]bool // conversations started by strangers
	absent   map[string]*absence
}

// absence keeps us from flooding the mesh for someone who does not answer.
type absence struct {
	n    int
	next time.Time
}

type peopleDoc struct {
	Me       Profile             `json:"me"`
	Prof     *Signed             `json:"prof,omitempty"`
	Card     *Signed             `json:"card,omitempty"`
	Status   string              `json:"status"`
	Text     string              `json:"text,omitempty"`
	Policy   string              `json:"policy,omitempty"`
	Friends  map[string]*Friend  `json:"friends"`
	Known    map[string]*person  `json:"known"`
	Hints    map[string]PeerHint `json:"hints,omitempty"`
	Outbox   []*outItem          `json:"outbox,omitempty"`
	Mail     []*mailItem         `json:"mail,omitempty"`
	Done     []string            `json:"done,omitempty"`
	Requests map[string]bool     `json:"requests,omitempty"`
}

func (e *Engine) loadPeople() error {
	var doc peopleDoc
	if _, err := e.cfg.Store.LoadDoc("people", &doc); err != nil {
		return err
	}
	p := &e.people
	p.known, p.friends, p.requests, p.absent = doc.Known, doc.Friends, doc.Requests, map[string]*absence{}
	if p.known == nil {
		p.known = map[string]*person{}
	}
	if p.friends == nil {
		p.friends = map[string]*Friend{}
	}
	if p.requests == nil {
		p.requests = map[string]bool{}
	}
	for u, x := range p.known {
		x.Hint = doc.Hints[u]
		x.read()
	}
	p.me, p.prof, p.card, p.status, p.text, p.policy = doc.Me, doc.Prof, doc.Card, doc.Status, doc.Text, doc.Policy
	if p.card != nil && p.card.D != e.dev { // restored from a backup
		p.card = nil
	}
	if p.card != nil {
		_ = json.Unmarshal(p.card.B, &p.mine)
	}
	p.outbox, p.mail, p.done = doc.Outbox, doc.Mail, doc.Done
	if p.status == "" {
		p.status = "online"
	}
	if p.policy == "" {
		p.policy = "members"
	}
	return nil
}

func (e *Engine) savePeople() {
	p := &e.people
	p.saveAt = time.Time{}
	doc := peopleDoc{Me: p.me, Prof: p.prof, Card: p.card, Status: p.status, Text: p.text, Policy: p.policy, Friends: p.friends,
		Known: map[string]*person{}, Hints: map[string]PeerHint{}, Outbox: p.outbox, Mail: p.mail, Done: p.done, Requests: p.requests}
	keep := e.relevant()
	for u, x := range p.known {
		if keep[u] {
			doc.Known[u] = x
			if x.Hint != (PeerHint{}) {
				doc.Hints[u] = x.Hint
			}
		}
	}
	if err := e.cfg.Store.SaveDoc("people", &doc); err != nil {
		e.emit("error", map[string]string{"code": "save_failed", "detail": err.Error()})
	}
	e.accountChanged()
}

func (e *Engine) peopleSoon() { e.peopleWithin(1200 * time.Millisecond) }

func (e *Engine) peopleWithin(d time.Duration) {
	if at := time.Now().Add(d); e.people.saveAt.IsZero() || at.Before(e.people.saveAt) {
		e.people.saveAt = at
	}
}

// relevant lists everyone we share something with.
func (e *Engine) relevant() map[string]bool {
	out := map[string]bool{e.me: true}
	for u := range e.people.friends {
		out[u] = true
	}
	for _, s := range e.spaces {
		for u := range s.st.Members {
			out[u] = true
		}
		for _, n := range s.st.Meta.Nodes {
			out[n.User] = true
		}
	}
	for _, n := range e.nodes {
		out[n.User] = true
	}
	for u := range e.keeper.users {
		out[u] = true
	}
	return out
}

func (e *Engine) person(user string) *person {
	x := e.people.known[user]
	if x == nil {
		x = &person{devs: map[string]*device{}}
		e.people.known[user] = x
	}
	return x
}

func (x *person) device(dev string) *device {
	d := x.devs[dev]
	if d == nil {
		d = &device{}
		if len(x.devs) < 4*maxDevices {
			x.devs[dev] = d
		}
	}
	return d
}

// route is where the packets of one device come from.
func (e *Engine) route(at string) (rid routeID) {
	if x := e.people.known[userOf(at)]; x != nil {
		if d := x.devs[deviceOf(at)]; d != nil {
			return d.rid
		}
	}
	return
}

func (x *person) read() {
	if x.Prof != nil {
		x.profile = Profile{}
		_ = json.Unmarshal(x.Prof.B, &x.profile)
	}
	if x.devs == nil {
		x.devs = map[string]*device{}
	}
	for dev, m := range x.Devs {
		d := x.device(dev)
		d.signed, d.card = m, deviceCard{}
		_ = json.Unmarshal(m.B, &d.card)
	}
}

func (x *person) version() (v cardVersion) {
	if x == nil {
		return
	}
	if x.Prof != nil {
		v.P = x.Prof.TS
	}
	v.D = map[string]int64{}
	for dev, m := range x.Devs {
		v.D[dev] = m.TS
	}
	return
}

// newer tells whether v has something that o lacks.
func (v cardVersion) newer(o cardVersion) bool {
	if v.P > o.P {
		return true
	}
	for dev, ts := range v.D {
		if ts > o.D[dev] {
			return true
		}
	}
	return false
}

func appendPoint(list []Endpoint, ep Endpoint) []Endpoint {
	if ep.Addr == "" {
		return list
	}
	for _, o := range list {
		if o == ep {
			return list
		}
	}
	return append(list, ep)
}

func (d *device) points() (out []Endpoint) {
	out = appendPoint(out, Endpoint{KindLAN, d.lan})
	out = appendPoint(out, Endpoint{KindNet, d.net})
	if d.card.Onion != "" {
		out = appendPoint(out, Endpoint{KindTor, d.card.Onion + ".onion:80"})
	}
	return appendPoint(out, Endpoint{KindBT, d.bt})
}

// oldPoints are the ways to reach someone that are not tied to a device: their code, or version 2.0.
func (x *person) oldPoints() (out []Endpoint) {
	if x.Addr != nil {
		var a struct {
			Onion string `json:"o"`
		}
		if json.Unmarshal(x.Addr.B, &a) == nil && a.Onion != "" {
			out = appendPoint(out, Endpoint{KindTor, a.Onion + ".onion:80"})
		}
	}
	for _, p := range x.Hint.points() {
		out = appendPoint(out, p)
	}
	return out
}

// targets says who we want to be linked with: friends first, then a few people of every space.
func (e *Engine) targets() []Target {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	want := map[string]int{}
	if len(e.people.known) > 0 && e.people.known[e.me] != nil {
		want[e.me] = 70 // our other devices
	}
	for _, n := range e.nodes {
		want[n.User] = 65
		e.person(n.User).Hint = n.hint()
	}
	for u, f := range e.people.friends {
		if f.State == "friend" {
			want[u] = 50
		} else if f.State == "out" {
			want[u] = 40
		}
	}
	for _, it := range e.people.outbox {
		want[it.To] = max(want[it.To], 45)
	}
	for u := range want { // whoever keeps things for the people we write to
		if x := e.people.known[u]; x != nil && u != e.me && e.owes(u) {
			for _, d := range x.devs {
				for _, n := range d.card.Nodes {
					if ValidUserID(n.User) && want[n.User] == 0 {
						want[n.User] = 38
						e.person(n.User).Hint = n
					}
				}
			}
		}
	}
	for id, s := range e.spaces {
		en := e.entries[id]
		if en == nil {
			continue
		}
		if s.Kind == KindDM {
			if !en.Hidden {
				want[s.Peer] = max(want[s.Peer], 30)
			}
			continue
		}
		for _, n := range s.st.Meta.Nodes {
			if ValidUserID(n.User) {
				want[n.User] = max(want[n.User], 48)
				e.person(n.User).Hint = n
			}
		}
		linked := 0
		for u := range s.st.Members {
			if u != e.me && e.node.LinkTo(u) != nil {
				linked++
			}
		}
		if linked >= 6 {
			continue
		}
		var list []string
		for u := range s.st.Members {
			if u != e.me && want[u] == 0 {
				list = append(list, u)
			}
		}
		sort.Slice(list, func(i, j int) bool { // whoever was around most recently
			a, b := e.people.known[list[i]], e.people.known[list[j]]
			var sa, sb int64
			if a != nil {
				sa = a.Seen
			}
			if b != nil {
				sb = b.Seen
			}
			if sa != sb {
				return sa > sb
			}
			return list[i] < list[j]
		})
		for i, u := range list {
			if i < 14 {
				want[u] = 20 - i
			}
		}
	}
	for _, en := range e.entries {
		if en.Joining != nil {
			if c, err := ParseInviteCode(en.Joining.Code); err == nil {
				for _, p := range c.Peers {
					want[p.User] = 60
					e.person(p.User).Hint = p
				}
			}
		}
	}
	e.callTargets(want)
	out := make([]Target, 0, len(want))
	for u, prio := range want {
		if f := e.people.friends[u]; f != nil && f.State == "blocked" {
			continue
		}
		x := e.people.known[u]
		if x == nil {
			continue
		}
		if time.Since(x.fresh) < 3*time.Minute {
			prio += 5
		}
		// One of the devices of a fellow member is enough; friends and ourselves need all of them.
		all := prio >= 30
		cards := 0
		for dev, d := range x.devs {
			if d.signed == nil || d.card.Gone || u == e.me && dev == e.dev {
				continue
			}
			cards++
			if !all && e.node.LinkTo(u) != nil {
				break
			}
			if points := d.points(); len(points) > 0 {
				out = append(out, Target{u, dev, points, prio})
			}
		}
		if u == e.me {
			continue
		}
		points := x.oldPoints()
		if cards > 0 { // the code they gave us long ago may still be good if the cards are not
			points = nil
			for _, p := range x.oldPoints() {
				known := e.node.LinkTo(u) != nil
				for _, d := range x.devs {
					known = known || indexPoint(d.points(), p) >= 0
				}
				if !known {
					points = append(points, p)
				}
			}
			prio -= 8
		}
		if len(points) > 0 {
			out = append(out, Target{u, "", points, prio})
		}
	}
	return out
}

func indexPoint(list []Endpoint, p Endpoint) int {
	for i, o := range list {
		if o == p {
			return i
		}
	}
	return -1
}

// owes tells whether something of ours is still waiting for someone.
func (e *Engine) owes(user string) bool {
	for _, it := range e.people.outbox {
		if it.To == user {
			return true
		}
	}
	s := e.spaces[dmSpaceID(e.me, user)]
	return s != nil && e.acked[s.ID][s.device] < uint64(len(s.logs[e.me+"/"+s.device]))
}

// SeenNearby is called when an announcement on the local network or Bluetooth was recognised.
func (e *Engine) SeenNearby(at, lan, bt string) {
	user, dev := userOf(at), deviceOf(at)
	if !ValidUserID(user) || at == address(e.me, e.dev) {
		return
	}
	e.mu.Lock()
	d := e.person(user).device(dev)
	isNew := lan != "" && d.lan != lan || bt != "" && d.bt != bt
	if lan != "" {
		d.lan = lan
	}
	if bt != "" {
		d.bt = bt
	}
	e.mu.Unlock()
	if isNew {
		e.node.Retry(user)
	}
}

// RetryAll looks for everyone again, for example when Tor becomes ready.
func (e *Engine) RetryAll() { e.node.RetryAll() }

// BringFriend adds a friend of version 1. They become a friend again when they accept.
func (e *Engine) BringFriend(user, onion string) {
	if !ValidUserID(user) || user == e.me {
		return
	}
	e.mu.Lock()
	x := e.person(user)
	if x.Hint.User == "" {
		x.Hint = PeerHint{User: user, Onion: strings.TrimSuffix(onion, ".onion")}
	}
	e.savePeople()
	e.mu.Unlock()
	_, _ = e.AddFriend(user, "")
}

// ConnectTo links with an address found nearby. Without a user it becomes a neighbour that only
// carries sealed packets.
func (e *Engine) ConnectTo(at string, ep Endpoint, timeout time.Duration) error {
	if at != "" && e.node.LinkTo(at) != nil {
		return nil
	}
	ctx, cancel := contextTimeout(e.ctx, timeout)
	defer cancel()
	_, err := e.node.Connect(ctx, userOf(at), ep)
	return err
}

func (e *Engine) AcceptBluetooth(addr string, c net.Conn) { e.node.Accept(c, KindBT, addr) }

// Neighbours counts anonymous links; Alone closes them.
func (e *Engine) Neighbours() int { return e.node.Neighbours() }

// NeighbourAt tells whether we are already linked with the neighbour of that address.
func (e *Engine) NeighbourAt(ep Endpoint) bool { return e.node.nearTo(ep) }

func (e *Engine) Alone() { e.node.closeNeighbours() }

// ---------------------------------------------------------------------------
// Cards and presence
// ---------------------------------------------------------------------------

type hello struct {
	V    int       `json:"v"`
	App  string    `json:"app,omitempty"`
	Pres *presence `json:"pres,omitempty"`
	Card *Signed   `json:"card,omitempty"`
	LAN  int       `json:"lan,omitempty"` // my listening port, for people on the same network
	Net  string    `json:"net,omitempty"` // my internet address, only for friends
}

func (e *Engine) shownStatus() string {
	if e.people.away && e.people.status == "online" {
		return "idle"
	}
	return e.people.status
}

// SetAway shows us as idle while nobody touches the computer.
func (e *Engine) SetAway(on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.people.away == on {
		return
	}
	e.people.away = on
	if e.people.status == "online" {
		e.emit("user", e.userView(e.me))
		e.sendPresence(false)
	}
}

func (e *Engine) presence() *presence {
	st := e.shownStatus()
	if st == "invisible" {
		return nil
	}
	p := &presence{Status: st, Text: e.people.text}
	if e.people.prof != nil {
		p.Prof = e.people.prof.TS
	}
	if e.people.card != nil {
		p.Card = e.people.card.TS
	}
	return p
}

func (e *Engine) greet(l *Link) {
	h := hello{V: 3, App: e.cfg.App, Pres: e.presence(), Card: e.people.card}
	if l.Kind == KindLAN {
		h.LAN = e.Port()
	}
	if e.trusted(l.Peer) {
		h.Net = e.self.Net
	}
	e.sendJSON(l, "hi", h)
	x := e.person(l.Peer)
	x.Seen = time.Now().UnixMilli()
	x.device(l.Device).talked = true
	delete(e.people.absent, l.Peer)
	for _, it := range e.people.outbox {
		if it.To == l.Peer {
			it.next = time.Time{}
		}
	}
	for _, m := range e.people.mail {
		if m.To == l.Peer {
			e.sendJSON(l, "mail.in", m)
			m.next = time.Now().Add(time.Minute)
		}
	}
	for _, en := range e.entries {
		if en.Joining != nil {
			e.tryJoin(en, l.Peer)
		}
	}
	e.netTouched()
}

// trusted tells who may learn our internet address: friends, our other devices and our nodes.
func (e *Engine) trusted(user string) bool {
	if user == e.me || e.isFriend(user) || e.keeper.users[user] {
		return true
	}
	return e.ownNode(user) != nil
}

// sendPresence tells friends and fellow members that we are here (or leaving).
func (e *Engine) sendPresence(bye bool) {
	p := e.presence()
	if bye {
		p = &presence{}
	}
	if p == nil {
		return
	}
	if len(e.node.Links()) > 0 || e.node.Neighbours() > 0 {
		for _, l := range e.node.Links() {
			e.sendJSON(l, "pres", p)
		}
		e.sayHere(p)
		// Whoever has our card recognises that single packet. Now and then the members of each space
		// who lack it must hear about us too.
		if bye || e.people.beats%6 == 0 {
			for _, s := range e.spaces {
				if s.Kind != KindDM && len(s.st.Members) > 1 {
					e.floodSigned(s, "pres", p)
				}
			}
		}
		e.people.beats++
	}
	wait := 45 * time.Second
	if e.cfg.Fast {
		wait = 1500 * time.Millisecond
	}
	e.people.presAt = time.Now().Add(wait + time.Duration(rand.Int63n(int64(wait)/5)))
}

// mix works out what others see from all the devices of a person.
func (x *person) mix() {
	rank := map[string]int{"": 0, "idle": 1, "online": 2, "dnd": 3}
	x.status, x.text = "", ""
	for _, d := range x.devs {
		if rank[d.status] > rank[x.status] {
			x.status = d.status
		}
		if d.status != "" && d.text != "" {
			x.text = d.text
		}
		if d.fresh.After(x.fresh) {
			x.fresh = d.fresh
		}
	}
}

func (e *Engine) onPresence(at string, p *presence, l *Link) {
	user, dev := userOf(at), deviceOf(at)
	x := e.person(user)
	d := x.device(dev)
	was, text := x.status, x.text
	if p.Status == "" {
		d.status, d.text, d.fresh = "", "", time.Time{}
	} else {
		if p.Status != "idle" && p.Status != "dnd" {
			p.Status = "online"
		}
		if d.status == "" {
			delete(e.people.absent, user)
			e.node.Retry(user)
			for _, it := range e.people.outbox {
				if it.To == user {
					it.next = time.Time{}
				}
			}
			e.tellKept(at)
			if s := e.spaces[dmSpaceID(e.me, user)]; s != nil && l == nil || s != nil && l.Peer != user {
				e.send(at, "sy.hi", syncHello{s.ID, s.digest()})
			}
		}
		d.status, d.text, d.fresh = p.Status, clip(p.Text, 128), time.Now()
		x.Seen = time.Now().UnixMilli()
	}
	x.mix()
	if was != x.status || text != x.text {
		e.emit("user", e.userView(user))
	}
	have := x.version()
	if (p.Prof > have.P || p.Card > have.D[dev]) && e.once("card|"+at, 8*time.Second) {
		want := map[string]cardVersion{user: have}
		if l != nil && l.Peer != user && !l.neighbour() && e.node.LinkTo(user) == nil {
			e.sendJSON(l, "cards.want", want)
		}
		e.send(at, "cards.want", want)
	}
}

func (e *Engine) personUnlinked(at string) {
	x := e.people.known[userOf(at)]
	if x == nil {
		return
	}
	d := x.devs[deviceOf(at)]
	if d == nil || d.status == "" {
		return
	}
	// They may still be around through others: give them a moment before showing them offline.
	if limit := time.Now().Add(-e.awayAfter() + 25*time.Second); d.fresh.After(limit) && !e.cfg.Fast {
		d.fresh = limit
	}
}

func (e *Engine) awayAfter() time.Duration {
	if e.cfg.Fast {
		return 5 * time.Second
	}
	return 130 * time.Second
}

func (e *Engine) myVersion() (v cardVersion) {
	if x := e.people.known[e.me]; x != nil {
		v = x.version()
	} else {
		v.D = map[string]int64{}
	}
	v.P = 0
	if e.people.prof != nil {
		v.P = e.people.prof.TS
	}
	if e.people.card != nil {
		v.D[e.dev] = e.people.card.TS
	}
	return v
}

func (e *Engine) versions(users map[string]bool) map[string]cardVersion {
	out := map[string]cardVersion{}
	for u := range users {
		if u == e.me {
			out[u] = e.myVersion()
		} else {
			out[u] = e.people.known[u].version()
		}
	}
	return out
}

func (e *Engine) shareCards(l *Link, s *Space) {
	users := map[string]bool{l.Peer: true, e.me: true}
	for u := range s.st.Members {
		if len(users) < 1500 {
			users[u] = true
		}
	}
	e.sendJSON(l, "cards.have", e.versions(users))
}

func (e *Engine) sendCards(to string, want map[string]cardVersion) {
	var list []*Signed
	size := 0
	flush := func() {
		if len(list) > 0 {
			e.send(to, "cards", list)
			list, size = nil, 0
		}
	}
	limit := 500 << 10
	if e.node.LinkTo(to) == nil {
		limit = 90 << 10
	}
	add := func(m *Signed, newer int64) {
		if m == nil || m.TS <= newer {
			return
		}
		if size+len(m.B) > limit {
			flush()
		}
		list = append(list, m)
		size += len(m.B) + 200
	}
	for u, v := range want {
		x := e.people.known[u]
		if u == e.me {
			add(e.people.prof, v.P)
			add(e.people.card, v.D[e.dev])
		} else if x != nil {
			add(x.Prof, v.P)
		}
		if x != nil {
			for dev, m := range x.Devs {
				add(m, v.D[dev])
			}
		}
	}
	flush()
}

func (e *Engine) takeCard(m *Signed) {
	if m == nil || m.C != "" || m.TS > time.Now().UnixMilli()+10*60*1000 || len(m.B) > 200<<10 {
		return
	}
	switch m.T {
	case "prof":
		if m.U == e.me {
			return // our own profile travels with the account
		}
		x := e.person(m.U)
		if x.Prof != nil && x.Prof.TS >= m.TS || !m.ok() {
			return
		}
		var p Profile
		if json.Unmarshal(m.B, &p) != nil || !okImage(p.Avatar, 64<<10) || !okImage(p.Banner, 96<<10) {
			return
		}
		x.Prof = m
		x.read()
		x.profile = cleanProfile(x.profile)
		e.emit("user", e.userView(m.U))
	case "dev":
		if m.D == "" || m.U == e.me && m.D == e.dev || len(m.B) > 8<<10 {
			return
		}
		x := e.person(m.U)
		old := x.Devs[m.D]
		if old != nil && old.TS >= m.TS || old == nil && len(x.Devs) >= 2*maxDevices || !m.ok() {
			return
		}
		var c deviceCard
		if json.Unmarshal(m.B, &c) != nil || c.Dev != m.D || c.Key != nil && !c.Key.ok() || len(c.Nodes) > 4 {
			return
		}
		if m.U == e.me && !e.myDevice(m.D) && !c.Gone {
			return // a device we took off the account
		}
		if x.Devs == nil {
			x.Devs = map[string]*Signed{}
		}
		d := x.device(m.D)
		if d.card.Key.id() != c.Key.id() {
			e.sess.forget(m.at())
		}
		x.Devs[m.D], d.signed, d.card, x.Addr = m, m, c, nil
		e.beaconsStale = true
		e.node.Retry(m.U)
		if old == nil { // phones close apps without a word, and without this we could not find them again
			e.peopleWithin(150 * time.Millisecond)
		}
	default:
		return
	}
	e.peopleSoon()
}

func cleanProfile(p Profile) Profile {
	p.Name, p.Bio, p.Pronouns = clip(oneLine(p.Name), 32), clip(p.Bio, 400), clip(oneLine(p.Pronouns), 24)
	if !okColor(p.Color) {
		p.Color = ""
	}
	return p
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// SetProfile changes our card and shows it to everyone who is around.
func (e *Engine) SetProfile(p Profile) error {
	p = cleanProfile(p)
	if p.Name == "" {
		return errors.New("empty_name")
	}
	if !okImage(p.Avatar, 64<<10) || !okImage(p.Banner, 96<<10) {
		return errors.New("bad_image")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if p == e.people.me && e.people.prof != nil {
		return nil
	}
	e.people.me = p
	e.people.prof = e.sign("prof", "", p)
	e.savePeople()
	e.emit("user", e.userView(e.me))
	e.sendPresence(false)
	return nil
}

func (e *Engine) MyProfile() Profile {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.people.me
}

func (e *Engine) SetStatus(status, text string) {
	switch status {
	case "online", "idle", "dnd", "invisible":
	default:
		status = "online"
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.setStatus(status, text)
}

func (e *Engine) setStatus(status, text string) {
	if e.people.status == status && e.people.text == text {
		return
	}
	hide := status == "invisible" && e.people.status != "invisible"
	if hide {
		e.sendPresence(true)
	}
	e.people.status, e.people.text = status, clip(oneLine(text), 128)
	e.savePeople()
	e.emit("user", e.userView(e.me))
	e.people.beats = 0
	e.sendPresence(false)
}

func (e *Engine) SetPolicy(policy string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if policy == "all" || policy == "members" || policy == "friends" {
		e.people.policy = policy
		e.savePeople()
	}
}

// AddressChanged publishes our new addresses, for example when Tor finishes starting.
func (e *Engine) AddressChanged() { e.lookAtSelf() }

func (e *Engine) lookAtSelf() {
	self := e.cfg.Self()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || self == e.self {
		return
	}
	news := self.Net != e.self.Net
	e.self = self
	for _, l := range e.node.Links() {
		if news && e.trusted(l.Peer) {
			e.sendJSON(l, "net", self.Net)
		}
	}
	e.renewCard()
}

// renewCard signs our device card again when something in it changed.
func (e *Engine) renewCard() {
	c := deviceCard{Dev: e.dev, Onion: strings.TrimSuffix(e.self.Onion, ".onion"), Beacon: e.beacon}
	if n := len(e.pre); n > 0 {
		c.Key = e.pre[n-1].public()
	}
	for _, n := range e.nodes {
		if len(c.Nodes) < 4 {
			c.Nodes = append(c.Nodes, n.hint())
		}
	}
	a, _ := json.Marshal(c)
	b, _ := json.Marshal(e.people.mine)
	if e.people.card != nil && string(a) == string(b) {
		return
	}
	e.people.mine, e.people.card = c, e.sign("dev", "", c)
	e.peopleSoon()
	for _, l := range e.node.Links() {
		e.sendJSON(l, "cards", []*Signed{e.people.card})
	}
	e.sendPresence(false)
}

func (e *Engine) peopleSecond(now time.Time) {
	p := &e.people
	if now.After(p.presAt) {
		e.sendPresence(false)
	}
	for u, x := range p.known {
		if x.status == "" {
			continue
		}
		was := x.status
		for _, d := range x.devs {
			if d.status != "" && now.Sub(d.fresh) > e.awayAfter() {
				d.status, d.text = "", ""
			}
		}
		if x.mix(); x.status != was {
			e.emit("user", e.userView(u))
		}
	}
	e.pushOutbox(now)
	e.pushMail(now)
	if !p.saveAt.IsZero() && now.After(p.saveAt) {
		e.savePeople()
	}
	if now.Unix()%5 == 0 || e.cfg.Fast {
		for _, s := range e.spaces {
			e.askKeys(s)
			e.freshenKey(s, now)
		}
	}
	if now.Unix()%20 == 0 || e.cfg.Fast {
		for _, en := range e.entries {
			if en.Joining != nil && en.Secret == nil {
				e.knock(en)
			}
		}
	}
}
