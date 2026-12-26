package tor

import (
	"context"
	"net"
	"os"
	"sync"
	"testing"
	"time"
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
	if !m.Woke(1234) {
		t.Fatal("it was starting and it still is")
	}
	m.mu.Lock()
	if time.Since(m.lastProgress) > time.Minute {
		t.Error("it would move on to a bridge at once")
	}
	m.mu.Unlock()
	if m.Woke(4321) {
		t.Fatal("that is another port")
	}
	quiet(t, h, 1)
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
