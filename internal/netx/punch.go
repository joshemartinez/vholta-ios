package netx

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

// Puncher opens direct connections between two computers that are behind routers. Both ask a third
// one how they are seen from outside, exchange that by the road they already have, and then knock at
// the same time from the same socket: each router takes the other's knock for an answer. The knocks
// are ordinary STUN packets whose number only the two of them can compute.
//
// What travels inside is QUIC with throwaway certificates; who is on the other side is proved by the
// handshake of the engine, which runs over the returned connection.
type Puncher struct {
	tr      *quic.Transport
	ln      *quic.Listener
	servers func() []string
	serve   bool // answer anyone who asks how they are seen
	v6      func() string
	stop    context.CancelFunc
	ctx     context.Context

	mu      sync.Mutex
	asks    map[[12]byte]chan netip.AddrPort // our questions to STUN servers
	meets   map[[12]byte]*meeting            // knocks we expect
	calls   map[[32]byte]*meeting            // proofs of who calls
	friends map[netip.AddrPort]time.Time     // addresses that knocked well: only they can connect
}

type meeting struct {
	seen   chan netip.AddrPort
	conn   chan net.Conn
	answer [32]byte // proves to the caller that we know the token too
}

var (
	errNoWay = errors.New("no_direct_way")
	quicConf = &quic.Config{HandshakeIdleTimeout: 6 * time.Second, MaxIdleTimeout: 50 * time.Second, KeepAlivePeriod: 15 * time.Second,
		MaxIncomingStreams: 1, MaxIncomingUniStreams: -1}
)

// NewPuncher binds the socket. It tries the same port number as the listener, so that opening one
// port on a router by hand is enough. serve makes it answer STUN questions, as our own nodes do.
func NewPuncher(port int, serve bool, servers func() []string) (*Puncher, error) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{Port: port})
	if err != nil {
		if pc, err = net.ListenUDP("udp", nil); err != nil {
			return nil, err
		}
	}
	return newPuncher(pc, serve, servers, publicV6)
}

func newPuncher(pc net.PacketConn, serve bool, servers func() []string, v6 func() string) (*Puncher, error) {
	cert, err := throwaway()
	if err != nil {
		return nil, err
	}
	p := &Puncher{servers: servers, serve: serve, v6: v6, asks: map[[12]byte]chan netip.AddrPort{}, meets: map[[12]byte]*meeting{},
		calls: map[[32]byte]*meeting{}, friends: map[netip.AddrPort]time.Time{}}
	p.ctx, p.stop = context.WithCancel(context.Background())
	p.tr = &quic.Transport{Conn: pc, DisableVersionNegotiationPackets: true, ConnContext: func(ctx context.Context, i *quic.ClientInfo) (context.Context, error) {
		if !p.expected(i.RemoteAddr) {
			return nil, errNoWay
		}
		return ctx, nil
	}}
	p.ln, err = p.tr.Listen(&tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h3"}, MinVersion: tls.VersionTLS13}, quicConf)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	go p.read()
	go p.accept()
	return p, nil
}

func (p *Puncher) Close() {
	p.stop()
	_ = p.ln.Close()
	_ = p.tr.Close()
	_ = p.tr.Conn.Close()
}

func (p *Puncher) Port() int {
	if a, ok := p.tr.Conn.LocalAddr().(*net.UDPAddr); ok {
		return a.Port
	}
	return 0
}

func throwaway() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tpl := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(1, 0, 0)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}

func addrOf(a net.Addr) netip.AddrPort {
	if u, ok := a.(*net.UDPAddr); ok {
		x := u.AddrPort()
		return netip.AddrPortFrom(x.Addr().Unmap(), x.Port())
	}
	x, _ := netip.ParseAddrPort(a.String())
	return netip.AddrPortFrom(x.Addr().Unmap(), x.Port())
}

func (p *Puncher) expected(a net.Addr) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	at, ok := p.friends[addrOf(a)]
	return ok && time.Since(at) < time.Minute
}

