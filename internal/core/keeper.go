package core

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

// A node of our own is this same program on a machine that is always on, with an identity of its
// own. It keeps sealed things for its owner and their people: mail, files and the logs of the
// spaces that use it. It never gets a key, so all it knows is how much there is and who comes for it.

const (
	nodePrefix   = "vholta:n."
	topicKeep    = 60 * 24 * time.Hour
	topicRoom    = 256 << 20
	topicBox     = 300 << 10
	maxTopics    = 5000
	topicAccount = "account"
)

// NodeCode is what a node shows to be claimed.
type NodeCode struct {
	PeerHint
	Secret []byte
	Name   string
}

func (c NodeCode) Encode() string {
	return seal4(nodePrefix, putStr(append(putHint([]byte{1}, c.PeerHint), c.Secret...), c.Name))
}

func ParseNodeCode(code string) (NodeCode, error) {
	_, code = FindCode(code)
	raw, err := open4(nodePrefix, code)
	if err != nil {
		return NodeCode{}, err
	}
	r := &reader{b: raw}
	if r.byte() != 1 {
		return NodeCode{}, errBadCode
	}
	c := NodeCode{PeerHint: r.hint()}
	c.Secret = append([]byte{}, r.take(16)...)
	c.Name = clip(oneLine(r.str()), 40)
	if r.bad || !ValidUserID(c.User) {
		return NodeCode{}, errBadCode
	}
	return c, nil
}

// ---------------------------------------------------------------------------
// The side that keeps
// ---------------------------------------------------------------------------

type topicItem struct {
	N   uint64 `json:"n"`
	ID  string `json:"id"`
	Key []byte `json:"h"` // tells the reader which key opens it
	Box []byte `json:"x"`
	At  int64  `json:"at"`
}

type topic struct {
	items []*topicItem
	ids   map[string]bool
	next  uint64
	size  int64
	log   Log
	subs  map[string]bool // addresses that want what comes next
}

type keeper struct {
	on     bool
	claim  []byte
	owner  string
	users  map[string]bool
	topics map[string]*topic
	names  []string
	size   int64
	sweep  time.Time
}

type keeperDoc struct {
	Claim  []byte   `json:"claim"`
	Owner  string   `json:"owner,omitempty"`
	Users  []string `json:"users,omitempty"`
	Topics []string `json:"topics,omitempty"`
}

func (k *keeper) keepsFor(user string) bool { return k.on && k.users[user] }

func (k *keeper) keepsAny(users []string) bool {
	for _, u := range users {
		if k.keepsFor(u) {
			return true
		}
	}
	return false
}

func (e *Engine) loadKeeper() error {
	k := &e.keeper
	k.users, k.topics = map[string]bool{}, map[string]*topic{}
	if !e.cfg.Keeper {
		return nil
	}
	k.on = true
	var doc keeperDoc
	if _, err := e.cfg.Store.LoadDoc("keeper", &doc); err != nil {
		return err
	}
	k.claim, k.owner = doc.Claim, doc.Owner
	if len(k.claim) != 16 {
		k.claim = randBytes(16)
	}
	for _, u := range doc.Users {
		k.users[u] = true
	}
	if k.owner != "" {
		k.users[k.owner] = true
	}
	for _, name := range doc.Topics {
		if _, err := e.openTopic(name); err != nil {
			return err
		}
	}
	e.saveKeeper()
	return nil
}

func (e *Engine) saveKeeper() {
	k := &e.keeper
	doc := keeperDoc{Claim: k.claim, Owner: k.owner, Topics: k.names}
	for u := range k.users {
		doc.Users = append(doc.Users, u)
	}
	sort.Strings(doc.Users)
	if err := e.cfg.Store.SaveDoc("keeper", &doc); err != nil {
		e.emit("error", map[string]string{"code": "save_failed", "detail": err.Error()})
	}
}

