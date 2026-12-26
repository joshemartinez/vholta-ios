package netx

import (
	"bytes"
	"context"
	"io"
	"math/rand"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// simNet is a small internet in memory, with routers that behave like real ones.
type simNet struct {
	mu    sync.Mutex
	hosts map[netip.AddrPort]func(from netip.AddrPort, b []byte)
	loss  float64
}

const (
	open       = iota // no router
	cone              // answers come back only from the exact address that was called
	symmetric         // and each destination sees a different door
	blockedNAT        // lets no UDP out
)

type simConn struct {
	n     *simNet
	local netip.AddrPort
	kind  int
	wan   netip.Addr

	mu    sync.Mutex
	doors map[netip.AddrPort]netip.AddrPort // destination (or zero) -> door
	pass  map[netip.AddrPort]map[netip.AddrPort]bool
	next  uint16
	in    chan simPacket
	quit  chan struct{}
	once  sync.Once
	until time.Time
	wake  chan struct{}
}

type simPacket struct {
	from netip.AddrPort
	b    []byte
}

func (n *simNet) host(kind int, ip string) *simConn {
	c := &simConn{n: n, kind: kind, wan: netip.MustParseAddr(ip), doors: map[netip.AddrPort]netip.AddrPort{}, pass: map[netip.AddrPort]map[netip.AddrPort]bool{},
		next: uint16(20000 + rand.Intn(20000)), in: make(chan simPacket, 4096), quit: make(chan struct{}), wake: make(chan struct{}, 1)}
	c.local = netip.MustParseAddrPort("192.168.1.10:7745")
	if kind == open {
		c.local = netip.AddrPortFrom(c.wan, 3478)
		n.mu.Lock()
		n.hosts[c.local] = c.deliver
		n.mu.Unlock()
	}
	return c
}

func (c *simConn) deliver(from netip.AddrPort, b []byte) {
	select {
	case c.in <- simPacket{from, b}:
	default:
	}
}

func (c *simConn) WriteTo(b []byte, to net.Addr) (int, error) {
	dst, src := addrOf(to), c.local
	switch c.kind {
	case blockedNAT:
		return len(b), nil
	case cone, symmetric:
		c.mu.Lock()
		key := netip.AddrPort{}
		if c.kind == symmetric {
			key = dst
		}
		door, ok := c.doors[key]
		if !ok {
			c.next++
			door = netip.AddrPortFrom(c.wan, c.next)
			c.doors[key] = door
			c.pass[door] = map[netip.AddrPort]bool{}
			c.n.mu.Lock()
			c.n.hosts[door] = func(from netip.AddrPort, b []byte) {
				c.mu.Lock()
				ok := c.pass[door][from]
				c.mu.Unlock()
				if ok {
					c.deliver(from, b)
				}
			}
			c.n.mu.Unlock()
		}
		c.pass[door][dst] = true
		c.mu.Unlock()
		src = door
	}
	c.n.mu.Lock()
	h, lost := c.n.hosts[dst], rand.Float64() < c.n.loss
	c.n.mu.Unlock()
	if h != nil && !lost {
		cp := append([]byte{}, b...)
		time.AfterFunc(time.Duration(5+rand.Intn(10))*time.Millisecond, func() { h(src, cp) })
	}
	return len(b), nil
}

func (c *simConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		c.mu.Lock()
		until := c.until
		c.mu.Unlock()
		var late <-chan time.Time
		if !until.IsZero() {
			late = time.After(time.Until(until))
		}
		select {
		case p := <-c.in:
			return copy(b, p.b), net.UDPAddrFromAddrPort(p.from), nil
		case <-c.quit:
			return 0, nil, net.ErrClosed
		case <-late:
			return 0, nil, os.ErrDeadlineExceeded
		case <-c.wake:
		}
	}
}

