package netx

import (
	"context"
	"os"
	"testing"
	"time"
)

// VHOLTA_LIVE_NET=1 go test -run LiveReach ./internal/netx
func TestLiveReach(t *testing.T) {
	if os.Getenv("VHOLTA_LIVE_NET") == "" {
		t.Skip("set VHOLTA_LIVE_NET to run")
	}
	got := make(chan Status, 8)
	r := NewReach(func() []string { return PublicServers }, func(ns Status) { got <- ns })
	defer r.Stop()
	r.Configure(context.Background(), true, 7798, "", false)
	timeout := time.After(30 * time.Second)
	for {
		select {
		case ns := <-got:
			if !ns.Probing {
				t.Logf("publicIP=%s upnp=%v wan=%s extPort=%d cgnat=%v url=%v err=%s",
					maskIP(ns.PublicIP), ns.UPnP, maskIP(ns.UPnPExternal), ns.PublicPort, ns.CGNAT, ns.Addr != "", ns.Error)
				return
			}
		case <-timeout:
			t.Fatal("probe timeout")
		}
	}
}

func maskIP(s string) string {
	if len(s) > 4 {
		return s[:len(s)-4] + "xxxx"
	}
	return s
}