func (e *Engine) openTopic(name string) (*topic, error) {
	log, err := e.cfg.Store.OpenLog("topic|" + name)
	if err != nil {
		return nil, err
	}
	t := &topic{ids: map[string]bool{}, next: 1, log: log, subs: map[string]bool{}}
	err = log.Replay(func(rec []byte) error {
		var it topicItem
		if json.Unmarshal(rec, &it) == nil && it.N >= t.next {
			t.hold(&it)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	e.keeper.size += t.size
	e.keeper.topics[name] = t
	e.keeper.names = append(e.keeper.names, name)
	return t, nil
}

func (t *topic) hold(it *topicItem) {
	t.items = append(t.items, it)
	t.ids[it.ID] = true
	t.next = it.N + 1
	t.size += int64(len(it.Box))
}

// ResetNode forgets the owner, so that the code can be used again.
func (e *Engine) ResetNode() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.keeper.owner, e.keeper.claim, e.keeper.users = "", randBytes(16), map[string]bool{}
	e.saveKeeper()
}

// NodeInfo is what a node tells about itself.
type NodeInfo struct {
	Code   string `json:"code,omitempty"`
	Owner  string `json:"owner,omitempty"`
	Mail   int    `json:"mail"`
	Files  int    `json:"files"`
	Topics int    `json:"topics"`
	Bytes  int64  `json:"bytes"`
	Since  int64  `json:"since"`
}

func (e *Engine) NodeInfo() NodeInfo {
	h := e.hint()
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.nodeInfo()
	i.Owner = e.keeper.owner
	if i.Owner == "" {
		i.Code = NodeCode{h, e.keeper.claim, e.people.me.Name}.Encode()
	}
	return i
}

func (e *Engine) nodeInfo() NodeInfo {
	i := NodeInfo{Mail: len(e.people.mail), Files: len(e.depot), Topics: len(e.keeper.topics), Bytes: e.keeper.size + e.depotUsed(), Since: e.started.UnixMilli()}
	for _, m := range e.people.mail {
		i.Bytes += int64(len(m.Data))
	}
	return i
}

func (e *Engine) keeperSecond(now time.Time) {
	k := &e.keeper
	if !k.on || now.Before(k.sweep) {
		return
	}
	k.sweep = now.Add(time.Hour)
	limit := now.Add(-topicKeep).UnixMilli()
	for _, t := range k.topics {
		n := 0
		for n < len(t.items) && (t.items[n].At < limit || k.size > topicRoom && n < len(t.items)/2) {
			t.size -= int64(len(t.items[n].Box))
			k.size -= int64(len(t.items[n].Box))
			delete(t.ids, t.items[n].ID)
			n++
		}
		if n == 0 {
			continue
		}
		t.items = append([]*topicItem{}, t.items[n:]...)
		recs := make([][]byte, 0, len(t.items))
		for _, it := range t.items {
			if raw, err := json.Marshal(it); err == nil {
				recs = append(recs, raw)
			}
		}
		_ = t.log.Rewrite(recs)
	}
}

// ---------------------------------------------------------------------------
// The side that uses it
// ---------------------------------------------------------------------------

type ownNode struct {
	PeerHint
	Name  string `json:"name"`
	Added int64  `json:"added"`

	info *NodeInfo
}

func (n *ownNode) hint() PeerHint { return n.PeerHint }

// topicMark is how far we are with a node.
type topicMark struct {
	After uint64   `json:"a"`
	Dev   string   `json:"d,omitempty"`
	Sent  uint64   `json:"s,omitempty"`
	Miss  []uint64 `json:"m,omitempty"` // waiting for a key

	link   *Link // what is on its way and was not confirmed yet
	pushed uint64
}

type NodeView struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Online bool      `json:"online"`
	Link   string    `json:"link,omitempty"`
	Info   *NodeInfo `json:"info,omitempty"`
	Spaces []string  `json:"spaces"`
}

func (e *Engine) nodeViews() []NodeView {
	out := []NodeView{}
	for _, n := range e.nodes {
		v := NodeView{ID: n.User, Name: n.Name, Info: n.info, Spaces: []string{}}
		if l := e.node.LinkTo(n.User); l != nil {
			v.Online, v.Link = true, l.Kind
		}
		for id, s := range e.spaces {
			if s.Kind != KindDM && e.spaceNode(s, n.User) {
				v.Spaces = append(v.Spaces, id)
			}
		}
		sort.Strings(v.Spaces)
		out = append(out, v)
	}
	return out
}

func (e *Engine) Nodes() []NodeView {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, n := range e.nodes {
		if l := e.node.LinkTo(n.User); l != nil {
			e.sendJSON(l, "nd.stat", struct{}{})
		}
	}
	return e.nodeViews()
}

func (e *Engine) ownNode(user string) *ownNode {
	for _, n := range e.nodes {
		if n.User == user {
			return n
		}
	}
	return nil
}

func (e *Engine) spaceNode(s *Space, user string) bool {
	for _, n := range s.st.Meta.Nodes {
		if n.User == user {
			return true
		}
	}
	return false
}

// AddNode claims a node with the code it shows. The answer comes as an event.
func (e *Engine) AddNode(code string) error {
	c, err := ParseNodeCode(code)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.keeper.on || c.User == e.me {
		return errors.New("thats_you")
	}
	if e.ownNode(c.User) != nil {
		return errors.New("already_in")
	}
	if len(e.nodes) >= 4 {
		return errors.New("too_many")
	}
	e.claiming = &c
	x := e.person(c.User)
	x.Hint = c.PeerHint
	points := x.Hint.points()
	if l := e.node.LinkTo(c.User); l != nil {
		e.claimNode(l)
		return nil
	}
	go func() {
		for try := 0; try < 6; try++ {
			for _, p := range points {
				if e.ConnectTo(c.User, p, dialTimeout(p.Kind, try)) == nil {
					return // greeted goes on
				}
			}
			e.mu.Lock()
			still := e.claiming == &c && !e.closed
			e.mu.Unlock()
			if !still {
				return
			}
			time.Sleep(3 * time.Second)
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.claiming == &c {
			e.claiming = nil
			e.emit("node.failed", map[string]string{"why": "unreachable"})
		}
	}()
	return nil
}

func (e *Engine) claimNode(l *Link) {
	e.sendJSON(l, "nd.claim", map[string]any{"m": pairMac(e.claiming.Secret, l, "node")})
}

func (e *Engine) RemoveNode(user string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, n := range e.nodes {
		if n.User != user {
			continue
		}
		for _, s := range e.spaces {
			if e.spaceNode(s, user) {
				_ = e.useNode(s, n, false)
			}
		}
		if l := e.node.LinkTo(user); l != nil {
			e.sendJSON(l, "nd.no", struct{}{})
		}
		e.nodes = append(e.nodes[:i:i], e.nodes[i+1:]...)
		e.save()
		e.renewCard()
		e.emit("nodes", e.nodeViews())
		return nil
	}
	return errNoNode
}

// UseNode makes everyone in a community or group leave and collect sealed messages in one of our nodes.
func (e *Engine) UseNode(space, node string, on bool) error {
	return e.with(space, 0, func(s *Space) error {
		n := e.ownNode(node)
		if n == nil && on {
			return errNoNode
		}
		if s.Kind == KindDM || s.Kind == KindCommunity && s.st.base(e.me)&PManageSpace == 0 {
			return errNoPerm
		}
		if n == nil {
			n = &ownNode{PeerHint: PeerHint{User: node}}
		}
		return e.useNode(s, n, on)
	})
}

func (e *Engine) useNode(s *Space, n *ownNode, on bool) error {
	list := []PeerHint{}
	for _, h := range s.st.Meta.Nodes {
		if h.User != n.User {
			list = append(list, h)
		}
	}
	if on {
		h := n.hint()
		h.LAN = ""
		list = append(list, h)
	}
	if _, err := e.act(s, "meta", &bMeta{Nodes: &list}); err != nil {
		return err
	}
	e.touch(s.ID)
	e.emit("nodes", e.nodeViews())
	if l := e.node.LinkTo(n.User); l != nil && on {
		e.syncTopic(s, l)
	}
	return nil
}

func topicName(secret []byte) string {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte("vh3/topic"))
	return b64.EncodeToString(h.Sum(nil)[:18])
}

func keyHint(key []byte, topic string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("vh3/topic-key|" + topic))
	return h.Sum(nil)[:8]
}

