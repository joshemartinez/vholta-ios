package core

import (
	"encoding/json"
	"math/rand"
	"net"
	"sort"
	"strings"
	"time"
)

const (
	mailDays     = 14
	maxMail      = 400
	maxMailSize  = 128 << 10
	maxMailTotal = 16 << 20
)

// ---------------------------------------------------------------------------
// Sending
// ---------------------------------------------------------------------------

// send delivers a message to a person, to every device of theirs that is around, or to a single
// device when the address says which. Sent to ourselves it goes to our other devices.
func (e *Engine) send(to, typ string, body any) bool {
	user, dev := userOf(to), deviceOf(to)
	if to == address(e.me, e.dev) {
		return false
	}
	if dev != "" {
		if l := e.node.LinkTo(to); l != nil {
			return e.sendJSON(l, typ, body)
		}
		return e.sendFar(user, dev, typ, body)
	}
	ok := false
	linked := map[string]bool{e.dev: user == e.me}
	for _, l := range e.node.LinksTo(user) {
		linked[l.Device] = true
		ok = e.sendJSON(l, typ, body) || ok
	}
	if x := e.people.known[user]; x != nil {
		for d, v := range x.devs {
			if !linked[d] && v.status != "" && e.node.knowsRoute(v.rid) {
				ok = e.sendFar(user, d, typ, body) || ok
			}
		}
	}
	return ok || e.sendFar(user, "", typ, body)
}

// sendFar goes through other people. With no known way it is announced to the whole mesh, less and
// less often while nobody answers.
func (e *Engine) sendFar(user, dev, typ string, body any) bool {
	e.expect(user)
	m := e.sign(typ, user, body)
	if m == nil {
		return false
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) > maxPacketBody-4096 {
		return false
	}
	x := e.people.known[user]
	var d *device
	keys, ats := e.readers(user)
	if dev == "" && len(ats) == 1 {
		dev = deviceOf(ats[0])
	}
	if x != nil && dev != "" {
		d = x.devs[dev]
	}
	var dst routeID
	knows := e.isFriend(user) || user == e.me
	if d != nil {
		knows = knows || d.talked
		if e.node.knowsRoute(d.rid) {
			dst = d.rid
		}
	}
	if dst == (routeID{}) && e.absentNow(user) {
		return false
	}
	var box []byte
	switch {
	case d != nil && d.card.Key.ok():
		box, err = e.sess.seal(address(user, dev), d.card.Key, raw)
	case len(keys) > 0:
		box, err = sealMail(keys, raw)
	default:
		box = e.staticBox(user, raw)
	}
	if err != nil || box == nil {
		return false
	}
	day := dayNumber(time.Now())
	tag := userTag(user, day)
	if knows {
		if t, ok := e.pairTag(user, user, day); ok {
			tag = t
		}
	}
	return e.node.launch(pkUser, tag, dst, box)
}

func (e *Engine) absentNow(user string) bool {
	now := time.Now()
	a := e.people.absent[user]
	if a == nil {
		a = &absence{}
		e.people.absent[user] = a
	}
	if now.Before(a.next) {
		return true
	}
	if a.n++; a.n > 4 { // the first ones in a row are free: they may be parts of the same thing
		wait := min(10*time.Second<<min(a.n-5, 7), 15*time.Minute)
		if e.cfg.Fast {
			wait = 300 * time.Millisecond
		}
		a.next = now.Add(wait)
	}
	return false
}

