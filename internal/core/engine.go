package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"math/rand"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Config is what the engine needs from the rest of the app.
type Config struct {
	Store    Storage
	ID       *Identity
	Device   string
	Host     string // "" listens on every interface
	Port     int
	DialTor  func(ctx context.Context, addr string) (net.Conn, error)
	DialBT   func(ctx context.Context, addr string, channel int) (net.Conn, error)
	RouteAll func() bool
	Relay    func() bool
	Self     func() PeerHint                        // our own addresses right now
	Emit     func(n uint64, event string, data any) // n grows by one
	Fast     bool                                   // tests: shorter timers

	App        string // version of the program
	DeviceName string
	Platform   string
	Keeper     bool        // an always-on node: it keeps sealed things for its owner
	Keep       func() bool // keep files for friends who are away
	Direct     func() bool // internet addresses may be shown to friends
	Candidates func(ctx context.Context) []string
	Punch      func(ctx context.Context, token [16]byte, addrs []string, caller bool) (net.Conn, error)
	Judge      func(sheet []byte, size int64) (key []byte, ok bool) // is this a signed version we want
	Prove      func(sheet []byte, program io.ReadSeeker) error      // does the program match its sheet
	Heard      func(Heard)                                          // what our bots hear; it must not wait
	CallRelay  func() string                                        // auto, always, off
	Lend       func() int                                           // how good we are in the middle of a call: 0 no, 1 for a couple of people, 2 yes
}

// entry is what is remembered about a space besides its events.
type entry struct {
	ID      string                       `json:"id"`
	Kind    string                       `json:"kind"`
	Peer    string                       `json:"peer,omitempty"`
	Secret  []byte                       `json:"secret,omitempty"`
	Keys    map[string][]byte            `json:"keys,omitempty"`
	ChKeys  map[string]map[string][]byte `json:"chKeys,omitempty"`
	Added   int64                        `json:"added"`
	Hidden  bool                         `json:"hidden,omitempty"` // closed conversation
	Device  string                       `json:"device"`           // our log in this space
	Home    string                       `json:"home"`             // data folder that log belongs to
	Closed  int64                        `json:"closed,omitempty"` // deleted by its owner
	Joining *joining                     `json:"joining,omitempty"`
	Mute    int64                        `json:"mute,omitempty"`   // until (ms); -1 forever
	Notify  string                       `json:"notify,omitempty"` // all, mentions, none
	ChMute  map[string]string            `json:"chMute,omitempty"` // channel -> all, mentions, none
	Topics  map[string]*topicMark        `json:"topics,omitempty"` // node -> how far we are with it
	Fresh   bool                         `json:"fresh,omitempty"`  // came from another device of ours and still empty
}

type joining struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Icon  string `json:"icon,omitempty"`
	Error string `json:"error,omitempty"`
}

type mark struct {
	At int64  `json:"at"`
	ID string `json:"id"`
}

type spacesDoc struct {
	Entries []*entry          `json:"entries"`
	Rail    []string          `json:"rail"`
	Reads   map[string]mark   `json:"reads"` // space|channel -> last read message
	Folders []json.RawMessage `json:"folders,omitempty"`

	Nodes     []*ownNode            `json:"nodes,omitempty"`
	AcctMarks map[string]*topicMark `json:"acctMarks,omitempty"`
}

type pulling struct {
	user  string
	until time.Time
}

