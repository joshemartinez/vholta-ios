package netx

import (
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestSniffListenerServesTLSAndPlainOnSamePort(t *testing.T) {
	cert, fp, err := LoadOrCreateCert(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := NewSniffListener(inner, ServerTLSConfig(cert))
	up := websocket.Upgrader{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_, msg, _ := c.ReadMessage()
		_ = c.WriteMessage(websocket.TextMessage, msg)
	})}
	go srv.Serve(ln)
	defer srv.Close()
	addr := ln.Addr().String()

	echo := func(t *testing.T, d websocket.Dialer, u string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, _, err := d.DialContext(ctx, u, nil)
		if err != nil {
			t.Fatalf("dial %s: %v", u, err)
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, []byte("hola"))
		_, got, err := c.ReadMessage()
		if err != nil || string(got) != "hola" {
			t.Fatalf("echo via %s: %q %v", u, got, err)
		}
	}

	echo(t, websocket.Dialer{}, "ws://"+addr+"/mesh")

	pinned := "wss://" + addr + "/mesh?fp=" + fp
	echo(t, websocket.Dialer{TLSClientConfig: ClientTLSConfigFor(pinned)}, pinned)

	bad := "wss://" + addr + "/mesh?fp=" + strings.Repeat("0", 64)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if c, _, err := (&websocket.Dialer{TLSClientConfig: ClientTLSConfigFor(bad)}).DialContext(ctx, bad, nil); err == nil {
		c.Close()
		t.Fatal("expected fingerprint mismatch to be rejected")
	}
}

func TestCertIsPersistent(t *testing.T) {
	dir := t.TempDir()
	_, fp1, err := LoadOrCreateCert(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, fp2, err := LoadOrCreateCert(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fp1 != fp2 || len(fp1) != 64 {
		t.Fatalf("fingerprint should be stable: %s vs %s", fp1, fp2)
	}
}

func TestParseStunXorMappedAddress(t *testing.T) {
	tx := []byte("0123456789ab")
	msg := make([]byte, 32)
	binary.BigEndian.PutUint16(msg[0:2], 0x0101)
	binary.BigEndian.PutUint16(msg[2:4], 12)
	binary.BigEndian.PutUint32(msg[4:8], stunMagicCookie)
	copy(msg[8:20], tx)
	binary.BigEndian.PutUint16(msg[20:22], 0x0020)
	binary.BigEndian.PutUint16(msg[22:24], 8)
	msg[25] = 0x01
	binary.BigEndian.PutUint16(msg[26:28], 7742^0x2112)
	binary.BigEndian.PutUint32(msg[28:32], binary.BigEndian.Uint32(net.IPv4(203, 0, 113, 9).To4())^stunMagicCookie)
	ip := parseStunResponse(msg, tx)
	if ip == nil || ip.String() != "203.0.113.9" {
		t.Fatalf("got %v", ip)
	}
}

func TestIsPublicIPv4(t *testing.T) {
	cases := map[string]bool{
		"8.8.8.8": true, "192.168.1.4": false, "10.1.2.3": false,
		"100.72.1.1": false, "100.128.0.1": true, "127.0.0.1": false,
	}
	for s, want := range cases {
		if got := IsPublicIPv4(net.ParseIP(s)); got != want {
			t.Errorf("%s: got %v want %v", s, got, want)
		}
	}
}

func TestSplitManual(t *testing.T) {
	cases := []struct {
		in   string
		host string
		port int
	}{
		{"example.org", "example.org", 7742},
		{"example.org:9000", "example.org", 9000},
		{"wss://1.2.3.4:443/mesh", "1.2.3.4", 443},
		{"[2001:db8::1]:8080", "2001:db8::1", 8080},
	}
	for _, c := range cases {
		h, p := splitManual(c.in, 7742)
		if h != c.host || p != c.port {
			t.Errorf("%s => %s:%d", c.in, h, p)
		}
	}
}
