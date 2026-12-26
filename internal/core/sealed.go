package core

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// What travels outside of a direct link (through the mesh, or waiting in a friend's computer) is
// sealed for the devices of its reader with keys that change every day. The private halves are
// deleted some days later, so whoever records the traffic today and steals the identity tomorrow
// cannot read it. Every box mixes X25519 and ML-KEM-768.

const (
	preKeyEvery = 24 * time.Hour
	preKeyKeep  = (mailDays + 2) * 24 * time.Hour // after a newer one took over: mail lives mailDays
	maxDevices  = 8

	boxStatic = 2 // only for someone whose card we have never seen: X25519 with the identity
	boxMail   = 3 // for all the devices of a person, opened at any time
	boxInside = 4 // inside a session
	boxOpens  = 5 // the same, with what is needed to open the session

	sessionFor  = 30 * time.Minute
	sessionIdle = 60 * time.Second // after this silence the header is sent again
)

// preKey is the private half of a short-lived key of this device.
type preKey struct {
	ID   string `json:"id"`
	X    []byte `json:"x"`
	K    []byte `json:"k"` // seed of the ML-KEM key
	Made int64  `json:"made"`
	Old  int64  `json:"old,omitempty"` // when a newer one took over

	x *ecdh.PrivateKey
	k *mlkem.DecapsulationKey768
}

type preKeyPub struct {
	X []byte `json:"x"`
	K []byte `json:"k"`
}

func (p *preKeyPub) id() string {
	if p == nil {
		return ""
	}
	sum := sha256.Sum256(append(append([]byte("vh3/prekey|"), p.X...), p.K...))
	return b64.EncodeToString(sum[:8])
}

func (p *preKeyPub) ok() bool {
	return p != nil && len(p.X) == 32 && len(p.K) == mlkem.EncapsulationKeySize768
}

func newPreKey(now time.Time) *preKey {
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	k, err := mlkem.GenerateKey768()
	if err != nil {
		panic(err)
	}
	p := &preKey{X: x.Bytes(), K: k.Bytes(), Made: now.UnixMilli(), x: x, k: k}
	p.ID = p.public().id()
	return p
}

func (p *preKey) load() error {
	var err error
	if p.x, err = ecdh.X25519().NewPrivateKey(p.X); err != nil {
		return err
	}
	p.k, err = mlkem.NewDecapsulationKey768(p.K)
	return err
}

func (p *preKey) public() *preKeyPub {
	return &preKeyPub{X: p.x.PublicKey().Bytes(), K: p.k.EncapsulationKey().Bytes()}
}

// turnKeys makes a new key when it is time and forgets the old ones. It tells whether something changed.
func turnKeys(list []*preKey, now time.Time) ([]*preKey, bool) {
	changed := false
	if n := len(list); n == 0 || now.Sub(time.UnixMilli(list[n-1].Made)) >= preKeyEvery || now.Before(time.UnixMilli(list[n-1].Made).Add(-time.Hour)) {
		if n > 0 {
			list[n-1].Old = now.UnixMilli()
		}
		list = append(list[:len(list):len(list)], newPreKey(now))
		changed = true
	}
	keep := make([]*preKey, 0, len(list))
	for i, p := range list {
		if i < len(list)-1 && now.Sub(time.UnixMilli(p.Old)) > preKeyKeep {
			changed = true
			continue
		}
		keep = append(keep, p)
	}
	return keep, changed
}

