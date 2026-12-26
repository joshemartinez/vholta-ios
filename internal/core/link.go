package core

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// Link kinds, best first when a person can be reached in several ways.
const (
	KindLAN = "lan"
	KindNet = "net"
	KindTor = "tor"
	KindBT  = "bt"
)

func kindRank(kind string) int {
	switch kind {
	case KindLAN:
		return 4
	case KindNet:
		return 3
	case KindTor:
		return 2
	case KindBT:
		return 1
	}
	return 0
}

const (
	knockLen         = 16
	maxFrame         = 1 << 20
	handshakeTimeout = 45 * time.Second
	pingEvery        = 20 * time.Second
	linkDeadAfter    = 75 * time.Second
	writeTimeout     = 90 * time.Second
	compressAbove    = 600
	flagCompressed   = 1
)

var (
	errHandshake = errors.New("secure handshake failed")
	errWrongPeer = errors.New("another person answered at that address")
	errSelfLink  = errors.New("connected to myself")
	errClosed    = errors.New("link closed")
)

// Frame types that travel inside a link.
const (
	frPing   = 'p'
	frPong   = 'q'
	frHello  = 'h' // JSON: address record, app version
	frSpaces = 's' // blinded tags of the spaces each side is in
	frMsg    = 'm' // JSON message {t,b}
	frPacket = 'f' // mesh packet (flooded or routed)
	frEvents = 'e' // batch of signed events
	frChunk  = 'c' // file chunk
	frAudio  = 'a' // private-mode voice frame
	frHave   = 'H' // ids of packets the other side may lack
	frWant   = 'W' // ids of packets to send after all
	frPrune  = 'P' // stop sending whole packets here, just say you have them
)

const (
	prioHigh = iota
	prioNormal
	prioBulk
)

type frame struct {
	typ  byte
	data []byte
}

// mediaFrame is a piece of video. It remembers when it started to wait.
type mediaFrame struct {
	frame
	at int64
}

// Link is an authenticated, encrypted connection with one person over any byte stream. A neighbour
// link is encrypted too, but neither side says who it is: it only carries sealed packets.
type Link struct {
	Peer    string // "~..." for a neighbour
	Mask    string // of a neighbour: tells whether two links lead to the same one
	Device  string
	Kind    string
	Addr    string
	Inbound bool
	Since   time.Time

	conn     net.Conn
	send     cipher.AEAD
	recv     cipher.AEAD
	sendN    uint64
	recvN    uint64
	session  [32]byte // transcript hash, used to blind space tags
	high     chan frame
	media    chan mediaFrame
	normal   chan frame
	bulk     chan frame
	mediaAt  atomic.Int64 // when the last piece of video that left had begun to wait
	done     chan struct{}
	once     sync.Once
	lastRecv atomic.Int64
	rtt      atomic.Int64
	dropped  atomic.Bool
	pingAt   atomic.Int64

	// Owned by Node.mu.
	rate  bucket
	lazy  bool       // the other side gets packets sooner from someone else
	haves []packetID // waiting to be announced
	// Owned by Engine.mu.
	shared map[string]bool
	tags   map[[16]byte]bool
}

func (l *Link) at() string { return address(l.Peer, l.Device) }

// neighbour tells whether this is a link where nobody said who they are.
func (l *Link) neighbour() bool { return strings.HasPrefix(l.Peer, "~") }

func pingInterval(kind string) time.Duration {
	if kind == KindTor {
		return pingEvery + 5*time.Second
	}
	return pingEvery
}

// knock proves that the caller already knows who lives here. Without it nothing is answered, so
// nobody can find out by trying addresses. A neighbour knocks for "whoever it is".
func knock(responder string, hello []byte) []byte {
	key := sha256.Sum256([]byte("vh3/knock|" + responder))
	h := hmac.New(sha256.New, key[:])
	h.Write(hello)
	return h.Sum(nil)[:knockLen]
}

const anyone = "anyone"

