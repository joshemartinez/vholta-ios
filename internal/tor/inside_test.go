//go:build ptinside

package tor

import (
	"bufio"
	"context"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"acr/internal/model"
	"acr/internal/pt"
)

// TestInside runs Tor as iOS does, with a normal program behind the same door:
// VHOLTA_TOR=path of tor VHOLTA_MODE=direct|snowflake go test -modfile=go.ios.mod -tags ptinside -run Inside ./internal/tor
func TestInside(t *testing.T) {
	bin, mode := os.Getenv("VHOLTA_TOR"), os.Getenv("VHOLTA_MODE")
	if bin == "" {
		t.Skip("set VHOLTA_TOR to run")
	}
	runs := 0
	Inside = &Embedded{Bridges: pt.Names, Listen: pt.Listen, Run: func(args []string) (net.Conn, <-chan struct{}, error) {
		runs++
		cmd := exec.Command(bin, args...)
		if err := cmd.Start(); err != nil {
			return nil, nil, err
		}
		ended := make(chan struct{})
		go func() { _ = cmd.Wait(); close(ended) }()
		ours, theirs := net.Pipe()
		go func() {
			line, _ := bufio.NewReader(theirs).ReadString('\n')
			if strings.HasPrefix(line, "SIGNAL HALT") {
				_ = cmd.Process.Kill()
			}
		}()
		return ours, ended, nil
	}}
	defer func() { Inside = nil }()
	changes := make(chan model.TorStatus, 200)
	m := NewManager(t.TempDir(), func(s model.TorStatus) { changes <- s })
	defer m.Stop()
	if s := m.Status(); !s.BinaryFound || !s.BridgesAvailable {
		t.Fatalf("%+v", s)
	}
	wait := func(what string, ok func(model.TorStatus) bool) {
		t.Helper()
		end := time.After(100 * time.Second)
		for {
			select {
			case s := <-changes:
				t.Log(s.Transport, s.Progress, s.Summary, s.Error, s.Published)
				if ok(s) {
					return
				}
			case <-end:
				t.Fatal("never happened: " + what)
			}
		}
	}
	if _, err := m.Start(context.Background(), 7999, false, "", BridgeConfig{Mode: mode}); err != nil {
		t.Fatal(err)
	}
	wait("Tor is ready", func(s model.TorStatus) bool { return s.Bootstrapped })
	if !m.Alive(7999) || m.Alive(1) {
		t.Fatal("it has to answer")
	}
	m.Stop()
	if m.Alive(7999) {
		t.Fatal("it was stopped")
	}
	if _, err := m.Start(context.Background(), 7999, false, "", BridgeConfig{Mode: mode}); err != nil {
		t.Fatal(err)
	}
	wait("Tor is ready again", func(s model.TorStatus) bool { return s.Bootstrapped })
	if runs != 2 {
		t.Fatal("runs", runs)
	}
}

func TestInsideBridges(t *testing.T) {
	Inside = &Embedded{Bridges: pt.Names, Listen: pt.Listen}
	defer func() { Inside = nil }()
	if got := buildPlan(BridgeConfig{}, insideName, ""); strings.Join(got, " ") != "direct snowflake" {
		t.Fatal(got)
	}
	own := []string{"obfs4 1.2.3.4:5 AA cert=x", "webtunnel 192.0.2.3:1 BB url=https://a.example/x", "1.2.3.4:443 CC"}
	got := insideLines(TransportCustom, own)
	if len(got) != 4 || !strings.HasPrefix(got[1], "Bridge webtunnel") || !strings.HasPrefix(got[2], "ClientTransportPlugin webtunnel socks5 127.0.0.1:") || got[3] != "Bridge 1.2.3.4:443 CC" {
		t.Fatal(got)
	}
	if transportUsable(TransportCustom, insideName, own[:1]) || transportUsable(TransportMeek, insideName, nil) {
		t.Fatal("those are not here")
	}
}