// Engine is the whole app without its window: spaces, people, files and calls.
type Engine struct {
	cfg  Config
	id   *Identity
	me   string
	dev  string // this device
	node *Node
	port atomic.Int32

	keyMu sync.RWMutex // of pre
	pre   []*preKey
	sess  sessions

	tokMu        sync.RWMutex // of tokens and tags
	tokens       map[routeID]tokenOwner
	tags         map[routeID]bool
	tokenEpoch   uint64
	tokenPeople  int
	tagDay       uint64
	tagged       map[string]bool
	beacon       []byte
	nearKey      []byte
	beaconsStale bool

	mu      sync.Mutex
	spaces  map[string]*Space
	entries map[string]*entry
	rail    []string
	folders []json.RawMessage
	reads   map[string]mark
	pulls   map[string]*pulling // one download at a time per space
	guests  map[string]time.Time
	acked   map[string]map[string]uint64 // space -> our device -> last number someone else has
	touched map[string]bool              // spaces whose view must be sent again
	newsAt  map[string]time.Time         // spaces whose digest must be announced
	asked   map[string]time.Time         // rate limit for key and card requests
	saveAt  time.Time
	people  people
	files   *fileStore
	voice   voiceState
	hub     callHub
	closed  bool
	typing  map[string]time.Time
	boards  map[string]*Board

	acct      map[string]*acctItem // what the devices of this account share
	acctBusy  bool
	arrived   []string // spaces that just came from another device
	acctMarks map[string]*topicMark
	pairing   *pairing
	nodes     []*ownNode
	claiming  *NodeCode
	keeper    keeper
	depot     map[string]*keptFile
	offers    map[string]map[string]bool // file -> who keeps it for us
	held      map[string]map[string]bool // file of ours -> who keeps it
	punch     map[string]*punchState
	program   []updateNews
	staleAt   map[string]time.Time // spaces that need a new key
	dropped   map[string]bool      // spaces left in this device, to tell the others
	told      map[string]int64     // reminders already given
	self      PeerHint             // our addresses the last time we looked
	started   time.Time

	outMu   sync.Mutex
	outCond *sync.Cond
	out     []outEvent
	outN    uint64
	ctx     context.Context
	stop    context.CancelFunc
	wg      sync.WaitGroup
}

type outEvent struct {
	n    uint64
	name string
	data any
}

// New loads everything from disk. Call Start to go online.
func New(cfg Config) (*Engine, error) {
	e := &Engine{cfg: cfg, id: cfg.ID, me: cfg.ID.ID, dev: cfg.Device, nearKey: newNearKey(), punch: map[string]*punchState{}, staleAt: map[string]time.Time{}, dropped: map[string]bool{}, told: map[string]int64{}, started: time.Now(), acctMarks: map[string]*topicMark{}, spaces: map[string]*Space{}, entries: map[string]*entry{},
		reads: map[string]mark{}, pulls: map[string]*pulling{}, guests: map[string]time.Time{}, acked: map[string]map[string]uint64{},
		touched: map[string]bool{}, newsAt: map[string]time.Time{}, asked: map[string]time.Time{}, typing: map[string]time.Time{},
		boards: map[string]*Board{}}
	e.outCond = sync.NewCond(&e.outMu)
	e.ctx, e.stop = context.WithCancel(context.Background())
	if cfg.Self == nil {
		e.cfg.Self = func() PeerHint { return PeerHint{} }
	}
	e.sess.init()
	for _, load := range []func() error{e.loadKeys, e.loadPeople, e.loadAccount, e.loadDepot} {
		if err := load(); err != nil {
			return nil, err
		}
	}
	e.voice.init()
	var err error
	if e.files, err = openFiles(e, cfg.Store.BlobDir()); err != nil {
		return nil, err
	}
	if err := e.loadUpdates(); err != nil {
		return nil, err
	}
	var doc spacesDoc
	if _, err := cfg.Store.LoadDoc("spaces", &doc); err != nil {
		return nil, err
	}
	if doc.Reads != nil {
		e.reads = doc.Reads
	}
	e.rail, e.folders, e.nodes = doc.Rail, doc.Folders, doc.Nodes
	if doc.AcctMarks != nil {
		e.acctMarks = doc.AcctMarks
	}
	if err := e.loadKeeper(); err != nil {
		return nil, err
	}
	for _, en := range doc.Entries {
		if en.Closed > 0 && time.Since(time.UnixMilli(en.Closed)) > 14*24*time.Hour {
			if l, err := cfg.Store.OpenLog(en.ID); err == nil {
				_ = l.Remove()
				_ = l.Close()
			}
			continue
		}
		if en.Device == "" || en.Home != cfg.Device { // restored from a backup: never reuse a log
			en.Device, en.Home = newDevice(), cfg.Device
			e.saveSoon()
		}
		e.entries[en.ID] = en
		if en.Secret == nil && en.Kind != KindDM {
			continue // still waiting to get in
		}
		if err := e.openSpace(en); err != nil {
			return nil, err
		}
	}
	e.node = newNode(NodeConfig{ID: e.id, Device: e.dev, DialTor: cfg.DialTor, DialBT: cfg.DialBT, RouteAll: cfg.RouteAll, Relay: cfg.Relay,
		Allow: e.allow, Targets: e.targets, OnLink: e.onLink, OnUnlink: e.onUnlink, OnFrame: e.onFrame, OnPacket: e.onPacket})
	var gift accountDoc
	if ok, err := cfg.Store.LoadDoc("account.new", &gift); err != nil {
		return nil, err
	} else if ok && len(gift.Items) > 0 { // first start of a device that was just added
		e.applyItems(gift.Items)
		if err := cfg.Store.SaveDoc("account.new", &accountDoc{}); err != nil {
			return nil, err
		}
	}
	e.refreshTables(time.Now())
	e.renewCard()
	e.wg.Add(1)
	go e.emitLoop()
	return e, nil
}