// ---------------------------------------------------------------------------
// STUN: how we are seen from outside
// ---------------------------------------------------------------------------

func stunAsk(id [12]byte) []byte {
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b, 0x0001)
	binary.BigEndian.PutUint32(b[4:], stunMagicCookie)
	copy(b[8:], id[:])
	return b
}

func stunAnswer(id [12]byte, to netip.AddrPort) []byte {
	b := make([]byte, 20, 44)
	binary.BigEndian.PutUint16(b, 0x0101)
	binary.BigEndian.PutUint32(b[4:], stunMagicCookie)
	copy(b[8:], id[:])
	ip := to.Addr().AsSlice()
	family := byte(1)
	if len(ip) == 16 {
		family = 2
	}
	b = binary.BigEndian.AppendUint16(b, 0x0020)
	b = binary.BigEndian.AppendUint16(b, uint16(4+len(ip)))
	b = append(b, 0, family)
	b = binary.BigEndian.AppendUint16(b, to.Port()^uint16(stunMagicCookie>>16))
	for i, c := range ip {
		b = append(b, c^b[4+i]) // the cookie and then the number of the question
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)-20))
	return b
}

// parseStun understands questions and answers. mapped is only valid in answers.
func parseStun(b []byte) (id [12]byte, answer bool, mapped netip.AddrPort, ok bool) {
	if len(b) < 20 || binary.BigEndian.Uint32(b[4:]) != stunMagicCookie || 20+int(binary.BigEndian.Uint16(b[2:])) > len(b) {
		return
	}
	copy(id[:], b[8:20])
	switch binary.BigEndian.Uint16(b) {
	case 0x0001:
		return id, false, mapped, true
	case 0x0101:
	default:
		return
	}
	attrs := b[20 : 20+int(binary.BigEndian.Uint16(b[2:]))]
	for len(attrs) >= 4 {
		typ, l := binary.BigEndian.Uint16(attrs), int(binary.BigEndian.Uint16(attrs[2:]))
		if 4+l > len(attrs) {
			break
		}
		v := attrs[4 : 4+l]
		if (typ == 0x0020 || typ == 0x0001 && !mapped.IsValid()) && (l == 8 && v[1] == 1 || l == 20 && v[1] == 2) {
			port, ip := binary.BigEndian.Uint16(v[2:]), append([]byte{}, v[4:]...)
			if typ == 0x0020 {
				port ^= uint16(stunMagicCookie >> 16)
				for i := range ip {
					ip[i] ^= b[4+i]
				}
			}
			a, _ := netip.AddrFromSlice(ip)
			mapped = netip.AddrPortFrom(a.Unmap(), port)
		}
		l = (l + 3) &^ 3
		if 4+l > len(attrs) {
			break
		}
		attrs = attrs[4+l:]
	}
	return id, true, mapped, mapped.IsValid()
}

func (p *Puncher) read() {
	buf := make([]byte, 1500)
	for {
		n, from, err := p.tr.ReadNonQUICPacket(p.ctx, buf)
		if err != nil {
			return
		}
		id, answer, mapped, ok := parseStun(buf[:n])
		if !ok {
			continue
		}
		p.mu.Lock()
		if answer {
			if c := p.asks[id]; c != nil {
				select {
				case c <- mapped:
				default:
				}
			}
			p.mu.Unlock()
			continue
		}
		m := p.meets[id]
		if m != nil {
			p.friends[addrOf(from)] = time.Now()
			select {
			case m.seen <- addrOf(from):
			default:
			}
		}
		p.mu.Unlock()
		if m == nil && p.serve { // expected knocks get a knock back; strangers only hear from our nodes
			_, _ = p.tr.WriteTo(stunAnswer(id, addrOf(from)), from)
		}
	}
}