type (
	topicPut struct {
		T   string `json:"t"`
		ID  string `json:"id"`
		Key []byte `json:"h"`
		Box []byte `json:"x"`
	}
	topicGet struct {
		T     string   `json:"t"`
		After uint64   `json:"a"`
		Only  []uint64 `json:"o,omitempty"`
	}
	topicList struct {
		T     string       `json:"t"`
		Items []*topicItem `json:"i"`
		More  bool         `json:"m,omitempty"`
		Only  bool         `json:"o,omitempty"`
	}
	topicOK struct {
		T  string `json:"t"`
		ID string `json:"id"`
	}
)

// nodeGreeted starts working with a node when we meet it.
func (e *Engine) nodeGreeted(l *Link) {
	if c := e.claiming; c != nil && l.Peer == c.User {
		e.claimNode(l)
		return
	}
	own := e.ownNode(l.Peer) != nil
	if own {
		var users []string
		for u := range e.relevant() {
			if e.ownNode(u) == nil {
				users = append(users, u)
			}
		}
		if len(users) > 20000 {
			users = users[:20000]
		}
		e.sendJSON(l, "nd.users", users)
		e.sendJSON(l, "nd.stat", struct{}{})
		if e.sharedAccount() {
			m := e.accountMark(l.Peer)
			if m.Sent == 0 {
				m.Sent = 1
				e.putAccount(l, e.acct)
			}
			e.sendJSON(l, "tp.get", topicGet{T: e.accountTopic(), After: m.After})
		}
		e.emit("nodes", e.nodeViews())
	}
	for _, s := range e.spaces {
		en := e.entries[s.ID]
		if own && (s.Kind == KindDM && e.sharedAccount() || en != nil && en.Fresh) || e.spaceNode(s, l.Peer) {
			e.syncTopic(s, l)
		}
	}
}

