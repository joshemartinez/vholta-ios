package core

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestAwakeReleasesPendingDial(t *testing.T) {
	peer := mustID(t).ID
	started := make(chan struct{})
	n := newNode(NodeConfig{
		ID: mustID(t),
		Targets: func() []Target {
			return []Target{{User: peer, Points: []Endpoint{{KindTor, "peer.onion:80"}}}}
		},
		DialTor: func(context.Context, string) (net.Conn, error) {
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				var first [1]byte
				if _, err := io.ReadFull(server, first[:]); err != nil {
					return
				}
				close(started)
				_, _ = io.Copy(io.Discard, server)
			}()
			return client, nil
		},
	})
	defer n.close()
	if _, err := n.listen("127.0.0.1", 0); err != nil {
		t.Fatal(err)
	}
	n.dialRound()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("the handshake did not start")
	}
	n.awake("127.0.0.1")
	until(t, "the previous network releases the dial slot", func() bool {
		n.mu.Lock()
		defer n.mu.Unlock()
		return n.dials[peer] == nil && n.nDial == 0
	})
}

// A phone freezes the app for a while: when it runs again its door is gone and some of its links are
// dead, though nothing told it so.
func TestAwake(t *testing.T) {
	ana, beto := newPeer(t, "ana"), newPeer(t, "beto")
	ana.link(beto)

	// caro is reached through a road that will stop working without a word.
	caro := newPeer(t, "caro")
	road, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer road.Close()
	var broken atomic.Bool
	go func() {
		for {
			in, err := road.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", caro.Port()))
			if err != nil {
				return
			}
			pass := func(to, from net.Conn) {
				b := make([]byte, 32<<10)
				for {
					n, err := from.Read(b)
					if err != nil {
						_ = to.Close()
						return
					}
					if !broken.Load() {
						_, _ = to.Write(b[:n])
					}
				}
			}
			go pass(in, out)
			go pass(out, in)
		}
	}()
	if err := ana.ConnectTo(caro.me, Endpoint{KindLAN, road.Addr().String()}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	until(t, "the link by the road", func() bool { return ana.Linked(caro.me) && caro.Linked(ana.me) })

	ana.node.mu.Lock()
	_ = ana.node.ln.Close()
	ana.node.mu.Unlock()
	broken.Store(true)
	good, dead := ana.node.LinkTo(beto.me), ana.node.LinkTo(caro.me)
	ana.Awake()
	dora := newPeer(t, "dora")
	dora.link(ana)
	until(t, "the dead link closes", dead.Closed)
	if good.Closed() {
		t.Fatal("a link that answers has to stay")
	}
}

// Phones close apps without a word. Whoever was just met must be found again after that.
func TestClosedRightAfterJoining(t *testing.T) {
	ana, beto := newPeer(t, "ana"), newPeer(t, "beto")
	space, err := ana.CreateCommunity("Casa", "", Template{Categories: []TemplateCategory{{Name: "Texto", Text: []string{"general"}}}})
	if err != nil {
		t.Fatal(err)
	}
	code, err := ana.CreateInvite(space, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	beto.link(ana)
	if _, err := beto.Join(code); err != nil {
		t.Fatal(err)
	}
	until(t, "beto is in", func() bool { return beto.members(space) == 2 })
	began := time.Now()
	until(t, "ana is on the disk of beto", func() bool {
		var doc peopleDoc
		_, _ = beto.store.LoadDoc("people", &doc)
		x := doc.Known[ana.me]
		return x != nil && len(x.Devs) > 0
	})
	if d := time.Since(began); d > 700*time.Millisecond {
		t.Fatal("it took", d)
	}
}
