package core

import (
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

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
