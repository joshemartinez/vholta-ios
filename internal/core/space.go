package core

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

const (
	maxEarly      = 4000
	batchEvents   = 400
	batchBytes    = 384 << 10
	compactAfter  = 25 * time.Second
	clockTolerate = 2 * 60 * 1000
)

// Space is a community, a group or a one-to-one conversation: a set of signed logs that every
// member keeps and replays.
type Space struct {
	ID     string
	Kind   string
	Peer   string // the other person of a one-to-one conversation
	me     string
	device string

	secret []byte                       // never changes; only used to recognise fellow members
	keys   map[string][]byte            // space keys by ID
	chKeys map[string]map[string][]byte // private channel keys: channel -> key ID -> key

	logs      map[string][]*Event // author/device -> events, contiguous from 1
	order     []*Event
	lastState *Event
	lc        uint64
	ts        int64
	st        *State
	early     map[string]*Event // valid events that arrived before the ones they depend on

	cuts map[string]*cut // by kick or ban event ID

	condemned map[string]condemned // deleted by someone else and not erased yet
	dirty     bool

	log       Log
	unsaved   [][]byte
	compactAt time.Time
}

// cut marks what no longer counts from someone who was removed.
type cut struct {
	user string
	last map[string]uint64
	done bool // the removal was already replayed in this pass
	open bool // the person has not come back
}

func newSpace(id, kind, me, device string, secret []byte) *Space {
	s := &Space{ID: id, Kind: kind, me: me, device: device, secret: secret, keys: map[string][]byte{},
		chKeys: map[string]map[string][]byte{}, logs: map[string][]*Event{}, early: map[string]*Event{}, cuts: map[string]*cut{}, condemned: map[string]condemned{}}
	s.st = newState(kind)
	return s
}

func newDMSpace(id *Identity, peer, device string) (*Space, error) {
	secret, err := id.SharedKey(peer, "dm")
	if err != nil {
		return nil, err
	}
	s := newSpace(dmSpaceID(id.ID, peer), KindDM, id.ID, device, secret[:])
	s.Peer = peer
	key := deriveKey(secret[:], "vh2/dm-key")
	s.keys[keyID(key)] = key
	s.st = newDMState(id.ID, peer)
	s.st.Kid = keyID(key)
	return s, nil
}

func dmSpaceID(a, b string) string {
	if a > b {
		a, b = b, a
	}
	sum := sha256.Sum256([]byte("vh2/dm|" + a + "|" + b))
	return "d" + b64.EncodeToString(sum[:18])
}

func spaceIDFromGenesis(kind, eventID string) string {
	if kind == KindGroup {
		return "g" + eventID
	}
	return "c" + eventID
}

func keyID(key []byte) string {
	sum := sha256.Sum256(append([]byte("vh2/kid|"), key...))
	return b64.EncodeToString(sum[:9])
}

// ---------------------------------------------------------------------------
// Adding events
// ---------------------------------------------------------------------------

type addResult int

const (
	addOld     addResult = iota // already had it
	addOK                       // stored
	addEarly                    // kept aside until what it depends on arrives
	addRefused                  // can never be valid here
)

func (s *Space) add(ev *Event) addResult {
	if ev.Type == "genesis" {
		b, _ := ev.val.(*bGenesis)
		if s.Kind == KindDM || b == nil || ev.Space != "" || spaceIDFromGenesis(b.Kind, ev.ID) != s.ID {
			return addRefused
		}
	} else if ev.Space != s.ID {
		return addRefused
	}
	if ev.body == nil && ev.Type != "msg" && ev.Type != "edit" {
		return addRefused // only messages can be erased
	}
	key := ev.logKey()
	log := s.logs[key]
	have := uint64(len(log))
	if ev.Seq <= have {
		return addOld
	}
	if s.Kind == KindDM && ev.Author != s.me && ev.Author != s.Peer {
		return addRefused
	}
	if ev.Seq > have+1 || have == 0 && !s.knows(ev) {
		if len(s.early) < maxEarly {
			s.early[ev.ID] = ev
		}
		return addEarly
	}
	if have > 0 && ev.LC <= log[have-1].LC {
		ev.void = true
	}
	s.logs[key] = append(log, ev)
	s.place(ev)
	return addOK
}

// knows keeps strangers from filling the disk: a log can only start once its author belongs here.
func (s *Space) knows(ev *Event) bool {
	if s.Kind == KindDM || ev.Type == "genesis" || s.st.Past[ev.Author] {
		return true
	}
	b, ok := ev.val.(*bJoin)
	if !ok {
		return false
	}
	inv := s.st.Invites[b.Inv]
	if inv == nil {
		return false
	}
	sig, err := b64.DecodeString(b.Sig)
	return err == nil && Verify(b.Inv, "join", joinProof(s.ID, ev.Author), sig)
}