func (e *Engine) openSpace(en *entry) error {
	var s *Space
	if en.Kind == KindDM {
		var err error
		if s, err = newDMSpace(e.id, en.Peer, en.Device); err != nil {
			return err
		}
	} else {
		s = newSpace(en.ID, en.Kind, e.me, en.Device, en.Secret)
		for kid, k := range en.Keys {
			s.keys[kid] = k
		}
		if en.ChKeys != nil {
			s.chKeys = en.ChKeys
		}
	}
	log, err := e.cfg.Store.OpenLog(en.ID)
	if err != nil {
		return err
	}
	if err := s.load(log); err != nil {
		return err
	}
	if s.harvest(e.id, s.order) {
		s.dirty = true
		s.settle()
		e.keepKeys(s)
	}
	e.spaces[en.ID] = s
	return nil
}

// Start opens the listener and begins to look for people.
func (e *Engine) Start() (int, error) {
	port, err := e.node.listen(e.cfg.Host, e.cfg.Port)
	if err != nil {
		return 0, err
	}
	e.port.Store(int32(port))
	e.node.start()
	e.wg.Add(1)
	go e.loop()
	return port, nil
}

func (e *Engine) Port() int { return int(e.port.Load()) }

// Awake is for when the system let the app run again after freezing it.
func (e *Engine) Awake() {
	if port := e.node.awake(e.cfg.Host); port > 0 {
		e.port.Store(int32(port))
	}
}
func (e *Engine) Me() string {
	return e.me
}

// Close says goodbye, saves and stops.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.leaveVoiceLocked()
	e.sendPresence(true)
	e.mu.Unlock()
	time.Sleep(60 * time.Millisecond)
	e.node.close()
	e.stop()
	e.files.close()
	e.outMu.Lock()
	e.outCond.Broadcast()
	e.outMu.Unlock()
	e.wg.Wait()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.spaces {
		_ = s.flush()
		if !s.compactAt.IsZero() {
			_ = s.compact()
		}
		if s.log != nil {
			_ = s.log.Close()
		}
	}
	e.save()
	e.savePeople()
}

// ---------------------------------------------------------------------------
// Talking to the interface
// ---------------------------------------------------------------------------

func (e *Engine) emit(name string, data any) {
	e.outMu.Lock()
	e.outN++
	if len(e.out) < 20000 {
		e.out = append(e.out, outEvent{e.outN, name, data})
	}
	e.outMu.Unlock()
	e.outCond.Signal()
}

func (e *Engine) emitLoop() {
	defer e.wg.Done()
	for {
		e.outMu.Lock()
		for len(e.out) == 0 && e.ctx.Err() == nil {
			e.outCond.Wait()
		}
		batch := e.out
		e.out = nil
		e.outMu.Unlock()
		if e.cfg.Emit != nil {
			for _, ev := range batch {
				e.cfg.Emit(ev.n, ev.name, ev.data)
			}
		}
		if e.ctx.Err() != nil {
			return
		}
	}
}

func (e *Engine) touch(space string) { e.touched[space] = true }

