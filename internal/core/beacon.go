package core

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"net"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// Announcements say "I am here" to those who already know us and nothing to anyone else: a token
// that changes every ten minutes, computed from a key that travels in our card. For the rest of
// the world it is noise that cannot be tied to a person, nor to the noise of ten minutes ago.

const (
	epochLen  = 10 * time.Minute
	forMesh   = "here"
	forLAN    = "lan"
	forBT     = "bt"
	lanFormat = 0x33

	hasToken     = 1
	hasNeighbour = 2
	hasName      = 4
	cannotHear   = 8 // iPhones: who hears this must call, and may answer to the sender alone

	btFormat = 0x30 // the low bits are the same flags
	btPSM    = 8    // the channel is one of Bluetooth Low Energy
)

type tokenOwner struct {
	at     string
	beacon []byte
	epoch  uint64
}

func epochOf(t time.Time) uint64 { return uint64(t.Unix()) / uint64(epochLen/time.Second) }

func beaconToken(beacon []byte, purpose string, epoch uint64) (t routeID) {
	h := hmac.New(sha256.New, beacon)
	h.Write([]byte("vh3/token|" + purpose + "|"))
	h.Write(u64(epoch))
	copy(t[:], h.Sum(nil))
	return t
}

func beaconKey(beacon []byte, purpose string, epoch uint64) []byte {
	return deriveKey(append(append([]byte{}, beacon...), u64(epoch)...), "vh3/beacon/"+purpose)
}

// pairTag marks a packet for someone who knows us. Only the two of them can tell what it is.
func (e *Engine) pairTag(user, reader string, day uint64) (t routeID, ok bool) {
	key, err := e.id.SharedKey(user, "tag")
	if err != nil {
		return t, false
	}
	h := hmac.New(sha256.New, key[:])
	h.Write([]byte("vh3/pair-tag|" + reader + "|"))
	h.Write(u64(day))
	copy(t[:], h.Sum(nil))
	return t, true
}

// refreshTables prepares what is needed to recognise announcements and packets without trying keys.
func (e *Engine) refreshTables(now time.Time) {
	epoch, day := epochOf(now), dayNumber(now)
	rel := e.relevant()
	if epoch != e.tokenEpoch || e.beaconsStale || len(rel) != e.tokenPeople {
		tokens := map[routeID]tokenOwner{}
		for u := range rel {
			x := e.people.known[u]
			if f := e.people.friends[u]; x == nil || f != nil && f.State == "blocked" {
				continue
			}
			for dev, d := range x.devs {
				if len(d.card.Beacon) != 16 || d.card.Gone || u == e.me && dev == e.dev {
					continue
				}
				for ep := epoch - 1; ep <= epoch+1; ep++ {
					for _, purpose := range []string{forMesh, forLAN, forBT} {
						tokens[beaconToken(d.card.Beacon, purpose, ep)] = tokenOwner{address(u, dev), d.card.Beacon, ep}
					}
				}
			}
		}
		e.tokMu.Lock()
		e.tokens = tokens
		e.tokMu.Unlock()
		e.beaconsStale, e.tokenEpoch, e.tokenPeople = false, epoch, len(rel)
	}
	if day != e.tagDay {
		e.tagDay, e.tagged = day, map[string]bool{}
		e.tokMu.Lock()
		e.tags = map[routeID]bool{}
		for d := day - 1; d <= day+1; d++ {
			e.tags[userTag(e.me, d)] = true
		}
		e.tokMu.Unlock()
	}
	for u := range rel {
		e.expect(u)
	}
}

// expect prepares to recognise what someone may send us, for example the answer to what we just asked.
func (e *Engine) expect(user string) {
	if e.tagged == nil || e.tagged[user] {
		return
	}
	e.tagged[user] = true
	for d := e.tagDay - 1; d <= e.tagDay+1; d++ {
		if t, ok := e.pairTag(user, e.me, d); ok {
			e.tokMu.Lock()
			e.tags[t] = true
			e.tokMu.Unlock()
		}
	}
}

func (e *Engine) recognise(t routeID) (tokenOwner, bool) {
	e.tokMu.RLock()
	defer e.tokMu.RUnlock()
	o, ok := e.tokens[t]
	return o, ok
}

func (e *Engine) isMine(t routeID) bool {
	e.tokMu.RLock()
	defer e.tokMu.RUnlock()
	return e.tags[t]
}