func (e *Engine) accountTopic() string { return topicName(append(e.id.Seed(), topicAccount...)) }
func (e *Engine) accountKey() []byte   { return deriveKey(e.id.Seed(), "vh3/account") }

func (e *Engine) accountMark(node string) *topicMark {
	m := e.acctMarks[node]
	if m == nil {
		m = &topicMark{}
		e.acctMarks[node] = m
	}
	return m
}

func (e *Engine) mark(s *Space, node string) *topicMark {
	en := e.entries[s.ID]
	if en == nil {
		return &topicMark{}
	}
	if en.Topics == nil {
		en.Topics = map[string]*topicMark{}
	}
	m := en.Topics[node]
	if m == nil {
		m = &topicMark{}
		en.Topics[node] = m
	}
	if m.Dev != s.device { // a new log starts from the beginning
		m.Dev, m.Sent, m.pushed = s.device, 0, 0
	}
	return m
}

// syncTopic collects what others left in a node and leaves there what we wrote.
func (e *Engine) syncTopic(s *Space, l *Link) {
	m := e.mark(s, l.Peer)
	t := topicName(s.secret)
	e.sendJSON(l, "tp.get", topicGet{T: t, After: m.After})
	if len(m.Miss) > 0 {
		e.sendJSON(l, "tp.get", topicGet{T: t, Only: m.Miss})
	}
	e.pushTopic(s, l)
}

// pushTopic leaves our own events, sealed for the members, in pieces.
func (e *Engine) pushTopic(s *Space, l *Link) {
	m := e.mark(s, l.Peer)
	log := s.logs[e.me+"/"+s.device]
	t := topicName(s.secret)
	if m.link != l {
		m.link, m.pushed = l, 0
	}
	for from := max(m.Sent, m.pushed); from < uint64(len(log)); {
		key := e.topicKey(s, log[from])
		if key == nil {
			return
		}
		var buf []byte
		to := from
		for to < uint64(len(log)) && (to == from || len(buf)+log[to].wireSize() < topicBox/2 && log[to].Type != "key") {
			buf = appendEvent(buf, log[to])
			to++
			if log[to-1].Type == "key" {
				break // what follows is sealed with the new one
			}
		}
		box, err := sealKey(key, buf, []byte("vh3/topic|"+t))
		if err != nil || !e.sendJSON(l, "tp.put", topicPut{t, s.device + "|" + itoa(int(from)) + "-" + itoa(int(to)), keyHint(key, t), box}) {
			return
		}
		from, m.pushed = to, to
	}
}