// farAt is the address of a device of someone who is only reachable through others, or "".
func (e *Engine) farAt(user string) string {
	if e.node.LinkTo(user) != nil {
		return ""
	}
	if x := e.people.known[user]; x != nil {
		for dev, d := range x.devs {
			if d.rid != (routeID{}) && e.node.knowsRoute(d.rid) && !(user == e.me && dev == e.dev) {
				return address(user, dev)
			}
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Reliable messages
// ---------------------------------------------------------------------------

type post struct {
	ID string          `json:"id"`
	T  string          `json:"t"`
	B  json.RawMessage `json:"b"`
}

// post keeps trying until the other person confirms, even across restarts.
func (e *Engine) post(to, typ string, body any) {
	raw, err := json.Marshal(body)
	if err != nil {
		return
	}
	e.people.outbox = append(e.people.outbox, &outItem{ID: randID(9), To: to, T: typ, B: raw, Exp: time.Now().Add(21 * 24 * time.Hour).UnixMilli()})
	e.peopleSoon()
	e.pushOutbox(time.Now())
	e.node.poke()
}

func (e *Engine) unpost(to string, types ...string) {
	keep := e.people.outbox[:0]
	for _, it := range e.people.outbox {
		if it.To != to || indexOf(types, it.T) < 0 {
			keep = append(keep, it)
		}
	}
	e.people.outbox = keep
}

func (e *Engine) pushOutbox(now time.Time) {
	keep := e.people.outbox[:0]
	for _, it := range e.people.outbox {
		if now.UnixMilli() > it.Exp {
			continue
		}
		keep = append(keep, it)
		if now.Before(it.next) {
			continue
		}
		p := post{it.ID, it.T, it.B}
		e.send(it.To, "post", p)
		wait := time.Duration(15+20*min(it.hops, 9)) * time.Second
		if e.cfg.Fast {
			wait = time.Second
		}
		it.next = now.Add(wait)
		it.hops++
		if e.node.LinkTo(it.To) == nil && (it.hops == 2 || it.hops%10 == 0) {
			if box := e.mailFor(it.To, "post", p); box != nil {
				e.handOver(it.To, it.ID, box)
			}
		}
	}
	e.people.outbox = keep
}

// handOver asks whoever is online to keep something for someone who is not: first the nodes that
// are always on, then friends.
func (e *Engine) handOver(to, id string, box []byte) {
	if len(box) > maxMailSize {
		return
	}
	m := &mailItem{ID: id, To: to, Exp: time.Now().Add(mailDays * 24 * time.Hour).UnixMilli(), Data: box}
	n := 0
	for _, l := range e.helpers(to) {
		if n < 4 && e.sendJSON(l, "mail.put", m) {
			n++
		}
	}
}

// helpers lists who could keep something for someone, the best first.
func (e *Engine) helpers(to string) []*Link {
	var out []*Link
	rank := map[*Link]int{}
	theirs := map[string]bool{}
	if x := e.people.known[to]; x != nil {
		for _, d := range x.devs {
			for _, n := range d.card.Nodes {
				theirs[n.User] = true
			}
		}
	}
	links := e.node.Links()
	rand.Shuffle(len(links), func(i, j int) { links[i], links[j] = links[j], links[i] })
	for _, l := range links {
		if l.Peer == to || l.Peer == e.me {
			continue
		}
		switch {
		case theirs[l.Peer]:
			rank[l] = 3
		case e.ownNode(l.Peer) != nil:
			rank[l] = 2
		case !e.isFriend(l.Peer) && len(l.shared) == 0:
			continue
		case e.common(l.Peer, to):
			rank[l] = 1
		}
		out = append(out, l)
	}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i]] > rank[out[j]] })
	return out
}

// common tells whether two people share a community with us, so one will likely meet the other.
func (e *Engine) common(a, b string) bool {
	for _, s := range e.spaces {
		if s.Kind != KindDM && s.st.Members[a] != nil && s.st.Members[b] != nil {
			return true
		}
	}
	return false
}

func (e *Engine) pushMail(now time.Time) {
	keep := e.people.mail[:0]
	for _, m := range e.people.mail {
		if now.UnixMilli() > m.Exp {
			e.peopleSoon()
			continue
		}
		keep = append(keep, m)
		if now.After(m.next) {
			if l := e.node.LinkTo(m.To); l != nil {
				e.sendJSON(l, "mail.in", m)
			}
			m.next = now.Add(time.Minute)
		}
	}
	e.people.mail = keep
}

