//go:build ptinside

package tor

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"acr/internal/model"
	"acr/internal/pt"
)

// TestInside runs Tor as iOS does, with a normal program that is only started once:
// VHOLTA_TOR=path of tor go test -modfile=go.ios.mod -tags ptinside -run Inside ./internal/tor
func TestInside(t *testing.T) {
	bin := os.Getenv("VHOLTA_TOR")
	if bin == "" {
		t.Skip("set VHOLTA_TOR to run")
	}
	runs := 0
	Inside = &Embedded{Bridges: pt.Names, Listen: pt.Listen, Run: func(args []string) (<-chan struct{}, error) {
		runs++
		cmd := exec.Command(bin, args...)
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		ended := make(chan struct{})
		go func() { _ = cmd.Wait(); close(ended) }()
		t.Cleanup(func() { _ = cmd.Process.Kill(); <-ended })
		return ended, nil
	}}
	defer func() { Inside = nil }()
	changes := make(chan model.TorStatus, 500)
	dir := t.TempDir()
	m := NewManager(dir, func(s model.TorStatus) { changes <- s })
	defer m.Stop()
	if s := m.Status(); !s.BinaryFound || !s.BridgesAvailable {
		t.Fatalf("%+v", s)
	}
	wait := func(what string, ok func(model.TorStatus) bool) {
		t.Helper()
		began, end := time.Now(), time.After(100*time.Second)
		for {
			select {
			case s := <-changes:
				t.Log(s.Transport, s.Progress, s.Summary, s.Error, s.Published)
				if ok(s) {
					t.Log("->", what, time.Since(began).Round(100*time.Millisecond))
					return
				}
			case <-end:
				t.Fatal("never happened: " + what)
			}
		}
	}
	start := func(port int, mode string) {
		t.Helper()
		if _, err := m.Start(context.Background(), port, false, "", BridgeConfig{Mode: mode}); err != nil {
			t.Fatal(err)
		}
	}
	// what Tor itself says of it
	is := func(what, want string) {
		t.Helper()
		Inside.tor.mu.Lock()
		defer Inside.tor.mu.Unlock()
		if got, err := Inside.tor.askLocked("GETCONF " + what + "\r\n"); err != nil || got[0] != "250 "+what+"="+want {
			t.Fatal(got, err)
		}
	}
	ready := func(s model.TorStatus) bool { return s.Bootstrapped }
	gone := func(addr string) {
		t.Helper()
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			_ = c.Close()
			t.Fatal("it still listens")
		}
	}

	start(7999, "direct")
	wait("Tor is ready", ready)
	if !m.Alive(7999) || m.Alive(1) {
		t.Fatal("it has to answer")
	}
	socks := m.Status().SocksAddr
	m.Stop()
	is("DisableNetwork", "1")
	gone(socks)
	if m.Alive(7999) {
		t.Fatal("it was stopped")
	}

	for range 12 { // somebody plays with the switch
		start(7999, "direct")
		time.Sleep(20 * time.Millisecond)
		m.Stop()
	}
	is("DisableNetwork", "1")

	_ = os.RemoveAll(filepath.Join(dir, "tor-data")) // everything was erased
	start(7998, "direct")
	wait("Tor is ready again", ready)
	is("DisableNetwork", "0")
	if !m.Alive(7998) {
		t.Fatal("it has to answer")
	}
	wait("its address is out", func(s model.TorStatus) bool { return s.Published })

	Inside.tor.mu.Lock() // the line is lost, as when the system freezes the app
	_ = Inside.tor.conn.Close()
	Inside.tor.mu.Unlock()
	m.Stop()
	is("DisableNetwork", "1")

	start(7998, "snowflake")
	is("UseBridges", "1")
	wait("Tor is ready through a bridge", ready)
	m.Stop()
	start(7998, "direct")
	wait("Tor is ready without it", ready)
	is("UseBridges", "0")
	if runs != 1 {
		t.Fatal("runs", runs)
	}
}

func TestInsideSettings(t *testing.T) {
	args := []string{"-f", "x", "--SocksPort", "127.0.0.1:1 ExtendedErrors", "--ControlPort", "127.0.0.1:2"}
	if got := settings(args, nil); got != `SETCONF DisableNetwork=0 SocksPort="127.0.0.1:1 ExtendedErrors" ControlPort="127.0.0.1:2" UseBridges Bridge ClientTransportPlugin`+"\r\n" {
		t.Fatal(got)
	}
	if got := settings(args, []string{"UseBridges 1", `Bridge a "b\`, "Bridge c\r\nSETCONF d"}); !strings.HasSuffix(got, ` UseBridges="1" Bridge="a \"b\\" Bridge="cSETCONF d" ClientTransportPlugin`+"\r\n") {
		t.Fatal(got)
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