func (e *Engine) saveSoon() {
	if e.saveAt.IsZero() {
		e.saveAt = time.Now().Add(900 * time.Millisecond)
	}
}

// Flush writes to disk whatever was waiting.
func (e *Engine) Flush() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.save()
	e.savePeople()
	for _, s := range e.spaces {
		_ = s.flush()
	}
}

func (e *Engine) save() {
	e.saveAt = time.Time{}
	doc := spacesDoc{Rail: e.rail, Reads: e.reads, Folders: e.folders, Nodes: e.nodes, AcctMarks: e.acctMarks}
	for _, en := range e.entries {
		doc.Entries = append(doc.Entries, en)
	}
	sort.Slice(doc.Entries, func(i, j int) bool { return doc.Entries[i].ID < doc.Entries[j].ID })
	if err := e.cfg.Store.SaveDoc("spaces", &doc); err != nil {
		e.emit("error", map[string]string{"code": "save_failed", "detail": err.Error()})
	}
	e.accountChanged()
}

func (e *Engine) keepKeys(s *Space) {
	if en := e.entries[s.ID]; en != nil && s.Kind != KindDM {
		en.Keys, en.ChKeys = s.keys, s.chKeys
		e.saveSoon()
	}
}

// ---------------------------------------------------------------------------
// Clockwork
// ---------------------------------------------------------------------------

func (e *Engine) loop() {
	defer e.wg.Done()
	e.lookAtSelf()
	fast := time.NewTicker(80 * time.Millisecond)
	slow := time.NewTicker(time.Second)
	defer fast.Stop()
	defer slow.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-fast.C:
			e.flushViews()
		case t := <-slow.C:
			if e.cfg.Fast || t.Unix()%5 == 0 {
				e.lookAtSelf()
			}
			e.second()
		}
	}
}

func (e *Engine) flushViews() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for id := range e.touched {
		delete(e.touched, id)
		if v := e.spaceView(id); v != nil {
			e.emit("space", v)
		} else {
			e.emit("space.gone", id)
		}
	}
	now := time.Now()
	if at := e.people.saveAt; !at.IsZero() && now.After(at) {
		e.savePeople()
	}
	for id, at := range e.newsAt {
		if now.After(at) {
			delete(e.newsAt, id)
			if s := e.spaces[id]; s != nil {
				e.announce(s, "")
			}
		}
	}
}

