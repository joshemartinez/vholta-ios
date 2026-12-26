package core

import (
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func mustID(t testing.TB) *Identity {
	t.Helper()
	id, err := NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func tcpPair(t testing.TB) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ch := make(chan net.Conn, 1)
	go func() { c, _ := ln.Accept(); ch <- c }()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return a, <-ch
}

func linkPair(t testing.TB, a, b *Identity) (*Link, *Link) {
	t.Helper()
	ca, cb := tcpPair(t)
	type res struct {
		l   *Link
		err error
	}
	ch := make(chan res, 1)
	go func() {
		l, err := handshake(context.Background(), cb, handshakeConfig{id: b, device: "devb", kind: KindLAN})
		ch <- res{l, err}
	}()
	la, err := handshake(context.Background(), ca, handshakeConfig{id: a, device: "deva", kind: KindLAN, initiator: true, expect: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	r := <-ch
	if r.err != nil {
		t.Fatal(r.err)
	}
	return la, r.l
}

func TestSealedBoxOnlyOpensForAddressee(t *testing.T) {
	t.Parallel()
	a, b, c := mustID(t), mustID(t), mustID(t)
	box, err := SealTo(b.ID, []byte("hola"), []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := b.OpenBox(box, []byte("x"))
	if err != nil || string(got) != "hola" {
		t.Fatalf("addressee could not open: %q %v", got, err)
	}
	if _, err := c.OpenBox(box, []byte("x")); err == nil {
		t.Fatal("a third person opened the box")
	}
	if _, err := b.OpenBox(box, []byte("y")); err == nil {
		t.Fatal("wrong context accepted")
	}
	ab, _ := a.SharedKey(b.ID, "dm")
	ba, _ := b.SharedKey(a.ID, "dm")
	ac, _ := a.SharedKey(c.ID, "dm")
	if ab != ba || ab == ac {
		t.Fatal("shared keys do not match")
	}
	if a2, _ := a.SharedKey(b.ID, "other"); a2 == ab {
		t.Fatal("purposes must give different keys")
	}
}

func TestSignatureDomains(t *testing.T) {
	t.Parallel()
	a, b := mustID(t), mustID(t)
	sig := a.Sign("one", []byte("m"))
	if !Verify(a.ID, "one", []byte("m"), sig) || Verify(a.ID, "two", []byte("m"), sig) || Verify(b.ID, "one", []byte("m"), sig) {
		t.Fatal("signature domain separation broken")
	}
}

func TestLinkHandshakeAndFrames(t *testing.T) {
	t.Parallel()
	a, b := mustID(t), mustID(t)
	la, lb := linkPair(t, a, b)
	if la.at() != b.ID+"/devb" || lb.at() != a.ID+"/deva" || la.session != lb.session {
		t.Fatal("identities were not proven")
	}
	big := bytes.Repeat([]byte("vholta "), 40000)
	got := make(chan []byte, 4)
	go lb.readLoop(func(typ byte, data []byte) { got <- append([]byte{typ}, data...) })
	go la.writeLoop()
	go lb.writeLoop()
	la.Send(prioNormal, frMsg, []byte("hey"))
	la.Send(prioNormal, frMsg, big)
	for _, want := range [][]byte{[]byte("hey"), big} {
		select {
		case g := <-got:
			if g[0] != frMsg || !bytes.Equal(g[1:], want) {
				t.Fatal("frame corrupted")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("frame not received")
		}
	}
	la.Close()
	select {
	case <-lb.done:
	case <-time.After(5 * time.Second):
		t.Fatal("other side did not notice the close")
	}
}

func TestLinkRejectsWrongPersonAndTampering(t *testing.T) {
	t.Parallel()
	a, b, other := mustID(t), mustID(t), mustID(t)
	ca, cb := tcpPair(t)
	go func() {
		_, _ = handshake(context.Background(), cb, handshakeConfig{id: b, device: "devb", kind: KindLAN})
		cb.Close()
	}()
	// Whoever is not the person we call does not even answer.
	if l, err := handshake(context.Background(), ca, handshakeConfig{id: a, device: "deva", kind: KindLAN, initiator: true, expect: other.ID}); err == nil || l != nil {
		t.Fatal("linked with the wrong person")
	}

	// A middleman that flips one bit of the encrypted part must break the handshake.
	c1, m1 := tcpPair(t)
	m2, c2 := tcpPair(t)
	go func() { _, _ = io.Copy(m2, m1) }()
	go func() {
		buf := make([]byte, 4096)
		seen := 0
		for {
			n, err := m2.Read(buf)
			if err != nil {
				m1.Close()
				return
			}
			for i := 0; i < n; i++ {
				if seen+i == 32+1088+20 {
					buf[i] ^= 1
				}
			}
			seen += n
			_, _ = m1.Write(buf[:n])
		}
	}()
	go func() {
		_, _ = handshake(context.Background(), c2, handshakeConfig{id: b, device: "devb", kind: KindLAN})
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := handshake(ctx, c1, handshakeConfig{id: a, device: "deva", kind: KindLAN, initiator: true, expect: b.ID}); err == nil {
		t.Fatal("tampered handshake accepted")
	}
}

func TestLinkRejectsOtherProtocols(t *testing.T) {
	t.Parallel()
	b := mustID(t)
	ca, cb := tcpPair(t)
	go func() { _, _ = ca.Write([]byte("GET / HTTP/1.1\r\n" + strings.Repeat("x", 4096))) }()
	if _, err := handshake(context.Background(), cb, handshakeConfig{id: b, device: "devb", kind: KindLAN}); err == nil {
		t.Fatal("something that is not Vholta got in")
	}
}