// kemSecret is the sending half: it returns what the reader needs and the shared secret.
func kemSecret(to *preKeyPub) (head, secret []byte, err error) {
	if !to.ok() {
		return nil, nil, errBadKey
	}
	pub, err := ecdh.X25519().NewPublicKey(to.X)
	if err != nil {
		return nil, nil, errBadKey
	}
	ek, err := mlkem.NewEncapsulationKey768(to.K)
	if err != nil {
		return nil, nil, errBadKey
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	classic, err := eph.ECDH(pub)
	if err != nil {
		return nil, nil, errBadKey
	}
	pq, ct := ek.Encapsulate()
	id, _ := b64.DecodeString(to.id())
	head = append(append(append(make([]byte, 0, kemHead), id...), eph.PublicKey().Bytes()...), ct...)
	return head, append(classic, pq...), nil
}

const kemHead = 8 + 32 + mlkem.CiphertextSize768

func openSecret(keys []*preKey, head []byte) ([]byte, error) {
	if len(head) != kemHead {
		return nil, errBadBox
	}
	id := b64.EncodeToString(head[:8])
	for _, p := range keys {
		if p.ID != id {
			continue
		}
		pub, err := ecdh.X25519().NewPublicKey(head[8:40])
		if err != nil {
			return nil, errBadBox
		}
		classic, err := p.x.ECDH(pub)
		if err != nil {
			return nil, errBadBox
		}
		pq, err := p.k.Decapsulate(head[40:])
		if err != nil {
			return nil, errBadBox
		}
		return append(classic, pq...), nil
	}
	return nil, errBadBox
}

func kemKey(secret, head []byte, label string) []byte {
	key, err := hkdf.Key(sha256.New, secret, head, label, 32)
	if err != nil {
		panic(err)
	}
	return key
}

// sealMail seals plain once and wraps its key for every device. Anyone may keep it; only they open it.
func sealMail(to []*preKeyPub, plain []byte) ([]byte, error) {
	if len(to) == 0 || len(to) > maxDevices {
		return nil, errBadKey
	}
	key := randBytes(32)
	out := []byte{boxMail, byte(len(to))}
	for _, p := range to {
		head, secret, err := kemSecret(p)
		if err != nil {
			return nil, err
		}
		aead, err := chacha20poly1305.New(kemKey(secret, head, "vh3/mail"))
		if err != nil {
			return nil, err
		}
		out = append(out, head...)
		out = aead.Seal(out, make([]byte, chacha20poly1305.NonceSize), key, nil)
	}
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	return aead.Seal(out, make([]byte, chacha20poly1305.NonceSize), plain, out[:len(out):len(out)]), nil
}

const mailWrap = kemHead + 32 + chacha20poly1305.Overhead

func openMail(keys []*preKey, box []byte) ([]byte, error) {
	if len(box) < 2 || box[0] != boxMail || box[1] == 0 || box[1] > maxDevices || len(box) < 2+int(box[1])*mailWrap+chacha20poly1305.Overhead {
		return nil, errBadBox
	}
	end := 2 + int(box[1])*mailWrap
	for i := 2; i < end; i += mailWrap {
		head := box[i : i+kemHead]
		secret, err := openSecret(keys, head)
		if err != nil {
			continue
		}
		aead, err := chacha20poly1305.New(kemKey(secret, head, "vh3/mail"))
		if err != nil {
			return nil, err
		}
		key, err := aead.Open(nil, make([]byte, chacha20poly1305.NonceSize), box[i+kemHead:i+mailWrap], nil)
		if err != nil {
			return nil, errBadBox
		}
		if aead, err = chacha20poly1305.New(key); err != nil {
			return nil, err
		}
		plain, err := aead.Open(nil, make([]byte, chacha20poly1305.NonceSize), box[end:], box[:end])
		if err != nil {
			return nil, errBadBox
		}
		return plain, nil
	}
	return nil, errBadBox
}

// ---------------------------------------------------------------------------
// Sessions
// ---------------------------------------------------------------------------

// session saves the long header while two devices talk through others. Its keys only live in memory.
type session struct {
	id    [8]byte
	send  []byte
	recv  []byte
	head  []byte // only on the side that started it
	born  time.Time
	heard time.Time
}

type sessions struct {
	mu   sync.Mutex
	out  map[string]*session // "user/device" -> the one we write with
	byID map[[8]byte]*session
}

func (s *sessions) init() {
	s.out, s.byID = map[string]*session{}, map[[8]byte]*session{}
}

func newSession(secret, head []byte, starter bool, now time.Time) *session {
	a, b := kemKey(secret, head, "vh3/session/a"), kemKey(secret, head, "vh3/session/b")
	s := &session{send: a, recv: b, born: now}
	if starter {
		s.head = head
	} else {
		s.send, s.recv = b, a
		s.heard = now
	}
	sum := sha256.Sum256(append([]byte("vh3/session-id|"), head...))
	copy(s.id[:], sum[:])
	return s
}

// seal writes for one device that is around right now.
func (x *sessions) seal(at string, to *preKeyPub, plain []byte) ([]byte, error) {
	now := time.Now()
	x.mu.Lock()
	defer x.mu.Unlock()
	s := x.out[at]
	if s == nil || now.Sub(s.born) > sessionFor || s.head == nil && now.Sub(s.heard) > sessionIdle {
		head, secret, err := kemSecret(to)
		if err != nil {
			return nil, err
		}
		s = newSession(secret, head, true, now)
		x.out[at], x.byID[s.id] = s, s
	}
	var out []byte
	if s.head != nil && now.Sub(s.heard) > sessionIdle {
		out = append([]byte{boxOpens}, s.head...)
	} else {
		out = append([]byte{boxInside}, s.id[:]...)
	}
	box, err := sealKey(s.send, plain, out)
	if err != nil {
		return nil, err
	}
	return append(out, box...), nil
}

// open returns the text and the session it came in, so that the answer can use the same one.
func (x *sessions) open(keys []*preKey, box []byte) ([]byte, *session, error) {
	if len(box) < 9 {
		return nil, nil, errBadBox
	}
	n := 9
	var fresh *session
	x.mu.Lock()
	defer x.mu.Unlock()
	var s *session
	if box[0] == boxOpens {
		n = 1 + kemHead
		if len(box) < n {
			return nil, nil, errBadBox
		}
		sum := sha256.Sum256(append([]byte("vh3/session-id|"), box[1:n]...))
		if s = x.byID[[8]byte(sum[:8])]; s == nil {
			head := append([]byte{}, box[1:n]...)
			secret, err := openSecret(keys, head)
			if err != nil {
				return nil, nil, err
			}
			fresh = newSession(secret, head, false, time.Now())
			s = fresh
		}
	} else {
		s = x.byID[[8]byte(box[1:9])]
	}
	if s == nil {
		return nil, nil, errBadBox
	}
	plain, err := openKey(s.recv, box[n:], box[:n])
	if err != nil {
		return nil, nil, err
	}
	s.heard = time.Now()
	if fresh != nil && len(x.byID) < 4000 {
		x.byID[s.id] = s
	}
	return plain, s, nil
}

// adopt makes the answers to a device go through the session it opened.
func (x *sessions) adopt(at string, s *session) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if old := x.out[at]; old == nil || old.born.Before(s.born) || time.Since(old.heard) > sessionIdle {
		x.out[at] = s
	}
}