func (e *Engine) second() {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	for id, s := range e.spaces {
		if len(s.unsaved) > 0 {
			_ = s.flush()
		}
		if gone := s.expire(now.UnixMilli()); len(gone) > 0 {
			for _, m := range gone {
				e.emit("msg.del", map[string]any{"space": id, "ch": m.Ch, "ids": []string{m.ID}})
			}
			for room := range s.st.cleared {
				e.unreadChanged(s, room)
			}
			clear(s.st.cleared)
		}
		if !s.compactAt.IsZero() && now.After(s.compactAt) {
			_ = s.compact()
		}
		if p := e.pulls[id]; p != nil && now.After(p.until) {
			delete(e.pulls, id)
			e.pullSomeone(s, p.user)
		}
	}
	for k, at := range e.guests {
		if now.After(at) {
			delete(e.guests, k)
		}
	}
	for k, at := range e.asked {
		if now.Sub(at) > 10*time.Minute {
			delete(e.asked, k)
		}
	}
	for k, at := range e.typing {
		if now.After(at) {
			delete(e.typing, k)
		}
	}
	if !e.saveAt.IsZero() && now.After(e.saveAt) {
		e.save()
	}
	e.keysSecond(now)
	e.refreshTables(now)
	e.peopleSecond(now)
	e.voiceSecond(now)
	e.callSecond(now)
	e.planSecond(now)
	e.boardSecond(now)
	e.depotSecond(now)
	e.keeperSecond(now)
	e.punchSecond(now)
	// Anti-entropy: compare notes with one random member of each space now and then.
	every := 55
	if e.cfg.Fast {
		every = 3
	}
	for _, s := range e.spaces {
		if rand.Intn(every) == 0 {
			if l := e.someMember(s, ""); l != nil {
				e.sendJSON(l, "sy.hi", syncHello{s.ID, s.digest()})
			} else if u := e.farMember(s); u != "" {
				e.send(u, "sy.hi", syncHello{s.ID, s.digest()})
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Links
// ---------------------------------------------------------------------------

type wireMsg struct {
	T string          `json:"t"`
	B json.RawMessage `json:"b,omitempty"`
}

func (e *Engine) sendJSON(l *Link, typ string, body any) bool {
	raw, err := json.Marshal(body)
	if err != nil {
		return false
	}
	data, err := json.Marshal(wireMsg{typ, raw})
	if err != nil || len(data) > maxFrame-64 {
		return false
	}
	return l.Send(prioNormal, frMsg, data)
}

func (e *Engine) allow(user string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	f := e.people.friends[user]
	return !e.closed && (f == nil || f.State != "blocked")
}

func spaceTag(secret []byte, l *Link, sender string) (tag [16]byte) {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte("vh2/link-tag|"))
	h.Write(l.session[:])
	h.Write([]byte(sender))
	copy(tag[:], h.Sum(nil))
	return tag
}

// sendTags proves which spaces we are in. The other side recognises only the ones it is in too.
func (e *Engine) sendTags(l *Link) {
	var tags [][]byte
	for _, s := range e.spaces {
		t := spaceTag(s.secret, l, address(e.me, e.dev))
		tags = append(tags, t[:])
	}
	for len(tags)%16 != 0 || len(tags) == 0 {
		tags = append(tags, randBytes(16))
	}
	rand.Shuffle(len(tags), func(i, j int) { tags[i], tags[j] = tags[j], tags[i] })
	out := make([]byte, 0, len(tags)*16)
	for _, t := range tags {
		out = append(out, t...)
	}
	l.Send(prioHigh, frSpaces, out)
}

func (e *Engine) tagsChanged() {
	for _, l := range e.node.Links() {
		e.sendTags(l)
		e.matchTags(l)
	}
}

func (e *Engine) onLink(l *Link) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	if l.Peer == e.me && e.unlinkedDevice(l) {
		return
	}
	e.sendTags(l)
	e.greet(l)
}

func (e *Engine) onUnlink(l *Link) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, p := range e.pulls {
		if p.user == l.at() {
			delete(e.pulls, id)
			if s := e.spaces[id]; s != nil && !e.closed {
				e.pullSomeone(s, l.at())
			}
		}
	}
	e.files.unlinked(l)
	if e.node.LinkTo(l.at()) == nil {
		e.personUnlinked(l.at())
	}
	if e.ownNode(l.Peer) != nil {
		e.emit("nodes", e.nodeViews())
	}
	e.netTouched()
}

func (e *Engine) matchTags(l *Link) {
	for id, s := range e.spaces {
		if !l.shared[id] && l.tags[spaceTag(s.secret, l, l.at())] {
			l.shared[id] = true
			e.sendJSON(l, "sy.hi", syncHello{id, s.digest()})
			e.netTouched()
			if s.Kind != KindDM {
				e.shareCards(l, s)
			}
		}
	}
}

func (e *Engine) onFrame(l *Link, typ byte, data []byte) {
	switch typ {
	case frSpaces:
		if len(data)%16 != 0 || len(data) > 16*4096 {
			return
		}
		e.mu.Lock()
		l.tags = make(map[[16]byte]bool, len(data)/16)
		for ; len(data) > 0; data = data[16:] {
			l.tags[[16]byte(data[:16])] = true
		}
		e.matchTags(l)
		e.mu.Unlock()
	case frMsg:
		var m wireMsg
		if json.Unmarshal(data, &m) == nil {
			e.onMsg(l.at(), m.T, m.B, l)
		}
	case frEvents:
		if len(data) < 2 || len(data) < 2+int(data[1]) {
			return
		}
		n := 2 + int(data[1])
		e.onEvents(l.at(), string(data[2:n]), data[n:], data[0] == 1, true)
	case frChunk:
		e.files.onChunk(l, data)
	case frAudio:
		e.onAudio(l.at(), data)
	case frCall:
		e.onCall(l, data)
	}
}

// ---------------------------------------------------------------------------
// Sync
// ---------------------------------------------------------------------------

type syncHello struct {
	S string `json:"s"`
	D string `json:"d"`
}

type syncPull struct {
	S string                       `json:"s"`
	V map[string]map[string]uint64 `json:"v"`
}

type syncEvents struct {
	S string `json:"s"`
	E []byte `json:"e"`
	M bool   `json:"m,omitempty"`
}

// may tells whether someone is entitled to the events of a space.
func (e *Engine) may(s *Space, user string) bool {
	if s.st.Members[user] != nil || user == e.me {
		return true
	}
	until, ok := e.guests[s.ID+"|"+user]
	return ok && time.Now().Before(until) && s.st.Bans[user] == nil
}

// showOut reminds someone that they were removed. It returns false for people never seen before.
func (e *Engine) showOut(s *Space, user string) bool {
	if !s.st.Past[user] && s.st.Bans[user] == nil {
		return false
	}
	if e.once("out|"+s.ID+user, 30*time.Second) {
		for i := len(s.order) - 1; i >= 0; i-- {
			ev := s.order[i]
			if b, ok := ev.val.(*bUser); ok && b.User == user && (ev.Type == "kick" || ev.Type == "ban") {
				e.tellRemoved(s, user, ev)
				break
			}
		}
	}
	return true
}

func (e *Engine) someMember(s *Space, not string) *Link {
	var list []*Link
	for _, l := range e.node.Links() {
		if l.at() != not && l.shared[s.ID] && (s.st.Members[l.Peer] != nil || l.Peer == e.me) {
			list = append(list, l)
		}
	}
	if len(list) == 0 {
		return nil
	}
	return list[rand.Intn(len(list))]
}

// farMember finds a member who is around but only reachable through others.
func (e *Engine) farMember(s *Space) string {
	var list []string
	for u := range s.st.Members {
		if at := e.farAt(u); at != "" {
			list = append(list, at)
		}
	}
	if len(list) == 0 {
		return ""
	}
	return list[rand.Intn(len(list))]
}

// announce tells linked members how far we got, so they notice what they or we lack.
func (e *Engine) announce(s *Space, not string) {
	msg := syncHello{s.ID, s.digest()}
	for _, l := range e.node.Links() {
		if l.at() != not && l.shared[s.ID] && e.may(s, l.Peer) {
			e.sendJSON(l, "sy.hi", msg)
		}
	}
}

func (e *Engine) news(s *Space) {
	if _, ok := e.newsAt[s.ID]; !ok {
		wait := 900 * time.Millisecond
		if e.cfg.Fast {
			wait = 150 * time.Millisecond
		}
		e.newsAt[s.ID] = time.Now().Add(wait + time.Duration(rand.Intn(300))*time.Millisecond)
	}
}

func (e *Engine) pull(s *Space, user string) {
	if p := e.pulls[s.ID]; p != nil && time.Now().Before(p.until) {
		return
	}
	e.pulls[s.ID] = &pulling{user, time.Now().Add(40 * time.Second)}
	e.send(user, "sy.pull", syncPull{s.ID, s.vec()})
}

func (e *Engine) pullSomeone(s *Space, not string) {
	if l := e.someMember(s, not); l != nil {
		e.pull(s, l.at())
	}
}

func (e *Engine) onSync(at, typ string, body json.RawMessage, l *Link) {
	from := userOf(at)
	switch typ {
	case "sy.hi":
		var m syncHello
		if json.Unmarshal(body, &m) != nil {
			return
		}
		s := e.spaces[m.S]
		if s == nil || !e.may(s, from) {
			if s != nil && l != nil && l.shared[m.S] && !e.showOut(s, from) {
				e.pull(s, at) // a member we have not heard about: their log explains who they are
			}
			return
		}
		if m.D == s.digest() {
			if from != e.me {
				e.confirm(s, s.vec())
			}
			e.synced(s)
			return
		}
		e.pull(s, at)
	case "sy.pull":
		var m syncPull
		if json.Unmarshal(body, &m) != nil {
			return
		}
		s := e.spaces[m.S]
		if s == nil {
			return
		}
		if !e.may(s, from) {
			if l != nil && l.shared[m.S] && !e.showOut(s, from) && s.ahead(m.V) {
				e.pull(s, at)
			}
			return
		}
		if from != e.me {
			e.confirm(s, m.V)
		}
		list, more := s.missing(m.V)
		e.sendEvents(at, s, list, more)
		if s.ahead(m.V) {
			e.pull(s, at)
		}
	case "sy.ev":
		var m syncEvents
		if json.Unmarshal(body, &m) == nil {
			go e.onEvents(at, m.S, m.E, m.M, true)
		}
	}
}

// synced ends the first download of a space that came from another device of ours.
func (e *Engine) synced(s *Space) {
	if en := e.entries[s.ID]; en != nil && en.Fresh && s.st.Members[e.me] != nil {
		en.Fresh = false
		e.save()
		e.touch(s.ID)
	}
}

func (e *Engine) sendEvents(user string, s *Space, list []*Event, more bool) {
	l := e.node.LinkTo(user)
	if l == nil { // through other people: smaller bites
		var buf []byte
		for i, ev := range list {
			if len(buf)+ev.wireSize() > 90<<10 && i > 0 {
				more = true
				break
			}
			buf = appendEvent(buf, ev)
		}
		e.send(user, "sy.ev", syncEvents{s.ID, buf, more})
		return
	}
	buf := []byte{0, byte(len(s.ID))}
	if more {
		buf[0] = 1
	}
	buf = append(buf, s.ID...)
	for _, ev := range list {
		buf = appendEvent(buf, ev)
	}
	l.Send(prioNormal, frEvents, buf)
}

// onEvents receives a batch. answer means it replies to our request.
func (e *Engine) onEvents(from, space string, data []byte, more, answer bool) {
	list := readEvents(data)
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.spaces[space]
	if s == nil || e.closed {
		return
	}
	added := e.take(s, list, from)
	if !answer {
		return
	}
	if p := e.pulls[space]; p != nil && p.user == from {
		delete(e.pulls, space)
		if more && (added > 0 || len(list) == 0) {
			e.pull(s, from)
			e.touchSync(s)
			return
		}
		if !more {
			e.synced(s)
		}
		e.afterSync(s, from)
	}
}

// take stores events from others and tells the interface what changed. It returns how many were new.
func (e *Engine) take(s *Space, list []*Event, from string) int {
	before := s.st
	var added []*Event
	early := false
	for _, ev := range list {
		if ev.Author == e.me && ev.Device == s.device && ev.Seq > uint64(len(s.logs[ev.logKey()])) {
			// Others remember more of us than we do: an old copy of our folder was put back. Writing
			// in the same log would reuse numbers, so we go on in a new one.
			s.device = newDevice()
			if en := e.entries[s.ID]; en != nil {
				en.Device = s.device
				e.save()
			}
		}
		switch s.add(ev) {
		case addOK:
			added = append(added, ev)
		case addEarly:
			early = true
		}
	}
	more := s.retryEarly()
	added = append(added, more...)
	if len(added) == 0 {
		if early && len(s.early) > 0 {
			e.gap(s, from)
		}
		return 0
	}
	s.remember(added)
	replayed := s.settle()
	if s.harvest(e.id, added) {
		e.keepKeys(s)
		s.dirty = true
		replayed = s.settle() || replayed
	}
	if len(s.early) > 0 {
		e.gap(s, from)
	}
	e.changed(s, added, replayed || before != s.st, false)
	e.news(s)
	return len(added)
}

// gap means we got something newer than what we have: ask for the rest.
func (e *Engine) gap(s *Space, from string) {
	if e.pulls[s.ID] != nil {
		return
	}
	if l := e.node.LinkTo(from); l != nil && l.shared[s.ID] {
		e.pull(s, from)
		return
	}
	if l := e.someMember(s, ""); l != nil {
		e.pull(s, l.at())
	} else if u := e.farMember(s); u != "" {
		e.pull(s, u)
	}
}

func (e *Engine) confirm(s *Space, theirs map[string]map[string]uint64) {
	n := min(theirs[e.me][s.device], uint64(len(s.logs[e.me+"/"+s.device])))
	if e.acked[s.ID] == nil {
		e.acked[s.ID] = map[string]uint64{}
	}
	if n > e.acked[s.ID][s.device] {
		e.acked[s.ID][s.device] = n
		e.emit("sent", map[string]any{"space": s.ID, "seq": n})
	}
}

// ---------------------------------------------------------------------------
// Packets
// ---------------------------------------------------------------------------

func packetTag(secret []byte, day uint64) (t routeID) {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte("vh2/packet-tag|"))
	h.Write(u64(day))
	copy(t[:], h.Sum(nil))
	return t
}

