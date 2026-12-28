package tor

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"acr/internal/model"
)

// The test program plays the part of tor.exe: it stays open and holds a connection, so that the test knows
// whether it is still alive.
func TestMain(m *testing.M) {
	if at := os.Getenv("VHOLTA_FAKE_TOR"); at != "" {
		if c, err := net.Dial("tcp", at); err == nil {
			_, _ = c.Read(make([]byte, 1))
		}
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type herd struct {
	mu    sync.Mutex
	alive int
	seen  int
}

func (h *herd) count() (alive, seen int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.alive, h.seen
}

func fakeTor(t *testing.T) *herd {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	t.Setenv("VHOLTA_FAKE_TOR", l.Addr().String())
	h := &herd{}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			h.mu.Lock()
			h.alive, h.seen = h.alive+1, h.seen+1
			h.mu.Unlock()
			go func() {
				_, _ = c.Read(make([]byte, 1)) // until it dies
				h.mu.Lock()
				h.alive--
				h.mu.Unlock()
			}()
		}
	}()
	return h
}

// Turning Tor off while it was starting left it running, with its address published, while the settings said
// that it was off.
func TestTurningOffWhileStarting(t *testing.T) {
	h := fakeTor(t)
	for wait := time.Duration(0); wait <= 45*time.Millisecond; wait += 3 * time.Millisecond {
		m := NewManager(t.TempDir(), nil)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = m.Start(context.Background(), 1234, false, os.Args[0], BridgeConfig{Mode: TransportDirect})
		}()
		time.Sleep(wait)
		m.SetDisabled(true)
		<-done
		if m.Status().Running {
			t.Errorf("turned off after %v: it says it is running", wait)
		}
	}
	quiet(t, h, 0)
}

// Two changes of the settings in a row start it twice: only the last one stays.
func TestStartingTwiceLeavesOne(t *testing.T) {
	h := fakeTor(t)
	m := NewManager(t.TempDir(), nil)
	var all sync.WaitGroup
	for i := range 6 {
		all.Add(1)
		go func() {
			defer all.Done()
			time.Sleep(time.Duration(i) * 4 * time.Millisecond)
			m.Stop()
			_, _ = m.Start(context.Background(), 1234+i, false, os.Args[0], BridgeConfig{Mode: TransportDirect})
		}()
	}
	all.Wait()
	quiet(t, h, 1)
	m.Stop()
	quiet(t, h, 0)
}

