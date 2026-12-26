package core

import (
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// Big calls, and calls of people who hide their address, go through someone in the middle: an
// always-on node or a member with a good connection. Everyone sends each thing once, sealed with a
// key that only the people in the call have, and whoever is in the middle copies it to the rest. They
// can tell who takes part and how much is sent, but they can neither hear nor see anything.

const frCall = 'v'

// What travels in those frames: one letter, the room and the rest.
const (
	opJoin  = 'J' // topic of the community
	opOK    = 'K'
	opNo    = 'N'
	opLeave = 'L'
	opUp    = 'U' // stream, flags, sealed piece
	opDown  = 'D' // length and address of who sent it, stream, flags, sealed piece
	opSubs  = 'S' // JSON: whose video we are looking at
	opKey   = 'Q' // stream, address: a whole picture is needed
	opWant  = 'W' // what others look at, and how much of it gets lost
)

// Streams of one person.
const (
	StreamVoice  = 1
	StreamCam    = 2
	StreamScreen = 3
	StreamSound  = 4 // of the shared screen
	streamCount  = 5
)

const (
	pieceKey   = 1 // part of a picture that needs no other
	pieceFirst = 2
	pieceLast  = 4

	pieceSize   = 14 << 10
	maxPicture  = 3 << 20
	maxRooms    = 256
	maxSeats    = 150
	seatRate    = 1.6e6 // bytes a second that one person may send through us
	manyPeople  = 5     // from here on it is worth sending things only once
	fewPeople   = 3
	callLag     = 1100 * time.Millisecond
	callLagSlow = 2600 * time.Millisecond // through Tor
)

type roomKey [16]byte

func isVideo(stream byte) bool { return stream == StreamCam || stream == StreamScreen }

// ---------------------------------------------------------------------------
// In the middle
// ---------------------------------------------------------------------------

// callHub copies the sealed pieces of the calls that go through us.
type callHub struct {
	mu    sync.Mutex
	rooms map[roomKey]map[string]*seat
	count int64 // bytes passed on
}

type lane struct {
	at     string
	stream byte
}

type seat struct {
	at     string
	link   *Link        // nil: ourselves
	take   func([]byte) // ourselves
	seen   time.Time
	rate   bucket
	wants  map[string]byte // whose video: 1 camera, 2 screen
	broken map[lane]bool   // something was lost: only a whole picture helps
	asked  [streamCount]time.Time
	sent   [streamCount]int // pieces for others, and how many of them did not get through
	lost   [streamCount]int
}

func wantBit(stream byte) byte {
	switch stream {
	case StreamCam:
		return 1
	case StreamScreen, StreamSound:
		return 2
	}
	return 0
}

func (l *Link) lag() time.Duration {
	if len(l.media) == 0 {
		return 0
	}
	return time.Since(time.UnixMilli(l.mediaAt.Load()))
}

// carry queues a piece of a call, or refuses when it would arrive too late.
func (l *Link) carry(stream byte, data []byte) bool {
	if !isVideo(stream) {
		if len(l.high) >= 60 {
			return false
		}
		return l.Send(prioHigh, frCall, data)
	}
	most := callLag
	if l.Kind == KindTor {
		most = callLagSlow
	}
	if l.lag() > most {
		return false
	}
	if len(l.media) == 0 {
		l.mediaAt.Store(time.Now().UnixMilli())
	}
	select {
	case l.media <- mediaFrame{frame{frCall, data}, time.Now().UnixMilli()}:
		return true
	default:
		return false
	}
}

func (s *seat) put(stream byte, data []byte) bool {
	if s.link == nil {
		s.take(data)
		return true
	}
	return s.link.carry(stream, data)
}

func (s *seat) tell(data []byte) {
	if s.link == nil {
		s.take(data)
	} else {
		s.link.Send(prioHigh, frCall, data)
	}
}

func op(kind byte, room roomKey, rest ...byte) []byte {
	return append(append(append(make([]byte, 0, 17+len(rest)), kind), room[:]...), rest...)
}

// sit gives someone a place in a room, or tells that they are still there.
func (h *callHub) sit(room roomKey, at string, l *Link, take func([]byte)) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms == nil {
		h.rooms = map[roomKey]map[string]*seat{}
	}
	seats := h.rooms[room]
	if seats == nil {
		if len(h.rooms) >= maxRooms {
			return false
		}
		seats = map[string]*seat{}
		h.rooms[room] = seats
	}
	s := seats[at]
	if s == nil {
		if len(seats) >= maxSeats {
			return false
		}
		s = &seat{at: at, wants: map[string]byte{}, broken: map[lane]bool{}}
		seats[at] = s
	}
	s.link, s.take, s.seen = l, take, time.Now()
	return true
}