func (c *simConn) Close() error                     { c.once.Do(func() { close(c.quit) }); return nil }
func (c *simConn) LocalAddr() net.Addr              { return net.UDPAddrFromAddrPort(c.local) }
func (c *simConn) SetWriteDeadline(time.Time) error { return nil }
func (c *simConn) SetDeadline(t time.Time) error    { return c.SetReadDeadline(t) }
func (c *simConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.until = t
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

func puncherOn(t *testing.T, c *simConn, serve bool, servers ...string) *Puncher {
	t.Helper()
	p, err := newPuncher(c, serve, func() []string { return servers }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func TestPunchThroughRouters(t *testing.T) {
	for _, x := range []struct {
		name string
		a, b int
		loss float64
		ok   bool
	}{
		{"two ordinary routers", cone, cone, 0, true},
		{"with a bad line", cone, cone, 0.15, true},
		{"one with a public address", cone, open, 0, true},
		{"symmetric with public", symmetric, open, 0, true},
		{"two symmetric ones", symmetric, symmetric, 0, false}, // Tor is for this
		{"UDP is blocked", blockedNAT, cone, 0, false},
	} {
		t.Run(x.name, func(t *testing.T) {
			t.Parallel()
			n := &simNet{hosts: map[netip.AddrPort]func(netip.AddrPort, []byte){}, loss: x.loss}
			puncherOn(t, n.host(open, "198.51.100.1"), true)
			puncherOn(t, n.host(open, "198.51.100.2"), true)
			servers := []string{"198.51.100.1:3478", "198.51.100.2:3478"}
			a, b := puncherOn(t, n.host(x.a, "203.0.113.7"), false, servers...), puncherOn(t, n.host(x.b, "203.0.113.99"), false, servers...)
			ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
			defer cancel()
			ca, cb := a.Candidates(ctx), b.Candidates(ctx)
			if x.a != blockedNAT && (len(ca) == 0 || !strings.HasPrefix(ca[0], "203.0.113.7:")) {
				t.Fatal("candidates", ca)
			}
			if x.a == symmetric && len(ca) != 2 {
				t.Fatal("a symmetric router shows two doors", ca)
			}
			if !x.ok {
				ctx, cancel = context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
			}
			token := [16]byte{1, 2, 3}
			type res struct {
				c   net.Conn
				err error
			}
			ch := make(chan res, 1)
			go func() { c, err := b.Punch(ctx, token, ca, false); ch <- res{c, err} }()
			c1, err := a.Punch(ctx, token, cb, true)
			r := <-ch
			if !x.ok {
				if err == nil || r.err == nil {
					t.Fatal("this could not work")
				}
				return
			}
			if err != nil || r.err != nil {
				t.Fatal(err, r.err)
			}
			big := bytes.Repeat([]byte("0123456789abcdef"), 1<<14)
			go func() { _, _ = c1.Write(big); _ = c1.Close() }()
			got, _ := io.ReadAll(io.LimitReader(r.c, int64(len(big))))
			if !bytes.Equal(got, big) {
				t.Fatal("what arrived is different", len(got))
			}
			if !strings.HasPrefix(c1.RemoteAddr().String(), "203.0.113.99:") {
				t.Fatal(c1.RemoteAddr())
			}
		})
	}
}

// Whoever finds the door without having been invited gets nothing.
func TestPuncherIgnoresStrangers(t *testing.T) {
	n := &simNet{hosts: map[netip.AddrPort]func(netip.AddrPort, []byte){}}
	node := puncherOn(t, n.host(open, "198.51.100.1"), true)
	home := puncherOn(t, n.host(open, "203.0.113.7"), false)
	other := puncherOn(t, n.host(open, "203.0.113.66"), false, "203.0.113.7:3478", "198.51.100.1:3478")
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if got := other.Candidates(ctx); len(got) != 1 || got[0] != "203.0.113.66:3478" {
		t.Fatal("only our nodes answer questions", got)
	}
	short, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	if _, err := other.dial(short, netip.MustParseAddrPort("203.0.113.7:3478"), [16]byte{9}); err == nil {
		t.Fatal("a stranger got in")
	}
	_, _ = node, home
}

func TestStunRoundTrip(t *testing.T) {
	for _, s := range []string{"203.0.113.5:4242", "[2001:db8::7]:65000"} {
		want := netip.MustParseAddrPort(s)
		id := [12]byte{7, 6, 5}
		got, answer, mapped, ok := parseStun(stunAnswer(id, want))
		if !ok || !answer || got != id || mapped != want {
			t.Fatal(s, mapped, ok)
		}
	}
	if _, answer, _, ok := parseStun(stunAsk([12]byte{1})); !ok || answer {
		t.Fatal("question")
	}
	for _, b := range [][]byte{nil, {1, 1}, bytes.Repeat([]byte{1}, 40)} {
		if _, _, _, ok := parseStun(b); ok {
			t.Fatal("noise accepted")
		}
	}
}

func TestPunchOnThisComputer(t *testing.T) {
	a, err := NewPuncher(0, true, func() []string { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	b, err := NewPuncher(0, false, func() []string { return []string{net.JoinHostPort("127.0.0.1", strconv.Itoa(a.Port()))} })
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if got := b.Candidates(ctx); len(got) == 0 || !strings.HasSuffix(got[0], ":"+strconv.Itoa(b.Port())) {
		t.Fatal("real sockets", got)
	}
}