// topicKey is the key that every member who should read an event has: the current one, or the one
// before for the event that brings a new key.
func (e *Engine) topicKey(s *Space, ev *Event) []byte {
	if ev.Type == "key" {
		var prev []byte
		for _, o := range s.order {
			if o == ev {
				break
			}
			if b, ok := o.val.(*bKey); ok && o.Type == "key" && s.keys[b.Kid] != nil {
				prev = s.keys[b.Kid]
			}
		}
		if prev != nil {
			return prev
		}
	}
	_, key := s.key()
	return key
}

// leaveInNodes is called after writing something.
func (e *Engine) leaveInNodes(s *Space) {
	for _, n := range s.st.Meta.Nodes {
		if l := e.node.LinkTo(n.User); l != nil {
			e.pushTopic(s, l)
		}
	}
	if s.Kind == KindDM && e.sharedAccount() {
		for _, n := range e.nodes {
			if l := e.node.LinkTo(n.User); l != nil {
				e.pushTopic(s, l)
			}
		}
	}
}

func (e *Engine) nodeAccount(news map[string]*acctItem) {
	for _, n := range e.nodes {
		l, m := e.node.LinkTo(n.User), e.accountMark(n.User)
		switch {
		case l == nil:
			m.Sent = 0 // everything again next time
		case m.Sent == 0:
			m.Sent = 1
			e.putAccount(l, e.acct)
		default:
			e.putAccount(l, news)
		}
	}
}

func (e *Engine) putAccount(l *Link, items map[string]*acctItem) {
	t, key := e.accountTopic(), e.accountKey()
	part, size := map[string]*acctItem{}, 0
	flush := func() {
		raw, err := json.Marshal(part)
		if err != nil || len(part) == 0 {
			return
		}
		if box, err := sealKey(key, raw, []byte("vh3/topic|"+t)); err == nil {
			e.sendJSON(l, "tp.put", topicPut{t, randID(9), keyHint(key, t), box})
		}
		part, size = map[string]*acctItem{}, 0
	}
	for k, it := range items {
		if size+len(it.V) > topicBox/2 {
			flush()
		}
		part[k] = it
		size += len(it.V) + len(k)
	}
	flush()
}