func (h *callHub) open(room roomKey) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rooms[room]) > 0
}

func (h *callHub) leave(room roomKey, at string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop(room, at)
}

func (h *callHub) drop(room roomKey, at string) {
	seats := h.rooms[room]
	delete(seats, at)
	for _, s := range seats {
		delete(s.wants, at)
		for k := range s.broken {
			if k.at == at {
				delete(s.broken, k)
			}
		}
	}
	if len(seats) == 0 {
		delete(h.rooms, room)
	}
}

func (h *callHub) close(room roomKey) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.rooms[room] {
		if s.link != nil {
			s.tell(op(opNo, room))
		}
	}
	delete(h.rooms, room)
}

// second forgets who left and tells everyone what others look at.
func (h *callHub) second(now time.Time, limit time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for room, seats := range h.rooms {
		for at, s := range seats {
			if s.link != nil && (s.link.Closed() || now.Sub(s.seen) > limit) {
				h.drop(room, at)
			}
		}
		for at, s := range h.rooms[room] {
			wanted := byte(0)
			for _, o := range seats {
				wanted |= o.wants[at]
			}
			out := []byte{wanted}
			for _, st := range []byte{StreamCam, StreamScreen} {
				share := 0
				if s.sent[st] > 0 {
					share = 100 * s.lost[st] / s.sent[st]
				}
				out = append(out, byte(share))
			}
			s.sent, s.lost = [streamCount]int{}, [streamCount]int{}
			s.tell(op(opWant, room, out...))
		}
	}
}

// askKey asks someone for a whole picture, not too often. The lock is held.
func (h *callHub) askKey(room roomKey, s *seat, stream byte) {
	if s != nil && isVideo(stream) && time.Since(s.asked[stream]) > 700*time.Millisecond {
		s.asked[stream] = time.Now()
		s.tell(op(opKey, room, stream))
	}
}

// up takes a piece from someone and copies it to everybody else in the room who wants it.
func (h *callHub) up(room roomKey, at string, stream, flags byte, body []byte) {
	if stream == 0 || stream >= streamCount || len(body) > pieceSize+64 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	seats := h.rooms[room]
	from := seats[at]
	if from == nil {
		return
	}
	if from.link != nil && !from.rate.take(float64(len(body)), seatRate, 3*seatRate) {
		for _, s := range seats {
			s.broken[lane{at, stream}] = true
		}
		h.askKey(room, from, stream)
		return
	}
	data := op(opDown, room, byte(len(at)))
	data = append(append(append(data, at...), stream, flags), body...)
	for _, s := range seats {
		if s == from {
			continue
		}
		k := lane{at, stream}
		if bit := wantBit(stream); bit != 0 && s.wants[at]&bit == 0 {
			if isVideo(stream) {
				s.broken[k] = true
			}
			continue
		}
		if !isVideo(stream) {
			s.put(stream, data)
			continue
		}
		from.sent[stream]++
		if s.broken[k] {
			if flags&(pieceKey|pieceFirst) != pieceKey|pieceFirst {
				from.lost[stream]++
				h.askKey(room, from, stream)
				continue
			}
			delete(s.broken, k)
		}
		if !s.put(stream, data) {
			from.lost[stream]++
			s.broken[k] = true
			continue
		}
		h.count += int64(len(data))
	}
}

func (h *callHub) subs(room roomKey, at string, list map[string]byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	seats := h.rooms[room]
	s := seats[at]
	if s == nil || len(list) > maxSeats {
		return
	}
	for u, mask := range list {
		for _, st := range []byte{StreamCam, StreamScreen} {
			if mask&wantBit(st) != 0 && s.wants[u]&wantBit(st) == 0 {
				s.broken[lane{u, st}] = true // starts with a whole picture
				h.askKey(room, seats[u], st)
			}
		}
	}
	s.wants = list
}

func (h *callHub) key(room roomKey, at string, stream byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.askKey(room, h.rooms[room][at], stream)
}

