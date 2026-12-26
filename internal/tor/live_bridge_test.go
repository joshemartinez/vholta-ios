package tor_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"acr/internal/model"
	"acr/internal/tor"
)

// Live check against the real Tor network: VHOLTA_LIVE_TOR=snowflake|obfs4|meek go test -run LiveBridge
func TestLiveBridgeBootstrap(t *testing.T) {
	mode := os.Getenv("VHOLTA_LIVE_TOR")
	if mode == "" {
		t.Skip("set VHOLTA_LIVE_TOR to run")
	}
	bin, _ := filepath.Abs("../../portable/tor/tor.exe")
	done := make(chan model.TorStatus, 64)
	mgr := tor.NewManager(t.TempDir(), func(st model.TorStatus) {
		select {
		case done <- st:
		default:
		}
	})
	defer mgr.Stop()
	start := time.Now()
	if _, err := mgr.Start(context.Background(), 7799, false, bin, tor.BridgeConfig{Mode: mode}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Minute)
	last := -1
	for {
		select {
		case st := <-done:
			if st.Progress != last {
				last = st.Progress
				t.Logf("[%s %3ds] %d%% %s onion=%v err=%s", st.Transport, int(time.Since(start).Seconds()), st.Progress, st.Summary, st.OnionAddr != "", st.Error)
			}
			if st.Bootstrapped && st.OnionAddr != "" {
				t.Logf("OK via %s in %s", st.Transport, time.Since(start).Round(time.Second))
				return
			}
		case <-deadline:
			t.Fatalf("no bootstrap via %s: %+v", mode, mgr.Status())
		}
	}
}