type handshakeConfig struct {
	id         *Identity
	device     string
	kind       string // how the caller reached the other side; both rank the link the same way
	initiator  bool
	expect     string // who must answer; empty for a neighbour
	neighbours bool   // the responder also takes neighbours
	mask       []byte // what neighbours tell us apart by
}

// handshake runs the hybrid X25519 + ML-KEM-768 exchange. The responder proves who it is first, so
// the caller never reveals its identity to the wrong person.
func handshake(ctx context.Context, conn net.Conn, cfg handshakeConfig) (*Link, error) {
	id, initiator, kind := cfg.id, cfg.initiator, cfg.kind
	deadline := time.Now().Add(handshakeTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	defer conn.SetDeadline(time.Time{})

	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	transcript := sha256.New()
	transcript.Write([]byte("vh3/link"))
	var secret []byte
	quiet := false

	if initiator {
		dk, err := mlkem.GenerateKey768()
		if err != nil {
			return nil, err
		}
		hello := append(append([]byte{}, eph.PublicKey().Bytes()...), dk.EncapsulationKey().Bytes()...)
		quiet = cfg.expect == ""
		if quiet {
			hello = append(hello, knock(anyone, hello)...)
		} else {
			hello = append(hello, knock(cfg.expect, hello)...)
		}
		if _, err := conn.Write(hello); err != nil {
			return nil, err
		}
		transcript.Write(hello)
		reply := make([]byte, 32+mlkem.CiphertextSize768)
		if _, err := io.ReadFull(conn, reply); err != nil {
			return nil, err
		}
		transcript.Write(reply)
		pub, err := ecdh.X25519().NewPublicKey(reply[:32])
		if err != nil {
			return nil, errHandshake
		}
		classic, err := eph.ECDH(pub)
		if err != nil {
			return nil, errHandshake
		}
		pq, err := dk.Decapsulate(reply[32:])
		if err != nil {
			return nil, errHandshake
		}
		secret = append(classic, pq...)
	} else {
		const keys = 32 + mlkem.EncapsulationKeySize768
		hello := make([]byte, keys+knockLen)
		if _, err := io.ReadFull(conn, hello); err != nil {
			return nil, err
		}
		switch {
		case hmac.Equal(hello[keys:], knock(id.ID, hello[:keys])):
		case cfg.neighbours && hmac.Equal(hello[keys:], knock(anyone, hello[:keys])):
			quiet = true
		default:
			return nil, errHandshake
		}
		transcript.Write(hello)
		pub, err := ecdh.X25519().NewPublicKey(hello[:32])
		if err != nil {
			return nil, errHandshake
		}
		ek, err := mlkem.NewEncapsulationKey768(hello[32:keys])
		if err != nil {
			return nil, errHandshake
		}
		classic, err := eph.ECDH(pub)
		if err != nil {
			return nil, errHandshake
		}
		pq, ct := ek.Encapsulate()
		reply := append(eph.PublicKey().Bytes(), ct...)
		if _, err := conn.Write(reply); err != nil {
			return nil, err
		}
		transcript.Write(reply)
		secret = append(classic, pq...)
	}

	var session [32]byte
	transcript.Sum(session[:0])
	keys, err := hkdf.Key(sha256.New, secret, session[:], "vh3/link", 64)
	if err != nil {
		return nil, err
	}
	up, err := chacha20poly1305.New(keys[:32])
	if err != nil {
		return nil, err
	}
	down, err := chacha20poly1305.New(keys[32:])
	if err != nil {
		return nil, err
	}
	l := &Link{
		Kind:    kind,
		conn:    conn,
		session: session,
		Inbound: !initiator,
		Since:   time.Now(),
		high:    make(chan frame, 512),
		media:   make(chan mediaFrame, 512),
		normal:  make(chan frame, 2048),
		bulk:    make(chan frame, 6),
		done:    make(chan struct{}),
		shared:  map[string]bool{},
		tags:    map[[16]byte]bool{},
	}
	if initiator {
		l.send, l.recv = up, down
	} else {
		l.send, l.recv = down, up
	}
	l.lastRecv.Store(time.Now().UnixMilli())
	if quiet {
		l.Peer = "~" + hex.EncodeToString(session[:8])
		return l, l.confirmKeys(initiator, cfg.mask)
	}

	// key(32) signature(64) length(1) device(n) kind
	proof := func(role string) []byte {
		sig := id.Sign("link/"+role, append(session[:], cfg.device...))
		out := append(append([]byte{}, id.pub...), sig...)
		out = append(append(out, byte(len(cfg.device))), cfg.device...)
		if initiator {
			out = append(out, kind...)
		}
		return out
	}
	check := func(role string) error {
		typ, data, err := l.readFrame()
		if err != nil {
			return err
		}
		if typ != frHello || len(data) < 97 || len(data) > 140 || len(data) < 97+int(data[96]) {
			return errHandshake
		}
		n := 97 + int(data[96])
		peer, dev := hex.EncodeToString(data[:32]), string(data[97:n])
		if !okDevice(dev) || !Verify(peer, "link/"+role, append(session[:], dev...), data[32:96]) {
			return errHandshake
		}
		if peer == id.ID && dev == cfg.device {
			return errSelfLink
		}
		if cfg.expect != "" && peer != cfg.expect {
			return errWrongPeer
		}
		l.Peer, l.Device = peer, dev
		if k := string(data[n:]); kindRank(k) > 0 {
			l.Kind = k
		}
		return nil
	}
	if initiator {
		if err := check("responder"); err != nil {
			return nil, err
		}
		if err := l.writeFrame(frHello, proof("initiator")); err != nil {
			return nil, err
		}
	} else {
		if err := l.writeFrame(frHello, proof("responder")); err != nil {
			return nil, err
		}
		if err := check("initiator"); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// confirmKeys makes sure both neighbours ended up with the same keys.
func (l *Link) confirmKeys(initiator bool, mask []byte) error {
	first := func() error { return l.writeFrame(frHello, append([]byte("~"), mask...)) }
	then := func() error {
		typ, data, err := l.readFrame()
		if err == nil && (typ != frHello || len(data) == 0 || len(data) > 17 || data[0] != '~') {
			err = errHandshake
		}
		if err == nil {
			l.Mask = string(data[1:])
		}
		return err
	}
	if initiator {
		first, then = then, first
	}
	if err := first(); err != nil {
		return err
	}
	return then()
}

func counterNonce(n uint64) []byte {
	var nonce [chacha20poly1305.NonceSize]byte
	binary.BigEndian.PutUint64(nonce[4:], n)
	return nonce[:]
}

var flatePool = sync.Pool{New: func() any {
	w, _ := flate.NewWriter(io.Discard, flate.BestSpeed)
	return w
}}

func (l *Link) writeFrame(typ byte, data []byte) error {
	flags := byte(0)
	if len(data) > compressAbove && typ != frChunk && typ != frAudio && typ != frPacket && typ != frCall {
		var buf bytes.Buffer
		w := flatePool.Get().(*flate.Writer)
		w.Reset(&buf)
		_, err := w.Write(data)
		if err == nil {
			err = w.Close()
		}
		flatePool.Put(w)
		if err == nil && buf.Len() < len(data)*9/10 {
			data, flags = buf.Bytes(), flagCompressed
		}
	}
	size := 2 + len(data) + chacha20poly1305.Overhead
	if size > maxFrame {
		return errors.New("frame too large")
	}
	out := make([]byte, 4, 4+size)
	binary.BigEndian.PutUint32(out, uint32(size))
	plain := make([]byte, 0, 2+len(data))
	plain = append(plain, flags, typ)
	plain = append(plain, data...)
	out = l.send.Seal(out, counterNonce(l.sendN), plain, out[:4])
	l.sendN++
	_, err := l.conn.Write(out)
	return err
}

func (l *Link) readFrame() (byte, []byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(l.conn, head[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(head[:])
	if size > maxFrame || size < 2+chacha20poly1305.Overhead {
		return 0, nil, errHandshake
	}
	buf := make([]byte, size)
	if _, err := io.ReadFull(l.conn, buf); err != nil {
		return 0, nil, err
	}
	plain, err := l.recv.Open(buf[:0], counterNonce(l.recvN), buf, head[:])
	if err != nil {
		return 0, nil, errHandshake
	}
	l.recvN++
	flags, typ, data := plain[0], plain[1], plain[2:]
	if flags&flagCompressed != 0 {
		r := flate.NewReader(bytes.NewReader(data))
		out, err := io.ReadAll(io.LimitReader(r, 8*maxFrame+1))
		if err != nil || len(out) > 8*maxFrame {
			return 0, nil, errHandshake
		}
		data = out
	}
	return typ, data, nil
}

// Send queues a frame. Bulk frames wait for room; the others never block, and a full queue marks the
// link so the next sync repairs whatever was dropped.
func (l *Link) Send(prio int, typ byte, data []byte) bool {
	f := frame{typ, data}
	switch prio {
	case prioBulk:
		select {
		case l.bulk <- f:
			return true
		case <-l.done:
			return false
		}
	case prioHigh:
		select {
		case l.high <- f:
			return true
		default:
		}
	default:
		select {
		case l.normal <- f:
			return true
		default:
		}
	}
	l.dropped.Store(true)
	return false
}

func (l *Link) Close() {
	l.once.Do(func() {
		close(l.done)
		_ = l.conn.Close()
	})
}

func (l *Link) Closed() bool {
	select {
	case <-l.done:
		return true
	default:
		return false
	}
}

// flushClose gives queued goodbyes a moment to leave before closing.
func (l *Link) flushClose(wait time.Duration) {
	end := time.Now().Add(wait)
	for time.Now().Before(end) && len(l.high) > 0 && !l.Closed() {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	l.Close()
}

func (l *Link) writeLoop() {
	defer l.Close()
	ticker := time.NewTicker(pingInterval(l.Kind))
	defer ticker.Stop()
	put := func(f frame) bool {
		_ = l.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
		return l.writeFrame(f.typ, f.data) == nil
	}
	seen := func(m mediaFrame) frame {
		l.mediaAt.Store(m.at)
		return m.frame
	}
	for turn := 0; ; turn++ {
		var f frame
		if turn%4 == 0 { // a busy call leaves room for the messages
			select {
			case f = <-l.normal:
				if !put(f) {
					return
				}
				continue
			default:
			}
		}
		select {
		case f = <-l.high:
		default:
			select {
			case f = <-l.high:
			case m := <-l.media:
				f = seen(m)
			default:
				select {
				case <-l.done:
					return
				case f = <-l.high:
				case m := <-l.media:
					f = seen(m)
				case f = <-l.normal:
				case f = <-l.bulk:
				case <-ticker.C:
					if time.Since(time.UnixMilli(l.lastRecv.Load())) > linkDeadAfter {
						return
					}
					l.pingAt.Store(time.Now().UnixMilli())
					f = frame{frPing, nil}
				}
			}
		}
		if !put(f) {
			return
		}
	}
}

func (l *Link) readLoop(handle func(typ byte, data []byte)) {
	defer l.Close()
	for {
		typ, data, err := l.readFrame()
		if err != nil {
			return
		}
		l.lastRecv.Store(time.Now().UnixMilli())
		switch typ {
		case frPing:
			l.Send(prioHigh, frPong, nil)
		case frPong:
			if at := l.pingAt.Swap(0); at > 0 {
				l.rtt.Store(time.Now().UnixMilli() - at)
			}
		default:
			handle(typ, data)
		}
	}
}

// bucket is a small token bucket used to keep strangers from flooding a node.
type bucket struct {
	tokens float64
	last   time.Time
}

func (b *bucket) take(cost, perSecond, burst float64) bool {
	now := time.Now()
	if b.last.IsZero() {
		b.tokens = burst
	} else {
		b.tokens += now.Sub(b.last).Seconds() * perSecond
		if b.tokens > burst {
			b.tokens = burst
		}
	}
	b.last = now
	if b.tokens < cost {
		return false
	}
	b.tokens -= cost
	return true
}