// onCall handles what arrives through a link, whether we are in the middle or at the end.
func (e *Engine) onCall(l *Link, data []byte) {
	if len(data) < 17 {
		return
	}
	kind, room, rest, at := data[0], roomKey(data[1:17]), data[17:], l.at()
	h := &e.hub
	switch kind {
	case opJoin:
		if e.lends(room, l.Peer, string(rest)) && h.sit(room, at, l, nil) {
			l.Send(prioHigh, frCall, op(opOK, room))
		} else {
			l.Send(prioHigh, frCall, op(opNo, room))
		}
	case opLeave:
		h.leave(room, at)
	case opUp:
		if len(rest) > 2 {
			h.up(room, at, rest[0], rest[1], rest[2:])
		}
	case opSubs:
		var list map[string]byte
		if len(rest) < 64<<10 && json.Unmarshal(rest, &list) == nil && list != nil {
			h.subs(room, at, list)
		}
	case opKey:
		if len(rest) > 1 {
			h.key(room, string(rest[1:]), rest[0])
			return
		}
		e.onRelay(at, data)
	default:
		e.onRelay(at, data)
	}
}

// lends tells whether we copy the pieces of a room for someone.
func (e *Engine) lends(room roomKey, user, topic string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return false
	}
	if k := &e.keeper; k.on {
		t := k.topics[topic]
		// Nobody can guess the name of a room: whoever knows it is in the call of someone we serve.
		return k.keepsFor(user) || t != nil && len(t.items) > 0 || e.hub.open(room)
	}
	v := &e.voice
	return v.space != "" && v.offer() > 0 && e.callRoom() == room && v.users[v.space][user] != nil && v.users[v.space][user].ch == v.ch
}

// ---------------------------------------------------------------------------
// At the end
// ---------------------------------------------------------------------------

// callKeys are the keys that someone in the call seals with.
type callKeys struct {
	run  string // changes when they start again
	kid  uint32
	key  []byte
	seal map[uint32]cipher.AEAD
	last [streamCount]uint64
	part [streamCount][]byte
	hurt [streamCount]bool // a piece is missing: wait for a whole picture
}

// callMedia is our side of a call that goes through someone. It has its own lock because sound
// cannot wait for the rest. It may be taken while holding Engine.mu, never the other way round.
type callMedia struct {
	send   sync.Mutex // one piece after another; taken before mu
	show   sync.Mutex // the same for what arrives
	mu     sync.Mutex
	via    string // who is in the middle
	room   roomKey
	link   *Link // nil when it is us
	joined bool
	asked  time.Time // last time we said that we are here
	since  time.Time // when we asked to get in
	bad    map[string]time.Time
	why    time.Time // since when it would be good to have someone in the middle
	split  time.Time // since when someone in the call is with somebody else in the middle
	noes   int       // times in a row that we were not let in
	pause  time.Time // until when we wait before trying again

	run    string
	kid    uint32
	key    []byte
	seal   cipher.AEAD
	nextID uint32
	next   []byte // it replaces the key in a moment, once everyone has it
	nextAt time.Time
	n      [streamCount]uint64
	told   map[string]string // who has our key, and in which session
	theirs map[string]*callKeys
	lost   map[string]time.Time // whose key we asked for
	subs   map[string]byte
	cut    [streamCount]bool // we dropped something of ours
	out    []MediaPiece
	timer  *time.Timer
}

// MediaPiece is something that someone sent through the middle, already open.
type MediaPiece struct {
	From   string `json:"from"`
	Stream byte   `json:"s"`
	Key    bool   `json:"k,omitempty"`
	Data   []byte `json:"d"`
}

func sealer(key []byte) cipher.AEAD {
	a, _ := chacha20poly1305.New(key)
	return a
}

// forward gives the key that comes after another one. Whoever gets it cannot go back.
func forward(key []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("vh3/call-next"))
	return h.Sum(nil)
}

func callExtra(room roomKey, at string, stream, flags byte) []byte {
	out := append([]byte("vh3/call|"), room[:]...)
	return append(append(out, stream, flags), at...)
}

func callNonce(kid uint32, n uint64) []byte {
	return binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint32(make([]byte, 0, 12), kid), n)
}