// place puts the event in replay order and applies it, or asks for a full replay when it lands
// before something that could change its meaning.
func (s *Space) place(ev *Event) {
	i := len(s.order)
	for i > 0 && ev.before(s.order[i-1]) {
		i--
	}
	s.order = append(s.order, nil)
	copy(s.order[i+1:], s.order[i:])
	s.order[i] = ev
	if ev.LC > s.lc {
		s.lc = ev.LC
	}
	if w := ev.when(); w > s.ts {
		s.ts = w
	}
	msg := isMessageType(ev.Type)
	inOrder := i == len(s.order)-1 || msg && (s.lastState == nil || s.lastState.before(ev))
	if !msg && (s.lastState == nil || s.lastState.before(ev)) {
		s.lastState = ev
	}
	if s.dirty {
		return
	}
	if !inOrder {
		s.dirty = true
		return
	}
	s.play(ev)
}

// retryEarly moves in whatever became possible. It returns how many events it added.
func (s *Space) retryEarly() []*Event {
	var added []*Event
	for again := true; again && len(s.early) > 0; {
		again = false
		list := make([]*Event, 0, len(s.early))
		for id, ev := range s.early {
			key := ev.logKey()
			if have := uint64(len(s.logs[key])); ev.Seq <= have {
				delete(s.early, id)
			} else if ev.Seq == have+1 && (have > 0 || s.knows(ev)) {
				list = append(list, ev)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].before(list[j]) })
		for _, ev := range list {
			if s.add(ev) == addOK {
				delete(s.early, ev.ID)
				added = append(added, ev)
				again = true
			}
		}
		s.settle()
	}
	return added
}

// ---------------------------------------------------------------------------
// Replay
// ---------------------------------------------------------------------------

func (s *Space) play(ev *Event) bool {
	for _, c := range s.cuts {
		if c.user != ev.Author || !c.open || ev.Seq <= c.last[ev.Device] {
			continue
		}
		if ev.Type == "join" && c.done {
			continue // coming back with a new invite
		}
		if ev.Type == "del" { // their own messages were already erased in some places: it must count in all
			ok := s.st.deleteOwn(ev)
			if ok {
				s.eraseDeleted(ev)
			}
			return ok
		}
		return false
	}
	ok := s.st.apply(s, ev)
	if ok && ev.Type == "del" {
		s.eraseDeleted(ev)
	}
	return ok
}

func (s *Space) cutOff(ev *Event, b *bUser) {
	c := s.cuts[ev.ID]
	if c == nil {
		c = &cut{user: b.User, last: b.Last, open: true}
		s.cuts[ev.ID] = c
		for key, log := range s.logs {
			if a, d := splitLogKey(key); a == b.User && uint64(len(log)) > b.Last[d] {
				s.dirty = true // something already replayed must be taken back
			}
		}
	}
	c.done, c.open = true, true
}

func (s *Space) rejoined(user string) {
	for _, c := range s.cuts {
		if c.user == user && c.done {
			c.open = false
		}
	}
}

// settle replays everything when an event arrived out of order. All nodes with the same events end
// up with the same state.
func (s *Space) settle() bool {
	if !s.dirty {
		return false
	}
	for try := 0; s.dirty && try < 30; try++ {
		s.dirty = false
		kid := s.st.Kid
		if s.Kind == KindDM {
			s.st = newDMState(s.me, s.Peer)
			s.st.Kid = kid
		} else {
			s.st = newState(s.Kind)
		}
		for _, c := range s.cuts {
			c.done, c.open = false, true
		}
		clear(s.condemned)
		for _, ev := range s.order {
			s.play(ev)
		}
	}
	s.dirty = false
	return true
}

// eraseDeleted drops the content of what someone deleted. What a moderator deleted from others waits a
// day, hidden: if it turns out that they were already removed by then, it comes back.
func (s *Space) eraseDeleted(del *Event) {
	b, _ := del.val.(*bDel)
	if b == nil {
		return
	}
	due := del.rx + eraseAfter.Milliseconds()
	wait := del.rx > 0 && time.Now().UnixMilli() < due
	ids := map[string]bool{}
	for _, id := range b.IDs {
		if s.st.gone[id] {
			ids[id] = true
		}
	}
	for i := len(s.order) - 1; i >= 0 && len(ids) > 0; i-- {
		ev := s.order[i]
		target := ev.ID
		if e, ok := ev.val.(*bEdit); ok {
			target = e.ID
		} else if ev.Type != "msg" {
			continue
		}
		if !ids[target] {
			continue
		}
		if wait && ev.Author != del.Author {
			s.condemned[ev.ID] = condemned{ev, target, due}
		} else {
			s.erase(ev)
		}
		if ev.Type == "msg" {
			delete(ids, ev.ID)
		}
	}
}