func resolve(ctx context.Context, server string) (net.Addr, error) {
	host, port, err := net.SplitHostPort(server)
	if err != nil {
		return nil, err
	}
	n, err := net.DefaultResolver.LookupPort(ctx, "udp", port)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil {
		if ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip6", host); err != nil {
			return nil, err
		}
	}
	return net.UDPAddrFromAddrPort(netip.AddrPortFrom(ips[0].Unmap(), uint16(n))), nil
}

// ask gives our address as a server sees it.
func (p *Puncher) ask(ctx context.Context, server string) (out netip.AddrPort, err error) {
	to, err := resolve(ctx, server)
	if err != nil {
		return out, err
	}
	var id [12]byte
	if _, err := rand.Read(id[:]); err != nil {
		return out, err
	}
	c := make(chan netip.AddrPort, 1)
	p.mu.Lock()
	p.asks[id] = c
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.asks, id); p.mu.Unlock() }()
	for wait := 300 * time.Millisecond; ; wait *= 2 {
		if _, err := p.tr.WriteTo(stunAsk(id), to); err != nil {
			return out, err
		}
		select {
		case out = <-c:
			return out, nil
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(wait):
			if wait > 2*time.Second {
				return out, errors.New("stun: no answer")
			}
		}
	}
}

// Candidates are the addresses where someone could find this socket right now.
func (p *Puncher) Candidates(ctx context.Context) (out []string) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	have := map[string]bool{}
	add := func(s string) {
		if s != "" && !have[s] {
			have[s] = true
			out = append(out, s)
		}
	}
	list := p.servers()
	answers := make(chan string, len(list))
	for _, s := range list {
		go func() {
			a, err := p.ask(ctx, s)
			if err != nil {
				answers <- ""
				return
			}
			answers <- a.String()
		}()
	}
	good := 0
	for range list { // two are enough: if they differ, the router uses one door per destination
		if a := <-answers; a != "" {
			add(a)
			if good++; good == 2 {
				break
			}
		}
	}
	if p.v6 != nil {
		if ip := p.v6(); ip != "" {
			add(net.JoinHostPort(ip, strconv.Itoa(p.Port())))
		}
	}
	return out
}

// publicV6 is the address this computer would use to go out by IPv6. Nothing is sent.
func publicV6() string {
	c, err := net.Dial("udp6", "[2001:db8::1]:9")
	if err != nil {
		return ""
	}
	defer c.Close()
	ip := c.LocalAddr().(*net.UDPAddr).AddrPort().Addr()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is4In6() {
		return ""
	}
	return ip.WithZone("").String()
}

// ---------------------------------------------------------------------------
// Meeting someone
// ---------------------------------------------------------------------------

func proof(token [16]byte, what string) (out [32]byte) {
	h := hmac.New(sha256.New, token[:])
	h.Write([]byte("vh3/punch/" + what))
	copy(out[:], h.Sum(nil))
	return out
}

func short(b [32]byte) (out [12]byte) { copy(out[:], b[:]); return out }

// Punch knocks on every address of the other side until one answers. Both sides must call it at
// about the same time, one of them as caller.
func (p *Puncher) Punch(ctx context.Context, token [16]byte, addrs []string, caller bool) (net.Conn, error) {
	mine, theirs := short(proof(token, "knock/answers")), short(proof(token, "knock/calls"))
	if caller {
		mine, theirs = theirs, mine
	}
	m := &meeting{seen: make(chan netip.AddrPort, 8), conn: make(chan net.Conn, 1), answer: proof(token, "answer")}
	call := proof(token, "call")
	p.mu.Lock()
	p.meets[theirs] = m
	if !caller {
		p.calls[call] = m
	}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.meets, theirs)
		delete(p.calls, call)
		for a, at := range p.friends {
			if time.Since(at) > time.Minute {
				delete(p.friends, a)
			}
		}
		p.mu.Unlock()
		select { // it arrived when nobody waited any more
		case c := <-m.conn:
			_ = c.Close()
		default:
		}
	}()
	to := map[netip.AddrPort]bool{}
	for _, s := range addrs {
		if a, err := netip.ParseAddrPort(s); err == nil && !a.Addr().IsLoopback() && !a.Addr().IsUnspecified() {
			to[netip.AddrPortFrom(a.Addr().Unmap(), a.Port())] = true
		}
	}
	knock := func() {
		for a := range to {
			_, _ = p.tr.WriteTo(stunAsk(mine), net.UDPAddrFromAddrPort(a))
		}
	}
	knock()
	tick := time.NewTicker(180 * time.Millisecond)
	defer tick.Stop()
	won := make(chan net.Conn, 1)
	dialed := map[netip.AddrPort]bool{}
	dctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return nil, errNoWay
		case <-tick.C:
			knock()
		case a := <-m.seen:
			to[a] = true // routers may show an address nobody announced
			_, _ = p.tr.WriteTo(stunAsk(mine), net.UDPAddrFromAddrPort(a))
			if caller && !dialed[a] && len(dialed) < 6 {
				dialed[a] = true
				go func() {
					c, err := p.dial(dctx, a, token)
					if err != nil {
						return
					}
					select {
					case won <- c:
					default:
						_ = c.Close()
					}
				}()
			}
		case c := <-won:
			return c, nil
		case c := <-m.conn:
			return c, nil
		}
	}
}