// callRoom names the call without saying which one it is. Only members can work it out.
func (e *Engine) callRoom() (room roomKey) {
	s := e.spaces[e.voice.space]
	if s == nil {
		return
	}
	h := hmac.New(sha256.New, s.secret)
	h.Write([]byte("vh3/call|" + e.voice.ch))
	copy(room[:], h.Sum(nil))
	return
}

func (v *voiceState) offer() int { return v.flags.Offer }

// inCall lists the devices in our call, the first to arrive first. Ours is among them.
func (e *Engine) inCall() []*voiceUser {
	v := &e.voice
	out := []*voiceUser{{user: e.me, dev: e.dev, ch: v.ch, flags: v.flags, at: v.at}}
	for u, x := range v.users[v.space] {
		if x.ch == v.ch && u != e.me {
			x.user = u
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].at != out[j].at {
			return out[i].at < out[j].at
		}
		return out[i].user < out[j].user
	})
	return out
}

// hintOf finds the address of a node that others in the call know about.
func (e *Engine) hintOf(node string) (PeerHint, bool) {
	if s := e.spaces[e.voice.space]; s != nil {
		for _, n := range s.st.Meta.Nodes {
			if n.User == node {
				return n, true
			}
		}
	}
	for u, x := range e.voice.users[e.voice.space] {
		if x.ch != e.voice.ch {
			continue
		}
		if p := e.people.known[u]; p != nil {
			for _, d := range p.devs {
				for _, n := range d.card.Nodes {
					if n.User == node {
						return n, true
					}
				}
			}
		}
	}
	return PeerHint{}, false
}

// callTargets says who we want to be linked with because of the call.
func (e *Engine) callTargets(want map[string]int) {
	if e.voice.space == "" {
		return
	}
	for i, x := range e.inCall() {
		if x.user != e.me && i < 25 {
			want[x.user] = max(want[x.user], 55)
		}
		if n := userOf(x.flags.Via); n != "" && n != e.me && ValidUserID(n) {
			want[n] = max(want[n], 75)
			if h, ok := e.hintOf(n); ok {
				e.person(n).Hint = h
			}
		}
	}
}

func (e *Engine) callPolicy() string {
	if e.cfg.CallRelay == nil {
		return "auto"
	}
	return e.cfg.CallRelay()
}

// middle chooses who could be in the middle of our call: a node first, then someone in it.
func (e *Engine) middle(list []*voiceUser, now time.Time) string {
	m := &e.voice.media
	usable := func(at string) *Link {
		if now.Before(m.bad[at]) {
			return nil
		}
		return e.node.LinkTo(at)
	}
	var nodes []string
	if s := e.spaces[e.voice.space]; s != nil {
		for _, n := range s.st.Meta.Nodes {
			nodes = append(nodes, n.User)
		}
		if s.Kind != KindCommunity {
			for _, n := range e.nodes {
				nodes = append(nodes, n.User)
			}
		}
	}
	for _, n := range nodes {
		if l := usable(n); l != nil && !now.Before(m.bad[l.at()]) {
			return l.at()
		}
	}
	for _, least := range []int{2, 1} {
		if least == 1 && len(list) > fewPeople {
			break
		}
		for _, x := range list {
			at := address(x.user, x.dev)
			if x.flags.Offer < least {
				continue
			}
			if x.user == e.me {
				if len(list) > 1 && !now.Before(m.bad[at]) {
					return at
				}
			} else if l := usable(at); l != nil && (least == 1 || l.Kind != KindTor) {
				return at
			}
		}
	}
	return ""
}