// sayHere sends one packet that everyone who has our card recognises.
func (e *Engine) sayHere(p *presence) {
	raw, err := json.Marshal(e.sign("pres", forMesh, p))
	if err != nil {
		return
	}
	epoch := epochOf(time.Now())
	box, err := sealKey(beaconKey(e.beacon, forMesh, epoch), raw, nil)
	if err == nil {
		e.node.launch(pkHere, beaconToken(e.beacon, forMesh, epoch), routeID{}, box)
	}
}

func (e *Engine) onHere(l *Link, p *packet) {
	o, ok := e.recognise(p.tag)
	if !ok {
		return
	}
	raw, err := openKey(beaconKey(o.beacon, forMesh, o.epoch), p.body, nil)
	var m Signed
	if err != nil || json.Unmarshal(raw, &m) != nil || m.at() != o.at || m.T != "pres" || m.C != forMesh || !m.ok() || !recent(m.TS) {
		return
	}
	var pr presence
	if json.Unmarshal(m.B, &pr) != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	d := e.person(m.U).device(m.D)
	if m.TS < d.saidAt { // an old packet that someone repeats
		return
	}
	d.saidAt, d.rid = m.TS, p.src
	e.onPresence(o.at, &pr, l)
}

func recent(ts int64) bool {
	d := time.Now().UnixMilli() - ts
	return d < 20*60*1000 && d > -20*60*1000
}

// ---------------------------------------------------------------------------
// Local network and Bluetooth
// ---------------------------------------------------------------------------

// Radio is where this device listens nearby.
type Radio struct {
	Port    int
	IP      string // only used by Bluetooth, to jump to the local network
	BTAddr  string // AA:BB:CC:DD:EE:FF
	Channel int
	LE      bool // Channel belongs to Bluetooth Low Energy
	Deaf    bool // it cannot hear us, so it is us who have to call
}

// Sighting is an announcement that could be read.
type Sighting struct {
	At    string // someone we know: "user/device"
	Near  string // anonymous name of a neighbour, for a few minutes
	User  string // someone who chose to be seen by strangers
	Name  string
	Radio Radio
}

type openCard struct {
	User string `json:"u"`
	Name string `json:"n"`
}

func putMAC(dst []byte, s string) []byte {
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 {
		hw = make([]byte, 6)
	}
	return append(dst, hw...)
}

func macString(b []byte) string {
	if string(b) == "\x00\x00\x00\x00\x00\x00" {
		return ""
	}
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, 17)
	for i, c := range b {
		if i > 0 {
			out = append(out, ':')
		}
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

func (r Radio) pack() []byte {
	out := binary.BigEndian.AppendUint16(nil, uint16(r.Port))
	ip := net.ParseIP(r.IP).To4()
	if ip == nil {
		ip = make([]byte, 4)
	}
	out = append(out, ip...)
	out = append(out, byte(r.Channel))
	return putMAC(out, r.BTAddr)
}

const radioLen = 2 + 4 + 1 + 6

func unpackRadio(b []byte) Radio {
	r := Radio{Port: int(binary.BigEndian.Uint16(b)), Channel: int(b[6]), BTAddr: macString(b[7:13])}
	if ip := net.IP(b[2:6]); !ip.IsUnspecified() {
		r.IP = ip.String()
	}
	return r
}

// nearName is how a neighbour can call us for some minutes.
func (e *Engine) nearName(epoch uint64) []byte {
	h := hmac.New(sha256.New, e.nearKey)
	h.Write(u64(epoch))
	return h.Sum(nil)[:8]
}

// AnnounceLAN is what this device broadcasts in its network. visible adds who we are in clear, for
// whoever wants to be found by strangers.
func (e *Engine) AnnounceLAN(r Radio, neighbour, visible bool) []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	epoch := epochOf(time.Now())
	hidden := e.people.status == "invisible"
	if hidden && !neighbour {
		return nil
	}
	flags := byte(0)
	if r.Deaf {
		flags |= cannotHear
	}
	body := make([]byte, 0, 96)
	if hidden {
		body = append(body, randBytes(8+12+radioLen+chacha20poly1305.Overhead)...) // same size, says nothing
	} else {
		flags |= hasToken
		t := beaconToken(e.beacon, forLAN, epoch)
		body = append(body, t[:]...)
		aead, err := chacha20poly1305.New(beaconKey(e.beacon, forLAN, epoch))
		if err != nil {
			return nil
		}
		nonce := randBytes(chacha20poly1305.NonceSize)
		body = append(body, nonce...)
		body = aead.Seal(body, nonce, r.pack(), t[:])
	}
	if neighbour {
		flags |= hasNeighbour
		body = append(body, e.nearName(epoch)...)
		body = binary.BigEndian.AppendUint16(body, uint16(r.Port))
	}
	if visible && !hidden {
		if raw, err := json.Marshal(openCard{e.me, e.people.me.Name}); err == nil {
			flags |= hasName
			body = append(body, raw...)
		}
	}
	return append([]byte{lanFormat, flags}, body...)
}