// eraseAfter is how long a message deleted by someone else can still come back.
const eraseAfter = 24 * time.Hour

type condemned struct {
	ev     *Event
	target string
	due    int64
}

// erase drops the content of a message for good. The signed header stays so the log is still whole.
func (s *Space) erase(ev *Event) {
	if ev.body == nil {
		return
	}
	ev.body, ev.val = nil, nil
	if s.compactAt.IsZero() {
		s.compactAt = time.Now().Add(compactAfter)
	}
}

// expire removes messages of channels with disappearing messages.
func (s *Space) expire(now int64) (removed []*Message) {
	for id, c := range s.condemned {
		if now >= c.due {
			if s.st.gone[c.target] {
				s.erase(c.ev)
			}
			delete(s.condemned, id)
		}
	}
	for room := range s.st.lists {
		ch, _ := splitRoom(room)
		c := s.st.Channels[ch]
		if c == nil || c.TTL <= 0 {
			continue
		}
		for _, m := range append([]*Message{}, s.st.lists[room]...) {
			if m.At+c.TTL*1000 > now {
				break
			}
			if m.ev.Type != "msg" {
				continue
			}
			s.st.remove(m)
			s.erase(m.ev)
			removed = append(removed, m)
		}
	}
	return removed
}

// ---------------------------------------------------------------------------
// Making events
// ---------------------------------------------------------------------------

// stamp is the time the next event of ours will carry: never before what we already saw.
func (s *Space) stamp(now int64) int64 {
	if s.ts >= now && s.ts < now+clockTolerate {
		return s.ts + 1
	}
	return now
}

func (s *Space) make(id *Identity, typ string, body any) (*Event, error) {
	now := time.Now().UnixMilli()
	ts := s.stamp(now)
	ev := Event{Space: s.ID, Device: s.device, Seq: uint64(len(s.logs[id.ID+"/"+s.device])) + 1, LC: s.lc + 1, TS: ts, Type: typ}
	if typ == "genesis" {
		ev.Space = ""
	}
	out, err := signEvent(id, ev, body)
	if err != nil {
		return nil, err
	}
	out.rx = now
	return out, nil
}

// commit adds an event of ours and writes it to disk before anyone else sees it, so a crash can
// never leave two different events with the same number.
func (s *Space) commit(ev *Event) error {
	if err := s.flush(); err != nil {
		return err
	}
	if s.log != nil {
		if err := s.log.Append([][]byte{record(ev)}, true); err != nil {
			return err
		}
	}
	if r := s.add(ev); r != addOK {
		return errors.New("event_refused")
	}
	s.settle()
	return nil
}

// ---------------------------------------------------------------------------
// Sync
// ---------------------------------------------------------------------------

// vec says how much of each log we have: author -> device -> last number.
func (s *Space) vec() map[string]map[string]uint64 {
	out := map[string]map[string]uint64{}
	for key, log := range s.logs {
		a, d := splitLogKey(key)
		if out[a] == nil {
			out[a] = map[string]uint64{}
		}
		out[a][d] = uint64(len(log))
	}
	return out
}

func (s *Space) digest() string {
	keys := make([]string, 0, len(s.logs))
	for k := range s.logs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		_ = binary.Write(h, binary.BigEndian, uint64(len(s.logs[k])))
	}
	return b64.EncodeToString(h.Sum(nil)[:12])
}

// missing returns the next events someone lacks, oldest first, and whether there are more.
func (s *Space) missing(have map[string]map[string]uint64) (list []*Event, more bool) {
	size := 0
	for _, ev := range s.order {
		if ev.Seq <= have[ev.Author][ev.Device] {
			continue
		}
		if len(list) >= batchEvents || size+ev.wireSize() > batchBytes && len(list) > 0 {
			return list, true
		}
		list = append(list, ev)
		size += ev.wireSize()
	}
	return list, false
}