func (e *Engine) onMail(at, typ string, body json.RawMessage, l *Link) {
	from := userOf(at)
	switch typ {
	case "mail.put":
		var m mailItem
		if l == nil || json.Unmarshal(body, &m) != nil || !ValidUserID(m.To) || m.ID == "" || len(m.ID) > 40 || len(m.Data) > maxMailSize || m.To == e.me {
			return
		}
		if !e.trusted(from) && len(l.shared) == 0 && !e.keeper.keepsFor(m.To) {
			return
		}
		limit, room := maxMail, maxMailTotal
		if e.keeper.on {
			limit, room = 20000, 256<<20
		}
		total, his := len(m.Data), 0
		for _, o := range e.people.mail {
			total += len(o.Data)
			if o.From == from {
				his++
			}
			if o.ID == m.ID && o.To == m.To {
				return
			}
		}
		if len(e.people.mail) >= limit || total > room || his >= limit/4 && !e.trusted(from) {
			return
		}
		m.From, m.Exp = from, min(m.Exp, time.Now().Add(mailDays*24*time.Hour).UnixMilli())
		e.people.mail = append(e.people.mail, &m)
		e.peopleSoon()
	case "mail.in":
		var m mailItem
		if json.Unmarshal(body, &m) != nil {
			return
		}
		if in, err := e.unseal(m.Data); err == nil && time.Now().UnixMilli()-in.TS < (mailDays+1)*86400*1000 && (in.T == "post" || in.T == "dm.ev") {
			if f := e.people.friends[in.U]; f == nil || f.State != "blocked" {
				e.dispatch(in.at(), in.T, in.B, nil)
			}
		}
		e.send(at, "mail.ok", bID{m.ID})
	case "mail.ok":
		var m bID
		if json.Unmarshal(body, &m) != nil {
			return
		}
		keep := e.people.mail[:0]
		for _, o := range e.people.mail {
			if o.ID != m.ID || o.To != from {
				keep = append(keep, o)
			}
		}
		e.people.mail = keep
		e.peopleSoon()
	}
}

// ---------------------------------------------------------------------------
// Incoming messages
// ---------------------------------------------------------------------------

func (e *Engine) onMsg(at, typ string, body json.RawMessage, l *Link) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || at == address(e.me, e.dev) {
		return
	}
	if f := e.people.friends[userOf(at)]; f != nil && f.State == "blocked" {
		return
	}
	e.dispatch(at, typ, body, l)
}

// nodeTalk is all that an always-on node understands.
var nodeTalk = map[string]bool{"hi": true, "net": true, "pres": true, "cards": true, "mail": true, "bl": true, "bk": true,
	"nd": true, "tp": true, "up": true, "hp": true, "ack": true, "post": true}