func (e *Engine) onNode(at, typ string, body json.RawMessage, l *Link) {
	if l == nil {
		return // nodes only work with whoever is linked
	}
	from, k := l.Peer, &e.keeper
	switch typ {
	case "nd.claim":
		var m struct {
			M []byte `json:"m"`
		}
		if !k.on || json.Unmarshal(body, &m) != nil {
			return
		}
		if k.owner != "" && k.owner != from || !hmac.Equal(m.M, pairMac(k.claim, l, "node")) {
			e.sendJSON(l, "nd.no", struct{}{})
			return
		}
		k.owner = from
		k.users[from] = true
		e.saveKeeper()
		e.beaconsStale = true
		e.sendJSON(l, "nd.ok", map[string]string{"name": e.people.me.Name})
		e.emit("node.owned", from)
	case "nd.ok":
		var m struct {
			Name string `json:"name"`
		}
		c := e.claiming
		if c == nil || c.User != from || json.Unmarshal(body, &m) != nil {
			return
		}
		e.claiming = nil
		name := clip(oneLine(m.Name), 40)
		if name == "" {
			name = c.Name
		}
		e.nodes = append(e.nodes, &ownNode{PeerHint: c.PeerHint, Name: name, Added: time.Now().UnixMilli()})
		e.save()
		e.renewCard()
		e.nodeGreeted(l)
		e.emit("node.added", map[string]string{"id": from, "name": name})
	case "nd.no":
		if k.on && from == k.owner {
			k.owner, k.claim, k.users = "", randBytes(16), map[string]bool{}
			e.saveKeeper()
			e.emit("node.owned", "")
		} else if c := e.claiming; c != nil && c.User == from {
			e.claiming = nil
			e.emit("node.failed", map[string]string{"why": "taken"})
		}
	case "nd.users":
		var list []string
		if !k.on || from != k.owner || json.Unmarshal(body, &list) != nil || len(list) > 20000 {
			return
		}
		k.users = map[string]bool{k.owner: true}
		for _, u := range list {
			if ValidUserID(u) {
				k.users[u] = true
			}
		}
		e.saveKeeper()
	case "nd.stat":
		if k.on {
			if from == k.owner {
				e.sendJSON(l, "nd.stat", e.nodeInfo())
			}
			return
		}
		if n := e.ownNode(from); n != nil {
			var i NodeInfo
			if json.Unmarshal(body, &i) == nil {
				n.info = &i
				e.emit("nodes", e.nodeViews())
			}
		}
	case "tp.put":
		var m topicPut
		if !k.on || json.Unmarshal(body, &m) != nil || len(m.T) != 24 || m.ID == "" || len(m.ID) > 80 || len(m.Key) != 8 || len(m.Box) > topicBox*2 {
			return
		}
		t := k.topics[m.T]
		if t == nil {
			if !k.users[from] || len(k.topics) >= maxTopics {
				return
			}
			var err error
			if t, err = e.openTopic(m.T); err != nil {
				return
			}
			e.saveKeeper()
		}
		if !t.ids[m.ID] {
			if k.size+int64(len(m.Box)) > topicRoom+topicRoom/8 {
				return
			}
			it := &topicItem{N: t.next, ID: m.ID, Key: m.Key, Box: m.Box, At: time.Now().UnixMilli()}
			raw, err := json.Marshal(it)
			if err != nil || t.log.Append([][]byte{raw}, false) != nil {
				return
			}
			t.hold(it)
			k.size += int64(len(it.Box))
			for sub := range t.subs {
				if o := e.node.LinkTo(sub); o == nil {
					delete(t.subs, sub)
				} else if sub != at {
					e.sendJSON(o, "tp.new", topicList{T: m.T, Items: []*topicItem{it}})
				}
			}
		}
		t.subs[at] = true
		e.sendJSON(l, "tp.ok", topicOK{m.T, m.ID})
	case "tp.get":
		var m topicGet
		if !k.on || json.Unmarshal(body, &m) != nil || len(m.Only) > 1000 {
			return
		}
		t := k.topics[m.T]
		if t == nil {
			return
		}
		if len(t.subs) < 1000 {
			t.subs[at] = true
		}
		out, size := topicList{T: m.T, Only: len(m.Only) > 0}, 0
		only := map[uint64]bool{}
		for _, n := range m.Only {
			only[n] = true
		}
		i := sort.Search(len(t.items), func(i int) bool { return t.items[i].N > m.After })
		for ; i < len(t.items); i++ {
			it := t.items[i]
			if out.Only && !only[it.N] {
				continue
			}
			if size+len(it.Box) > 450<<10 && size > 0 {
				out.More = true
				break
			}
			out.Items = append(out.Items, it)
			size += len(it.Box)
		}
		if len(out.Items) > 0 {
			e.sendJSON(l, "tp.list", out)
		}
	case "tp.ok":
		var m topicOK
		if json.Unmarshal(body, &m) != nil {
			return
		}
		for _, s := range e.spaces {
			if topicName(s.secret) != m.T {
				continue
			}
			mk := e.mark(s, from)
			var a, b int
			if n, ok := cutRange(m.ID, s.device, &a, &b); ok && n && uint64(a) <= mk.Sent && uint64(b) > mk.Sent {
				mk.Sent = uint64(b)
				if e.acked[s.ID] == nil {
					e.acked[s.ID] = map[string]uint64{}
				}
				if s.Kind != KindDM && mk.Sent > e.acked[s.ID][s.device] { // somebody else has it: it will arrive
					e.acked[s.ID][s.device] = mk.Sent
					e.emit("sent", map[string]any{"space": s.ID, "seq": mk.Sent})
				}
				e.saveSoon()
			}
		}
	case "tp.list", "tp.new":
		var m topicList
		if json.Unmarshal(body, &m) == nil {
			e.onTopic(from, typ, m, l)
		}
	}
}