// callSync keeps our side of the call in order: who is in the middle and who has our key.
func (e *Engine) callSync(now time.Time) {
	v := &e.voice
	m := &v.media
	if v.space == "" || e.keeper.on {
		return
	}
	list := e.inCall()
	want, announced := len(list) >= manyPeople || m.via != "" && len(list) > fewPeople, ""
	rank := 0
	for i, x := range list {
		want = want || x.flags.Relay || x.flags.Need
		if x.user == e.me {
			rank = i
		}
		if announced == "" && x.flags.Via != "" && !now.Before(m.bad[x.flags.Via]) {
			announced = x.flags.Via
		}
	}
	if !want || len(list) < 2 || e.callPolicy() == "off" {
		m.why = time.Time{}
		e.leaveMiddle("")
		return
	}
	if m.why.IsZero() {
		m.why = now
	}
	if now.Before(m.pause) {
		return
	}
	wait, patience, giveUp := time.Duration(min(rank, 3))*1500*time.Millisecond, 6*time.Second, 14*time.Second
	if e.cfg.Fast {
		wait, giveUp = wait/5, 2*time.Second
	}
	// Someone who arrived before us already chose: everybody in the same place.
	near := announced != "" && (userOf(announced) == e.me || e.node.LinkTo(announced) != nil)
	if near && announced != m.via {
		e.leaveMiddle("")
		e.enterMiddle(announced, now)
	} else if m.via == "" && (announced == "" && now.Sub(m.why) >= wait || !near && now.Sub(m.why) > giveUp) {
		if at := e.middle(list, now); at != "" {
			e.enterMiddle(at, now)
		}
	}
	// Some cannot get to the one that arrived first: then the first ones move to where the rest are.
	other := ""
	for _, x := range list {
		if v := x.flags.Via; m.joined && announced == m.via && v != "" && v != m.via && !now.Before(m.bad[v]) && (userOf(v) == e.me || e.node.LinkTo(v) != nil) {
			other = v
		}
	}
	long := 8 * time.Second
	if e.cfg.Fast {
		long = 2 * time.Second
	}
	switch {
	case other == "":
		m.split = time.Time{}
	case m.split.IsZero():
		m.split = now
	case now.Sub(m.split) > long:
		m.split = time.Time{}
		m.bad[m.via] = now.Add(time.Minute)
		e.leaveMiddle("")
		e.enterMiddle(other, now)
	}
	if m.via == "" {
		return
	}
	if m.link != nil && (m.link.Closed() || !m.joined && now.Sub(m.since) > patience) {
		if !m.link.Closed() {
			m.bad[m.via] = now.Add(time.Minute)
		}
		e.leaveMiddle("")
		return
	}
	if now.Sub(m.asked) > 7*time.Second {
		e.callKnock(now)
	}
	e.shareCallKey(list, now)
}

func (e *Engine) callKnock(now time.Time) {
	m := &e.voice.media
	m.asked = now
	if m.link != nil {
		m.link.Send(prioHigh, frCall, op(opJoin, m.room, []byte(topicName(e.spaces[e.voice.space].secret))...))
	}
}

func (e *Engine) enterMiddle(at string, now time.Time) {
	v := &e.voice
	m := &v.media
	var l *Link
	if userOf(at) != e.me {
		if l = e.node.LinkTo(at); l == nil {
			return
		}
	} else if at != address(e.me, e.dev) || v.offer() == 0 {
		return
	}
	m.mu.Lock()
	m.via, m.link, m.room, m.joined, m.since = at, l, e.callRoom(), false, now
	m.run, m.kid, m.key = randID(6), 1<<16, randBytes(32)
	m.seal, m.next, m.n = sealer(m.key), nil, [streamCount]uint64{}
	m.told, m.theirs, m.lost = map[string]string{}, map[string]*callKeys{}, map[string]time.Time{}
	m.cut = [streamCount]bool{}
	m.mu.Unlock()
	if l == nil {
		me := address(e.me, e.dev)
		if e.hub.sit(m.room, me, nil, func(b []byte) { e.fromHub(me, b) }) {
			e.gotIn()
		}
		return
	}
	e.callKnock(now)
}

// fromHub takes what our own hub has for us. It runs with the lock of the hub, so nothing in there may
// wait for the engine.
func (e *Engine) fromHub(at string, data []byte) {
	if data[0] == opDown {
		e.onRelay(at, data)
		return
	}
	go e.onRelay(at, data)
}

func (e *Engine) gotIn() {
	v := &e.voice
	m := &v.media
	m.mu.Lock()
	was := m.joined
	m.joined = true
	m.mu.Unlock()
	m.noes = 0
	e.sendSubs()
	if was {
		return
	}
	v.flags.Via = m.via
	e.voiceBeat()
	e.voiceChanged(v.space)
	e.relayChanged()
	e.shareCallKey(e.inCall(), time.Now())
}

func (e *Engine) relayChanged() {
	m := &e.voice.media
	u := userOf(m.via)
	out := map[string]any{"via": "", "node": false, "me": false}
	if m.via != "" && m.joined {
		_, node := e.hintOf(u)
		out = map[string]any{"via": u, "node": node || e.ownNode(u) != nil, "me": u == e.me}
	}
	e.emit("voice.relay", out)
}