// dispatch handles a message whose author is proven. at says which of their devices wrote it, so
// that questions are answered to that one.
func (e *Engine) dispatch(at, typ string, body json.RawMessage, l *Link) {
	from := userOf(at)
	own := from == e.me
	if e.keeper.on && !nodeTalk[strings.SplitN(typ, ".", 2)[0]] {
		return
	}
	switch typ {
	case "sy.hi", "sy.pull", "sy.ev":
		e.onSync(at, typ, body, l)
	case "sy.out":
		if !own {
			e.onRemoved(from, body)
		}
	case "hi":
		var h hello
		if json.Unmarshal(body, &h) != nil {
			return
		}
		if h.Card != nil && h.Card.at() == at {
			e.takeCard(h.Card)
		}
		d := e.person(from).device(deviceOf(at))
		if l != nil && l.Kind == KindLAN && h.LAN > 0 && h.LAN < 65536 {
			if host, _, err := net.SplitHostPort(l.Addr); err == nil {
				d.lan = net.JoinHostPort(host, itoa(h.LAN))
			}
		}
		if h.Net != "" {
			e.learnNet(at, h.Net)
		}
		if h.Pres != nil {
			e.onPresence(at, h.Pres, l)
		} else {
			e.send(at, "cards.want", map[string]cardVersion{from: e.people.known[from].version()})
		}
		e.greeted(at, h, l)
	case "net":
		var addr string
		if l != nil && json.Unmarshal(body, &addr) == nil {
			e.learnNet(at, addr)
		}
	case "pres":
		var p presence
		if json.Unmarshal(body, &p) == nil {
			e.onPresence(at, &p, l)
		}
	case "cards.want":
		var want map[string]cardVersion
		if json.Unmarshal(body, &want) == nil && len(want) <= 2000 {
			e.sendCards(at, e.visibleTo(from, want))
		}
	case "cards.have":
		var have map[string]cardVersion
		if json.Unmarshal(body, &have) != nil || len(have) > 2000 {
			return
		}
		e.sendCards(at, e.visibleTo(from, have))
		want := map[string]cardVersion{}
		rel := e.relevant()
		for u, v := range have {
			mine := e.people.known[u].version()
			if u == e.me {
				mine = e.myVersion()
				v.P = 0
			}
			if rel[u] && v.newer(mine) {
				want[u] = mine
			}
		}
		if len(want) > 0 {
			e.send(at, "cards.want", want)
		}
	case "cards":
		var list []*Signed
		if json.Unmarshal(body, &list) != nil {
			return
		}
		rel := e.relevant()
		for _, m := range list {
			if m != nil && (rel[m.U] || m.U == from) {
				e.takeCard(m)
			}
		}
	case "post":
		var p post
		if json.Unmarshal(body, &p) != nil || p.ID == "" || p.T == "post" {
			return
		}
		e.send(at, "ack", bID{p.ID})
		key := from[:16] + p.ID
		if indexOf(e.people.done, key) >= 0 {
			return
		}
		e.people.done = append(e.people.done, key)
		if len(e.people.done) > 600 {
			e.people.done = append([]string{}, e.people.done[200:]...)
		}
		e.peopleSoon()
		e.dispatch(at, p.T, p.B, l)
	case "ack":
		var m bID
		if json.Unmarshal(body, &m) != nil {
			return
		}
		keep := e.people.outbox[:0]
		for _, it := range e.people.outbox {
			if it.ID != m.ID || it.To != from {
				keep = append(keep, it)
			}
		}
		e.people.outbox = keep
		e.peopleSoon()
	case "mail.put", "mail.in", "mail.ok":
		e.onMail(at, typ, body, l)
	case "fr.req", "fr.ok", "fr.del":
		if !own {
			e.onFriend(from, typ, body)
		}
	case "dm.ev", "gr.offer":
		if !own {
			e.onDirect(at, typ, body)
		}
	case "join.req", "join.ok", "join.no":
		if !own {
			e.onJoin(at, typ, body, l)
		}
	case "key.ask", "key.give":
		e.onKeys(at, typ, body)
	case "bl.q", "bl.have", "bl.get", "bl.no", "bl.far":
		e.files.onMsg(at, typ, body, l)
	case "bk.ask", "bk.ok", "bk.have", "bk.got":
		e.onDepot(at, typ, body, l)
	case "vs", "vsig", "vk", "ring":
		e.onVoice(at, typ, body)
	case "va":
		var m blobFar
		if json.Unmarshal(body, &m) == nil {
			go e.onAudio(at, m.D)
		}
	case "typ":
		if !own {
			e.onTyping(from, "", body)
		}
	case "me.have", "me.items":
		if own {
			e.onAccount(at, typ, body)
		}
	case "pair.ask":
		e.onPairAsk(l, body)
	case "nd.claim", "nd.ok", "nd.no", "nd.users", "nd.stat", "tp.put", "tp.get", "tp.list", "tp.ok", "tp.new":
		e.onNode(at, typ, body, l)
	case "hp.ask", "hp.ans":
		e.onPunch(at, typ, body)
	case "up.have":
		e.onUpdateNews(at, body)
	}
}

// learnNet keeps the internet address that a friend told us.
func (e *Engine) learnNet(at, addr string) {
	if addr != "" {
		if _, ok := putAddr(nil, addr); !ok {
			return
		}
	}
	d := e.person(userOf(at)).device(deviceOf(at))
	if d.net != addr {
		d.net = addr
		if addr != "" {
			e.node.Retry(userOf(at))
		}
	}
}

// visibleTo keeps strangers from fishing for other people's cards.
func (e *Engine) visibleTo(user string, want map[string]cardVersion) map[string]cardVersion {
	out := map[string]cardVersion{}
	for u, v := range want {
		if u == e.me || user == e.me || u != user && e.common(user, u) {
			out[u] = v
		}
	}
	return out
}

func (e *Engine) onSpaceMsg(s *Space, m *Signed, l *Link) {
	switch m.T {
	case "pres":
		var p presence
		if json.Unmarshal(m.B, &p) == nil {
			e.onPresence(m.at(), &p, l)
		}
	case "typ":
		if m.U != e.me {
			e.onTyping(m.U, s.ID, m.B)
		}
	case "vs":
		e.onVoiceState(s, m.at(), m.B)
	}
}