func (p *Puncher) dial(ctx context.Context, to netip.AddrPort, token [16]byte) (net.Conn, error) {
	q, err := p.tr.Dial(ctx, net.UDPAddrFromAddrPort(to), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"h3"}, MinVersion: tls.VersionTLS13}, quicConf)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (net.Conn, error) { _ = q.CloseWithError(0, ""); return nil, err }
	s, err := q.OpenStreamSync(ctx)
	if err != nil {
		return fail(err)
	}
	_ = s.SetDeadline(time.Now().Add(5 * time.Second))
	call, want, got := proof(token, "call"), proof(token, "answer"), [32]byte{}
	if _, err := s.Write(call[:]); err != nil {
		return fail(err)
	}
	if _, err := io.ReadFull(s, got[:]); err != nil {
		return fail(err)
	}
	if !hmac.Equal(got[:], want[:]) {
		return fail(errNoWay)
	}
	_ = s.SetDeadline(time.Time{})
	return &quicConn{s, q}, nil
}

func (p *Puncher) accept() {
	for {
		q, err := p.ln.Accept(p.ctx)
		if err != nil {
			return
		}
		go p.answer(q)
	}
}

func (p *Puncher) answer(q *quic.Conn) {
	ctx, cancel := context.WithTimeout(p.ctx, 6*time.Second)
	defer cancel()
	s, err := q.AcceptStream(ctx)
	if err != nil {
		_ = q.CloseWithError(0, "")
		return
	}
	_ = s.SetDeadline(time.Now().Add(5 * time.Second))
	var got [32]byte
	_, err = io.ReadFull(s, got[:])
	p.mu.Lock()
	m := p.calls[got]
	delete(p.calls, got) // one call for each meeting
	p.mu.Unlock()
	if err != nil || m == nil {
		_ = q.CloseWithError(0, "")
		return
	}
	if _, err := s.Write(m.answer[:]); err != nil {
		_ = q.CloseWithError(0, "")
		return
	}
	_ = s.SetDeadline(time.Time{})
	select {
	case m.conn <- &quicConn{s, q}:
	default:
		_ = q.CloseWithError(0, "")
	}
}

// quicConn is a QUIC connection with a single stream, used like any other connection.
type quicConn struct {
	*quic.Stream
	q *quic.Conn
}

func (c *quicConn) LocalAddr() net.Addr  { return c.q.LocalAddr() }
func (c *quicConn) RemoteAddr() net.Addr { return net.UDPAddrFromAddrPort(addrOf(c.q.RemoteAddr())) }

func (c *quicConn) Close() error {
	c.Stream.CancelRead(0)
	err := c.Stream.Close()
	time.AfterFunc(300*time.Millisecond, func() { _ = c.q.CloseWithError(0, "") }) // let the last bytes leave
	return err
}