func (x *sessions) forget(at string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if s := x.out[at]; s != nil {
		delete(x.out, at)
	}
}

func (x *sessions) sweep(now time.Time) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for id, s := range x.byID {
		if now.Sub(s.born) > 2*sessionFor {
			clear(s.send)
			clear(s.recv)
			delete(x.byID, id)
		}
	}
	for at, s := range x.out {
		if x.byID[s.id] == nil {
			delete(x.out, at)
		}
	}
}

// ---------------------------------------------------------------------------
// Signed messages
// ---------------------------------------------------------------------------

// Signed is a small message that proves its author wherever it travels.
type Signed struct {
	U  string          `json:"u"`
	D  string          `json:"d,omitempty"` // device that wrote it
	T  string          `json:"t"`
	C  string          `json:"c,omitempty"` // space or person it was meant for
	TS int64           `json:"ts"`
	B  json.RawMessage `json:"b"`
	S  []byte          `json:"s"`
}

func (m *Signed) input() []byte {
	list := []any{m.T, m.C, m.TS, string(m.B)}
	if m.D != "" {
		list = append(list, m.D)
	}
	raw, _ := json.Marshal(list)
	return raw
}

func (m *Signed) ok() bool { return okDevice(m.D) && Verify(m.U, "msg", m.input(), m.S) }

func (m *Signed) at() string { return address(m.U, m.D) }

func (e *Engine) sign(typ, ctx string, body any) *Signed {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil
	}
	m := &Signed{U: e.me, D: e.dev, T: typ, C: ctx, TS: time.Now().UnixMilli(), B: raw}
	m.S = e.id.Sign("msg", m.input())
	return m
}

// An address is a person, or one of their devices: "user" or "user/device".
func address(user, dev string) string {
	if dev == "" {
		return user
	}
	return user + "/" + dev
}

// UserOf is the person of an address "user/device".
func UserOf(at string) string { return userOf(at) }