// The system froze the app while Tor was starting: that time is not Tor's fault.
func TestFrozenWhileStarting(t *testing.T) {
	h := fakeTor(t)
	m := NewManager(t.TempDir(), nil)
	defer m.Stop()
	if _, err := m.Start(context.Background(), 1234, false, os.Args[0], BridgeConfig{Mode: TransportDirect}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.attemptStart = m.attemptStart.Add(-20 * time.Minute)
	m.lastProgress = m.attemptStart
	m.mu.Unlock()
	if !m.Woke(context.Background(), 1234) {
		t.Fatal("it was starting and it still is")
	}
	m.mu.Lock()
	if time.Since(m.lastProgress) > time.Minute {
		t.Error("it would move on to a bridge at once")
	}
	m.mu.Unlock()
	if m.Woke(context.Background(), 4321) {
		t.Fatal("that is another port")
	}
	quiet(t, h, 1)
}

func TestDesktopResumeWithOfflinePeer(t *testing.T) {
	if Inside != nil {
		t.Skip("embedded Tor checks its own route")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctrl, server := net.Pipe()
	defer ctrl.Close()
	defer server.Close()
	commands := make(chan string, 2)
	go func() {
		r := bufio.NewReader(server)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			commands <- line
			_, _ = io.WriteString(server, "250 OK\r\n")
		}
	}()
	m := NewManager(t.TempDir(), nil)
	m.ctrlConn, m.ctrlReader = ctrl, bufio.NewReader(ctrl)
	m.targetPort = 1234
	m.status = model.TorStatus{Running: true, Bootstrapped: true, Published: true,
		SocksAddr: ln.Addr().String(), OnionAddr: "self.onion"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if !m.Resume(ctx, 1234) || <-commands != "SIGNAL ACTIVE\r\n" {
		t.Fatal("the local daemon should remain active")
	}
	if !m.Status().Published {
		t.Fatal("resuming should preserve the service")
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.SetDeadline(time.Now().Add(time.Second))
			var greeting [3]byte
			if _, err := io.ReadFull(c, greeting[:]); err == nil {
				_, _ = c.Write([]byte{5, 0})
				_, _ = io.ReadFull(c, make([]byte, 5+len("peer.onion")+2))
				_, _ = c.Write([]byte{5, 0xf0, 0, 1, 0, 0, 0, 0, 0, 0})
			}
			_ = c.Close()
		}
	}()
	if _, err := m.DialContext(ctx, "tcp", "peer.onion:80"); err == nil {
		t.Fatal("the peer is offline")
	}
	select {
	case cmd := <-commands:
		t.Fatalf("a missing peer changed Tor state: %q", cmd)
	case <-time.After(50 * time.Millisecond):
	}
}

// The local ports are healthy, but the SOCKS server can still reject the onion route.
func TestWokeChecksOnionRoute(t *testing.T) {
	for name, replies := range map[string][]byte{
		"healthy": {0}, "retry": {4, 0}, "unreachable": {4, 4},
		"missed publication": {0}, "unpublished and unreachable": {4, 4},
	} {
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			ctrl, server := net.Pipe()
			defer ctrl.Close()
			defer server.Close()
			go func() {
				r := bufio.NewReader(server)
				for {
					if _, err := r.ReadString('\n'); err != nil {
						return
					}
					_, _ = io.WriteString(server, "250 OK\r\n")
				}
			}()
			m := NewManager(t.TempDir(), nil)
			m.ctrlConn, m.ctrlReader = ctrl, bufio.NewReader(ctrl)
			m.targetPort = 1234
			m.status = model.TorStatus{Running: true, Bootstrapped: true, Published: name != "missed publication" && name != "unpublished and unreachable",
				SocksAddr: ln.Addr().String(), OnionAddr: "self.onion"}
			go func() {
				for _, reply := range replies {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					_ = c.SetDeadline(time.Now().Add(2 * time.Second))
					if _, err := io.ReadFull(c, make([]byte, 3)); err != nil {
						c.Close()
						return
					}
					_, _ = c.Write([]byte{5, 0})
					req := make([]byte, 5+len("self.onion")+2)
					if _, err := io.ReadFull(c, req); err != nil || string(req[5:len(req)-2]) != "self.onion" {
						t.Error("expected the local onion service")
					}
					_, _ = c.Write([]byte{5, reply, 0, 1, 0, 0, 0, 0, 0, 0})
					c.Close()
				}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if got, want := m.Woke(ctx, 1234), replies[len(replies)-1] == 0; got != want {
				t.Fatalf("Woke = %v, want %v", got, want)
			}
			if name == "missed publication" && !m.Status().Published {
				t.Fatal("a successful onion connection should confirm publication")
			}
			if name == "unpublished and unreachable" && m.Status().Published {
				t.Fatal("a failed connection cannot confirm publication")
			}
		})
	}
}

// quiet waits until the number of programs settles.
func quiet(t *testing.T, h *herd, want int) {
	t.Helper()
	for range 30 {
		time.Sleep(100 * time.Millisecond)
		if alive, _ := h.count(); alive == want {
			time.Sleep(300 * time.Millisecond) // none is on its way
			if alive, _ = h.count(); alive == want {
				return
			}
		}
	}
	alive, seen := h.count()
	t.Errorf("%d of %d are still running, want %d", alive, seen, want)
}