// ahead tells whether someone has events we lack.
func (s *Space) ahead(theirs map[string]map[string]uint64) bool {
	for a, devs := range theirs {
		for d, n := range devs {
			if n > uint64(len(s.logs[a+"/"+d])) {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Keys
// ---------------------------------------------------------------------------

func (s *Space) key() (string, []byte) {
	if k := s.keys[s.st.Kid]; k != nil {
		return s.st.Kid, k
	}
	return "", nil
}

func (s *Space) learnKey(kid string, key []byte) bool {
	if len(key) != 32 || keyID(key) != kid || s.keys[kid] != nil {
		return false
	}
	s.keys[kid] = key
	return true
}

func (s *Space) learnChannelKey(ch, kid string, key []byte) bool {
	if len(key) != 32 || keyID(key) != kid || s.chKeys[ch][kid] != nil {
		return false
	}
	if s.chKeys[ch] == nil {
		s.chKeys[ch] = map[string][]byte{}
	}
	s.chKeys[ch][kid] = key
	return true
}

func boxAAD(space, ch, kid string) []byte { return []byte("vh2/key|" + space + "|" + ch + "|" + kid) }

// harvest opens the keys that were sealed for us inside key events.
func (s *Space) harvest(id *Identity, evs []*Event) (learned bool) {
	for _, ev := range evs {
		b, ok := ev.val.(*bKey)
		if !ok || b.Boxes[id.ID] == "" {
			continue
		}
		if ev.Type == "key" && s.keys[b.Kid] != nil || ev.Type == "ch.key" && s.chKeys[b.Ch][b.Kid] != nil {
			continue
		}
		box, err := b64.DecodeString(b.Boxes[id.ID])
		if err != nil {
			continue
		}
		key, err := id.OpenBox(box, boxAAD(s.ID, b.Ch, b.Kid))
		if err != nil {
			continue
		}
		if ev.Type == "key" && s.learnKey(b.Kid, key) || ev.Type == "ch.key" && s.learnChannelKey(b.Ch, b.Kid, key) {
			learned = true
		}
	}
	return learned
}

func (s *Space) sealKeyFor(users []string, ch string) (*bKey, []byte, error) {
	key := randBytes(32)
	b := &bKey{Ch: ch, Kid: keyID(key), Boxes: map[string]string{}}
	for _, u := range users {
		box, err := SealTo(u, key, boxAAD(s.ID, ch, b.Kid))
		if err != nil {
			continue
		}
		b.Boxes[u] = b64.EncodeToString(box)
	}
	return b, key, nil
}

func (s *Space) sealChannel(ch, kid string, msg any) ([]byte, error) {
	key := s.chKeys[ch][kid]
	if key == nil {
		return nil, errors.New("no_channel_key")
	}
	plain, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	return sealKey(key, plain, []byte(s.ID+"|"+ch))
}

func (s *Space) openChannel(ch, kid string, box []byte) *bMsg {
	key := s.chKeys[ch][kid]
	if key == nil {
		return nil
	}
	plain, err := openKey(key, box, []byte(s.ID+"|"+ch))
	if err != nil {
		return nil
	}
	var b bMsg
	if json.Unmarshal(plain, &b) != nil {
		return nil
	}
	b.Ch, b.Enc = ch, nil
	return &b
}

// ---------------------------------------------------------------------------
// Disk
// ---------------------------------------------------------------------------

func record(ev *Event) []byte {
	return appendEvent(binary.BigEndian.AppendUint64(nil, uint64(ev.rx)), ev)
}

func (s *Space) remember(evs []*Event) {
	for _, ev := range evs {
		s.unsaved = append(s.unsaved, record(ev))
	}
}

func (s *Space) flush() error {
	if len(s.unsaved) == 0 || s.log == nil {
		s.unsaved = nil
		return nil
	}
	err := s.log.Append(s.unsaved, false)
	if err == nil {
		s.unsaved = nil
	}
	return err
}

// compact rewrites the log without the content of deleted messages.
func (s *Space) compact() error {
	s.compactAt = time.Time{}
	if s.log == nil {
		return nil
	}
	recs := make([][]byte, 0, len(s.order))
	for _, ev := range s.order {
		recs = append(recs, record(ev))
	}
	s.unsaved = nil
	return s.log.Rewrite(recs)
}

func (s *Space) load(log Log) error {
	s.log = log
	err := log.Replay(func(rec []byte) error {
		if len(rec) < 8 {
			return nil
		}
		ev, _, err := readEvent(rec[8:])
		if err != nil {
			return nil // a damaged record is fetched again from others
		}
		ev.rx = int64(binary.BigEndian.Uint64(rec))
		s.dirty = true // replay once at the end
		if s.Kind != KindDM {
			s.st.Past[ev.Author] = true // it was accepted before
		}
		s.add(ev)
		return nil
	})
	s.dirty = true
	s.settle()
	return err
}