func userOf(at string) string {
	u, _, _ := strings.Cut(at, "/")
	return u
}

func deviceOf(at string) string {
	_, d, _ := strings.Cut(at, "/")
	return d
}

func okDevice(d string) bool {
	if len(d) > 24 {
		return false
	}
	for _, c := range d {
		if !(c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Keys of this device
// ---------------------------------------------------------------------------

type keysDoc struct {
	Pre    []*preKey `json:"pre"`
	Beacon []byte    `json:"beacon"` // lets those who know us recognise our announcements
}

func (e *Engine) loadKeys() error {
	var doc keysDoc
	if _, err := e.cfg.Store.LoadDoc("prekeys", &doc); err != nil {
		return err
	}
	for _, p := range doc.Pre {
		if p.load() == nil {
			e.pre = append(e.pre, p)
		}
	}
	e.beacon = doc.Beacon
	changed := false
	if len(e.beacon) != 16 {
		e.beacon, changed = randBytes(16), true
	}
	var turned bool
	if e.pre, turned = turnKeys(e.pre, time.Now()); turned || changed {
		return e.saveKeys()
	}
	return nil
}

func (e *Engine) saveKeys() error {
	return e.cfg.Store.SaveDoc("prekeys", &keysDoc{e.pre, e.beacon})
}

func (e *Engine) keysSecond(now time.Time) {
	pre, turned := turnKeys(e.pre, now)
	if turned {
		e.keyMu.Lock()
		e.pre = pre
		e.keyMu.Unlock()
		if err := e.saveKeys(); err != nil {
			e.emit("error", map[string]string{"code": "save_failed", "detail": err.Error()})
			return
		}
		e.renewCard()
	}
	e.sess.sweep(now)
}

// readers lists the keys of the devices of someone, the freshest first.
func (e *Engine) readers(user string) (out []*preKeyPub, at []string) {
	x := e.people.known[user]
	if x == nil {
		return nil, nil
	}
	var list []*device
	var newest int64
	for _, d := range x.devs {
		if d.card.Gone || !d.card.Key.ok() || user == e.me && d.card.Dev == e.dev {
			continue
		}
		list = append(list, d)
		newest = max(newest, d.signed.TS)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].signed.TS > list[j].signed.TS })
	for _, d := range list {
		if len(out) < maxDevices && newest-d.signed.TS < 45*24*3600*1000 { // an old phone in a drawer
			out, at = append(out, d.card.Key), append(at, address(user, d.card.Dev))
		}
	}
	return out, at
}

// mailFor seals a message that may be opened days later by any device of its reader.
func (e *Engine) mailFor(user, typ string, body any) []byte {
	m := e.sign(typ, user, body)
	if m == nil {
		return nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	if keys, _ := e.readers(user); len(keys) > 0 {
		if box, err := sealMail(keys, raw); err == nil {
			return box
		}
		return nil
	}
	return e.staticBox(user, raw)
}

// staticBox is for first contact, when all we have of someone is their code.
func (e *Engine) staticBox(user string, raw []byte) []byte {
	box, err := SealTo(user, raw, []byte("vh3/first"))
	if err != nil {
		return nil
	}
	return append([]byte{boxStatic}, box...)
}

var errNotMine = errors.New("not for this device")

// unseal opens anything that was sealed for us and checks who wrote it.
func (e *Engine) unseal(box []byte) (*Signed, error) {
	if len(box) < 2 {
		return nil, errBadBox
	}
	e.keyMu.RLock()
	keys := e.pre
	e.keyMu.RUnlock()
	var raw []byte
	var s *session
	var err error
	switch box[0] {
	case boxStatic:
		raw, err = e.id.OpenBox(box[1:], []byte("vh3/first"))
	case boxMail:
		raw, err = openMail(keys, box)
	case boxInside, boxOpens:
		raw, s, err = e.sess.open(keys, box)
	default:
		err = errBadBox
	}
	if err != nil {
		return nil, errNotMine
	}
	var m Signed
	if json.Unmarshal(raw, &m) != nil || m.C != e.me || m.at() == address(e.me, e.dev) || !m.ok() {
		return nil, errBadBox
	}
	if s != nil {
		e.sess.adopt(m.at(), s)
	}
	return &m, nil
}