func userTag(user string, day uint64) (t routeID) {
	sum := sha256.Sum256(append([]byte("vh2/user-tag|"+user+"|"), u64(day)...))
	copy(t[:], sum[:])
	return t
}

// flood sends something to every member of a space across the mesh.
func (e *Engine) flood(s *Space, kind byte, data []byte) bool {
	_, key := s.key()
	if key == nil {
		return false
	}
	box, err := sealKey(key, append([]byte{kind}, data...), []byte("vh2/space-packet"))
	if err != nil {
		return false
	}
	return e.node.launch(pkSpace, packetTag(key, dayNumber(time.Now())), routeID{}, box)
}

func (e *Engine) floodEvent(s *Space, ev *Event) {
	if ev.wireSize() < 48<<10 {
		e.flood(s, 'E', appendEvent(nil, ev))
	} else {
		for _, l := range e.node.Links() {
			if l.shared[s.ID] && e.may(s, l.Peer) {
				e.sendEvents(l.at(), s, []*Event{ev}, false)
			}
		}
	}
	e.news(s)
}

func (e *Engine) floodSigned(s *Space, typ string, body any) {
	if m := e.sign(typ, s.ID, body); m != nil {
		if raw, err := json.Marshal(m); err == nil {
			e.flood(s, 'S', raw)
		}
	}
}