// cutRange reads "device|from-to".
func cutRange(id, device string, a, b *int) (mine, ok bool) {
	n := len(device)
	if len(id) < n+4 || id[:n] != device || id[n] != '|' {
		return false, false
	}
	p := a
	seen := false
	for _, c := range id[n+1:] {
		switch {
		case c == '-' && !seen:
			p, seen = b, true
		case c >= '0' && c <= '9' && *p < 1<<40:
			*p = *p*10 + int(c-'0')
		default:
			return false, false
		}
	}
	return true, seen && *b > *a
}

func (e *Engine) onTopic(node, typ string, m topicList, l *Link) {
	if e.ownNode(node) != nil && m.T == e.accountTopic() {
		key := e.accountKey()
		mk := e.accountMark(node)
		for _, it := range m.Items {
			if raw, err := openKey(key, it.Box, []byte("vh3/topic|"+m.T)); err == nil {
				var items map[string]*acctItem
				if json.Unmarshal(raw, &items) == nil {
					e.applyItems(items)
				}
			}
			mk.After = max(mk.After, it.N)
		}
		e.saveSoon()
		if m.More {
			e.sendJSON(l, "tp.get", topicGet{T: m.T, After: mk.After})
		}
		return
	}
	for _, s := range e.spaces {
		if topicName(s.secret) != m.T || !(e.spaceNode(s, node) || e.ownNode(node) != nil) {
			continue
		}
		mk := e.mark(s, node)
		hints := map[string][]byte{}
		index := func() {
			for _, k := range s.keys {
				hints[string(keyHint(k, m.T))] = k
			}
		}
		index()
		for _, it := range m.Items {
			if i := indexU64(mk.Miss, it.N); i >= 0 {
				mk.Miss = append(mk.Miss[:i:i], mk.Miss[i+1:]...)
			}
			mk.After = max(mk.After, it.N)
			key := hints[string(it.Key)]
			if key == nil {
				if len(mk.Miss) < 500 {
					mk.Miss = append(mk.Miss, it.N)
				}
				continue
			}
			raw, err := openKey(key, it.Box, []byte("vh3/topic|"+m.T))
			if err != nil {
				continue
			}
			known := len(s.keys)
			e.take(s, readEvents(raw), node)
			if len(s.keys) != known {
				index()
			}
		}
		e.saveSoon()
		if m.More && !m.Only {
			e.sendJSON(l, "tp.get", topicGet{T: m.T, After: mk.After})
		} else if typ == "tp.list" && !m.Only {
			e.synced(s)
		}
		return
	}
}

func indexU64(list []uint64, v uint64) int {
	for i, x := range list {
		if x == v {
			return i
		}
	}
	return -1
}

// readEvents unpacks a batch, skipping what is damaged.
func readEvents(data []byte) (list []*Event) {
	now := time.Now().UnixMilli()
	for len(data) > 0 {
		ev, rest, err := readEvent(data)
		if ev == nil && err != nil {
			if rest == nil || len(rest) >= len(data) {
				break
			}
			data = rest
			continue
		}
		data = rest
		ev.rx = now
		list = append(list, ev)
	}
	return list
}

// NodeAddrs are the internet addresses of our nodes, which also tell us how we are seen from outside.
func (e *Engine) NodeAddrs() (out []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, n := range e.nodes {
		if n.Net != "" {
			out = append(out, n.Net)
		}
		if x := e.people.known[n.User]; x != nil {
			for _, d := range x.devs {
				if d.net != "" && d.net != n.Net {
					out = append(out, d.net)
				}
			}
		}
	}
	return out
}
