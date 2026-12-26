package tor_test

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"acr/internal/model"
	"acr/internal/tor"
)

func TestLiveTorOnionV3PublishAndRotate(t *testing.T) {
	bin := tor.FindTorBinary("")
	if bin == "" {
		t.Skip("tor.exe not found on this machine; skipping live Tor test")
	}

	// Dummy local TCP listener acting as ACR hub port
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	tmpDir := t.TempDir()
	onionReady := make(chan string, 4)
	mgr := tor.NewManager(tmpDir, func(st model.TorStatus) {
		if st.OnionAddr != "" {
			select {
			case onionReady <- st.OnionAddr:
			default:
			}
		}
	})
	defer mgr.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	st, err := mgr.Start(ctx, port, true, bin, tor.BridgeConfig{Mode: tor.TransportDirect})
	if err != nil {
		t.Fatalf("mgr.Start: %v", err)
	}
	if !st.Running || st.SocksAddr == "" {
		t.Fatalf("expected Tor running with SocksAddr, got %+v", st)
	}

	var firstOnion string
	select {
	case firstOnion = <-onionReady:
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for Tor Onion v3 publish; status=%+v", mgr.Status())
	}

	if !strings.HasSuffix(firstOnion, ".onion") || len(firstOnion) < 60 {
		t.Fatalf("expected 56-char v3 .onion address, got %q", firstOnion)
	}
	t.Logf("Published live Tor Onion v3: %s (progress=%d%%)", firstOnion, mgr.Status().Progress)

	// Rotate .onion live without restarting Tor!
	rotSt, err := mgr.RotateOnion()
	if err != nil {
		t.Fatalf("RotateOnion: %v", err)
	}
	if rotSt.OnionAddr == "" || rotSt.OnionAddr == firstOnion {
		t.Fatalf("expected rotated .onion to differ from %q, got %q", firstOnion, rotSt.OnionAddr)
	}
	t.Logf("Rotated live Tor Onion v3: %s", rotSt.OnionAddr)

	mgr.Stop()
	if mgr.Status().Running {
		t.Fatalf("expected Tor stopped after Stop()")
	}
}

func TestTorDisableStopsAndBlocksDial(t *testing.T) {
	mgr := tor.NewManager(t.TempDir(), nil)
	defer mgr.Stop()

	st := mgr.SetDisabled(true)
	if !st.Disabled || !mgr.IsDisabled() {
		t.Fatalf("expected Tor disabled, got %+v", st)
	}
	if _, err := mgr.Start(context.Background(), 7742, false, "", tor.BridgeConfig{}); err == nil {
		t.Fatalf("expected Start() to fail when Tor is disabled")
	}
	if socks := mgr.ActiveSocksAddr(); socks != "" {
		t.Fatalf("expected empty ActiveSocksAddr when Tor disabled, got %q", socks)
	}
	if _, err := mgr.DialContext(context.Background(), "tcp", "example.onion:80"); err == nil {
		t.Fatalf("expected DialContext to reject when Tor disabled")
	}

	st2 := mgr.SetDisabled(false)
	if st2.Disabled || mgr.IsDisabled() {
		t.Fatalf("expected Tor re-enabled, got %+v", st2)
	}
}