func (e *Engine) onPacket(l *Link, p *packet) {
	switch p.kind {
	case pkUser:
		if !e.isMine(p.tag) {
			return
		}
		m, err := e.unseal(p.body)
		if err != nil || !recent(m.TS) {
			return
		}
		e.mu.Lock()
		d := e.person(m.U).device(m.D)
		d.rid, d.talked = p.src, true
		delete(e.people.absent, m.U)
		e.mu.Unlock()
		e.onMsg(m.at(), m.T, m.B, nil)
	case pkHere:
		e.onHere(l, p)
	case pkSpace:
		e.mu.Lock()
		s, key := e.byTag(p.tag)
		e.mu.Unlock()
		if s == nil {
			return
		}
		plain, err := openKey(key, p.body, []byte("vh2/space-packet"))
		if err != nil || len(plain) < 2 {
			return
		}
		switch plain[0] {
		case 'E':
			e.onEvents(l.at(), s.ID, plain[1:], false, false)
		case 'S':
			var m Signed
			if json.Unmarshal(plain[1:], &m) == nil && m.C == s.ID && m.at() != address(e.me, e.dev) && m.ok() {
				e.mu.Lock()
				if s.st.Members[m.U] != nil {
					e.person(m.U).device(m.D).rid = p.src
					e.onSpaceMsg(s, &m, l)
				}
				e.mu.Unlock()
			}
		}
	case pkBoard:
		e.onBoard(p.body)
	}
}

func (e *Engine) byTag(tag routeID) (*Space, []byte) {
	day := dayNumber(time.Now())
	for _, s := range e.spaces {
		for _, k := range s.keys {
			if tag == packetTag(k, day) || tag == packetTag(k, day-1) || tag == packetTag(k, day+1) {
				return s, k
			}
		}
	}
	return nil, nil
}

func (e *Engine) once(key string, every time.Duration) bool {
	if at, ok := e.asked[key]; ok && time.Since(at) < every {
		return false
	}
	e.asked[key] = time.Now()
	return true
}

var (
	errNoSpace = errors.New("no_space")
	errNoRoom  = errors.New("channel_full")
)

func newDevice() string { return randID(6) }