// ReadLAN understands an announcement of the local network.
func (e *Engine) ReadLAN(data []byte) (Sighting, bool) {
	const private = 8 + 12 + radioLen + chacha20poly1305.Overhead
	var s Sighting
	if len(data) < 2+private || data[0] != lanFormat {
		return s, false
	}
	flags, body := data[1], data[2:]
	if flags&hasToken != 0 {
		if o, ok := e.recognise(routeID(body[:8])); ok {
			aead, err := chacha20poly1305.New(beaconKey(o.beacon, forLAN, o.epoch))
			if err == nil {
				if raw, err := aead.Open(nil, body[8:20], body[20:private], body[:8]); err == nil {
					s.At, s.Radio = o.at, unpackRadio(raw)
				}
			}
		}
	}
	body = body[private:]
	if flags&hasNeighbour != 0 {
		if len(body) < 10 {
			return s, false
		}
		if !e.isOwnNear(body[:8]) {
			s.Near = b64.EncodeToString(body[:8])
			if s.At == "" {
				s.Radio.Port = int(binary.BigEndian.Uint16(body[8:]))
			}
		}
		body = body[10:]
	}
	if flags&hasName != 0 {
		var c openCard
		if json.Unmarshal(body, &c) == nil && ValidUserID(c.User) && c.User != e.me {
			s.User, s.Name = c.User, clip(oneLine(c.Name), 32)
		}
	}
	s.Radio.Deaf = flags&cannotHear != 0
	return s, s.At != "" || s.Near != "" || s.User != ""
}

func (e *Engine) isOwnNear(name []byte) bool {
	epoch := epochOf(time.Now())
	for ep := epoch - 1; ep <= epoch+1; ep++ {
		if hmac.Equal(name, e.nearName(ep)) {
			return true
		}
	}
	return false
}

// NearFirst decides which of two neighbours calls the other.
func (e *Engine) NearFirst(name string) bool {
	return b64.EncodeToString(e.nearName(epochOf(time.Now()))) < name
}

// AnnounceBT fits in the 24 bytes a Bluetooth announcement leaves. A neighbour version never
// carries a fixed address of the device, so only phones can offer it.
func (e *Engine) AnnounceBT(r Radio, neighbour bool) []byte {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	epoch := epochOf(time.Now())
	head := byte(btFormat)
	if r.LE {
		head |= btPSM
	}
	if neighbour {
		if !r.LE {
			return nil
		}
		r.BTAddr = ""
		out := append([]byte{head | hasNeighbour}, e.nearName(epoch)...)
		return append(out, r.pack()[:7]...)
	}
	if e.people.status == "invisible" {
		return nil
	}
	t := beaconToken(e.beacon, forBT, epoch)
	out := append([]byte{head | hasToken}, t[:]...)
	pad := beaconKey(e.beacon, forBT, epoch)
	for i, c := range r.pack() {
		out = append(out, c^pad[i])
	}
	return out
}

func (e *Engine) ReadBT(data []byte) (Sighting, bool) {
	var s Sighting
	if len(data) < 9 || data[0]&0xf0 != btFormat {
		return s, false
	}
	switch {
	case data[0]&hasToken != 0 && len(data) >= 9+radioLen:
		o, ok := e.recognise(routeID(data[1:9]))
		if !ok {
			return s, false
		}
		pad := beaconKey(o.beacon, forBT, o.epoch)
		raw := make([]byte, radioLen)
		for i := range raw {
			raw[i] = data[9+i] ^ pad[i]
		}
		s.At, s.Radio = o.at, unpackRadio(raw)
	case data[0]&hasNeighbour != 0 && len(data) >= 9+7:
		if e.isOwnNear(data[1:9]) {
			return s, false
		}
		s.Near = b64.EncodeToString(data[1:9])
		s.Radio = unpackRadio(append(append([]byte{}, data[9:16]...), make([]byte, 6)...))
	default:
		return s, false
	}
	s.Radio.LE = data[0]&btPSM != 0
	return s, true
}

func newNearKey() []byte {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}
