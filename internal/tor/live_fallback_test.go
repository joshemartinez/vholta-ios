package tor

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"acr/internal/model"
)

// VHOLTA_LIVE_FALLBACK=1: direct Tor is blackholed (dead SOCKS proxy) so auto mode must fall back to bridges.
func TestLiveAutoFallback(t *testing.T) {
	if os.Getenv("VHOLTA_LIVE_FALLBACK") == "" {
		t.Skip("set VHOLTA_LIVE_FALLBACK to run")
	}
	testDirectTorrc = []string{"Socks5Proxy 127.0.0.1:9"}
	defer func() { testDirectTorrc = nil }()
	bin, _ := filepath.Abs("../../portable/tor/tor.exe")
	ch := make(chan model.TorStatus, 64)
	mgr := NewManager(t.TempDir(), func(st model.TorStatus) {
		select {
		case ch <- st:
		default:
		}
	})
	defer mgr.Stop()
	start := time.Now()
	if _, err := mgr.Start(context.Background(), 7797, false, bin, BridgeConfig{Mode: "auto"}); err != nil {
		t.Fatal(err)
	}
	last := ""
	deadline := time.After(6 * time.Minute)
	for {
		select {
		case st := <-ch:
			key := st.Transport + "|" + st.Summary
			if key != last {
				last = key
				t.Logf("[%3ds] %s %d/%d %d%% %s", int(time.Since(start).Seconds()), st.Transport, st.Attempt, st.Attempts, st.Progress, st.Summary)
			}
			if st.Bootstrapped && st.OnionAddr != "" {
				if st.Transport == TransportDirect {
					t.Fatal("direct should have been blocked")
				}
				t.Logf("fell back to %s OK in %s", st.Transport, time.Since(start).Round(time.Second))
				if got := mgr.loadPreferredTransport(); got != st.Transport {
					t.Fatalf("preferred transport not saved: %q", got)
				}
				return
			}
		case <-deadline:
			t.Fatalf("no fallback bootstrap: %+v", mgr.Status())
		}
	}
}