// leaveMiddle goes back to calling one by one.
func (e *Engine) leaveMiddle(why string) {
	v := &e.voice
	m := &v.media
	if m.via == "" {
		return
	}
	if m.link != nil {
		m.link.Send(prioHigh, frCall, op(opLeave, m.room))
	} else {
		e.hub.close(m.room)
	}
	if why != "" {
		m.bad[m.via] = time.Now().Add(time.Minute)
	}
	m.mu.Lock()
	m.via, m.link, m.joined, m.theirs, m.key, m.next, m.seal = "", nil, false, nil, nil, nil, nil
	m.mu.Unlock()
	if v.flags.Via != "" {
		v.flags.Via = ""
		if v.space != "" {
			e.voiceBeat()
			e.voiceChanged(v.space)
		}
	}
	e.relayChanged()
}

type callKeyMsg struct {
	S   string `json:"s"`
	Ch  string `json:"ch"`
	Run string `json:"r,omitempty"`
	Kid uint32 `json:"i,omitempty"`
	Key []byte `json:"k,omitempty"` // empty: give me yours
}

// shareCallKey gives our key to whoever arrived, and changes it when someone left.
func (e *Engine) shareCallKey(list []*voiceUser, now time.Time) {
	v := &e.voice
	m := &v.media
	if m.via == "" || !m.joined {
		return
	}
	here := map[string]string{}
	for _, x := range list {
		if x.user != e.me && x.flags.Via != "" {
			here[address(x.user, x.dev)] = x.flags.Sess
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	gone, fresh := false, false
	for at, sess := range m.told {
		if here[at] != sess {
			delete(m.told, at)
			gone = true
		}
	}
	for at := range m.theirs {
		if _, ok := here[at]; !ok && v.users[v.space][userOf(at)] == nil {
			delete(m.theirs, at)
		}
	}
	for at := range here {
		fresh = fresh || m.told[at] == ""
	}
	if gone { // a new one that has nothing to do with the last
		id := m.kid
		if m.next != nil {
			id = m.nextID
		}
		m.nextID, m.next = (id>>16+1)<<16, randBytes(32)
		m.nextAt = now.Add(700 * time.Millisecond)
		clear(m.told)
	} else if fresh && len(m.told) > 0 { // those who are here work it out; the new one cannot go back
		if m.next != nil {
			m.nextID, m.next = m.nextID+1, forward(m.next)
		} else {
			m.kid, m.key = m.kid+1, forward(m.key)
			m.seal = sealer(m.key)
		}
	}
	kid, key := m.kid, m.key
	if m.next != nil {
		kid, key = m.nextID, m.next
	}
	for at, sess := range here {
		if m.told[at] == "" && e.send(at, "vk", callKeyMsg{v.space, v.ch, m.run, kid, key}) {
			if sess == "" {
				sess = "-"
			}
			m.told[at] = sess
		}
	}
}

// onCallKey takes the key of someone in the call, or gives them ours again.
func (e *Engine) onCallKey(at string, body json.RawMessage) {
	var k callKeyMsg
	v := &e.voice
	if json.Unmarshal(body, &k) != nil || k.S != v.space || k.Ch != v.ch || v.space == "" || userOf(at) == e.me {
		return
	}
	if s := e.spaces[k.S]; s == nil || !s.st.can(userOf(at), s.st.Channels[k.Ch], time.Now().UnixMilli(), PView|PConnect) {
		return
	}
	m := &v.media
	if len(k.Key) == 0 {
		x := v.users[v.space][userOf(at)]
		if x != nil && x.dev == deviceOf(at) && x.ch == v.ch {
			m.mu.Lock()
			run, kid, key := m.run, m.kid, m.key
			m.mu.Unlock()
			if key != nil {
				e.send(at, "vk", callKeyMsg{v.space, v.ch, run, kid, key})
			}
		}
		return
	}
	if len(k.Key) != 32 || k.Run == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.theirs == nil {
		return // we are not in the middle of anything: they will be asked
	}
	c := m.theirs[at]
	if c == nil || c.run != k.Run {
		c = &callKeys{run: k.Run, seal: map[uint32]cipher.AEAD{}}
		m.theirs[at] = c
	}
	if k.Kid>>16 >= c.kid>>16 && c.seal[k.Kid] == nil {
		c.learn(k.Kid, k.Key)
	}
}

func (c *callKeys) learn(kid uint32, key []byte) {
	c.kid, c.key = kid, key
	c.seal[kid] = sealer(key)
	for old := range c.seal {
		if len(c.seal) > 4 && old != kid && old+1 != kid {
			delete(c.seal, old)
		}
	}
}

// find gives the key with a number, working it out from an earlier one when it can.
func (c *callKeys) find(kid uint32) cipher.AEAD {
	if a := c.seal[kid]; a != nil {
		return a
	}
	if c.key == nil || kid <= c.kid || kid>>16 != c.kid>>16 || kid-c.kid > 256 {
		return nil
	}
	id, key := c.kid, c.key
	for ; id < kid; id++ {
		key = forward(key)
	}
	c.learn(kid, key)
	return c.seal[kid]
}

// sendSubs tells whoever is in the middle whose video we are looking at.
func (e *Engine) sendSubs() {
	m := &e.voice.media
	list := m.subs
	if list == nil {
		list = map[string]byte{}
	}
	if m.link != nil {
		raw, _ := json.Marshal(list)
		m.link.Send(prioHigh, frCall, op(opSubs, m.room, raw...))
	} else if m.via != "" {
		e.hub.subs(m.room, address(e.me, e.dev), list)
	}
}

// Watch says whose camera (1) and screen (2) we have in front.
func (e *Engine) Watch(users map[string]byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	list := map[string]byte{}
	for u, mask := range users {
		if x := e.voice.users[e.voice.space][u]; x != nil && mask&3 != 0 {
			list[address(u, x.dev)] = mask & 3
		}
	}
	e.voice.media.subs = list
	if e.voice.media.joined {
		e.sendSubs()
	}
}

// AskPicture asks someone for a whole picture because ours broke.
func (e *Engine) AskPicture(user string, stream byte) {
	e.mu.Lock()
	x := e.voice.users[e.voice.space][user]
	at, m := "", &e.voice.media
	if x != nil {
		at = address(user, x.dev)
	}
	via, link, room := m.via, m.link, m.room
	e.mu.Unlock()
	if at == "" || via == "" || !isVideo(stream) {
		return
	}
	if link == nil {
		e.hub.key(room, at, stream)
	} else {
		link.Send(prioHigh, frCall, op(opKey, room, append([]byte{stream}, at...)...))
	}
}

// SendMedia seals something of ours and leaves it with whoever is in the middle.
func (e *Engine) SendMedia(stream byte, key bool, data []byte) {
	if stream == 0 || stream >= streamCount || len(data) == 0 || len(data) > maxPicture {
		return
	}
	m := &e.voice.media
	m.send.Lock()
	defer m.send.Unlock()
	m.mu.Lock()
	if !m.joined || m.seal == nil {
		m.mu.Unlock()
		return
	}
	if m.next != nil && time.Now().After(m.nextAt) {
		m.kid, m.key, m.next = m.nextID, m.next, nil
		m.seal = sealer(m.key)
	}
	link, room, me := m.link, m.room, address(e.me, e.dev)
	ask := false
	if isVideo(stream) && m.cut[stream] {
		if !key {
			m.mu.Unlock()
			return
		}
		m.cut[stream] = false
	}
	type piece struct {
		flags byte
		body  []byte
	}
	var ours []piece // for our own hub, which must not wait for us
	for first := true; len(data) > 0; first = false {
		n := min(len(data), pieceSize)
		flags := byte(0)
		if key {
			flags |= pieceKey
		}
		if first {
			flags |= pieceFirst
		}
		if n == len(data) {
			flags |= pieceLast
		}
		m.n[stream]++
		count := uint64(stream)<<56 | m.n[stream]
		nonce := callNonce(m.kid, count)
		body := m.seal.Seal(append(make([]byte, 0, 12+n+16), nonce...), nonce, data[:n], callExtra(room, me, stream, flags))
		data = data[n:]
		if link == nil {
			ours = append(ours, piece{flags, body})
		} else if !link.carry(stream, op(opUp, room, append([]byte{stream, flags}, body...)...)) && isVideo(stream) {
			m.cut[stream], ask = true, true
			break
		}
	}
	m.mu.Unlock()
	for _, p := range ours {
		e.hub.up(room, me, stream, p.flags, p.body)
	}
	if ask {
		e.emit("voice.key", map[string]any{"s": stream, "late": true})
	}
}

// onRelay handles what whoever is in the middle has for us.
func (e *Engine) onRelay(at string, data []byte) {
	kind, room, rest := data[0], roomKey(data[1:17]), data[17:]
	m := &e.voice.media
	if kind == opDown {
		e.onPiece(at, room, rest)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if m.via != at || m.room != room {
		return
	}
	switch kind {
	case opOK:
		e.gotIn()
	case opNo:
		// Whoever is in the middle may not know yet that we are in the call: insist a little.
		if m.noes++; !m.joined && m.noes < 5 {
			m.pause = time.Now().Add(time.Duration(m.noes) * 600 * time.Millisecond)
			e.leaveMiddle("")
		} else {
			m.noes = 0
			e.leaveMiddle("refused")
		}
	case opKey:
		if len(rest) == 1 {
			e.emit("voice.key", map[string]any{"s": rest[0]})
		}
	case opWant:
		if len(rest) == 3 {
			lag := int64(0)
			if m.link != nil {
				lag = m.link.lag().Milliseconds()
			}
			e.emit("voice.want", map[string]any{"cam": rest[0]&1 != 0, "screen": rest[0]&2 != 0, "lostCam": rest[1], "lostScreen": rest[2], "lag": lag})
		}
	}
}

func (e *Engine) onPiece(via string, room roomKey, rest []byte) {
	if len(rest) < 1 || len(rest) < 1+int(rest[0])+2+12+16 {
		return
	}
	n := 1 + int(rest[0])
	from, stream, flags, body := string(rest[1:n]), rest[n], rest[n+1], rest[n+2:]
	if stream == 0 || stream >= streamCount {
		return
	}
	m := &e.voice.media
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.via != via || m.room != room || m.theirs == nil {
		return
	}
	c := m.theirs[from]
	kid, count := binary.BigEndian.Uint32(body), binary.BigEndian.Uint64(body[4:])
	var plain []byte
	open := false
	if c != nil {
		if a := c.find(kid); a != nil {
			var err error
			plain, err = a.Open(nil, body[:12], body[12:], callExtra(room, from, stream, flags))
			open = err == nil
		}
	}
	if !open { // their key got lost on the way
		if time.Since(m.lost[from]) > time.Second && len(m.lost) < 4*maxSeats {
			m.lost[from] = time.Now()
			go e.askCallKey(from)
		}
		return
	}
	if count>>56 != uint64(stream) || count <= c.last[stream] {
		return
	}
	gap := c.last[stream] != 0 && count != c.last[stream]+1 || c.last[stream] == 0 && flags&pieceFirst == 0
	c.last[stream] = count
	if gap {
		c.part[stream] = nil
		c.hurt[stream] = isVideo(stream)
	}
	if flags&pieceFirst != 0 {
		c.part[stream] = make([]byte, 0, len(plain))
		if flags&pieceKey != 0 {
			c.hurt[stream] = false
		}
	}
	if c.part[stream] == nil || c.hurt[stream] || len(c.part[stream])+len(plain) > maxPicture {
		c.part[stream] = nil
		return
	}
	c.part[stream] = append(c.part[stream], plain...)
	if flags&pieceLast == 0 {
		return
	}
	m.out = append(m.out, MediaPiece{userOf(from), stream, flags&pieceKey != 0, c.part[stream]})
	c.part[stream] = nil
	if m.timer == nil { // several at once cost less
		m.timer = time.AfterFunc(8*time.Millisecond, func() {
			m.show.Lock()
			defer m.show.Unlock()
			m.mu.Lock()
			list := m.out
			m.out, m.timer = nil, nil
			m.mu.Unlock()
			e.emit("voice.media", list)
		})
	}
}

func (e *Engine) askCallKey(at string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if x := e.voice.users[e.voice.space][userOf(at)]; x != nil && x.dev == deviceOf(at) {
		e.send(at, "vk", callKeyMsg{S: e.voice.space, Ch: e.voice.ch})
	}
}

// CallTraffic tells how many bytes of others we passed on.
func (e *Engine) CallTraffic() int64 {
	e.hub.mu.Lock()
	defer e.hub.mu.Unlock()
	return e.hub.count
}
