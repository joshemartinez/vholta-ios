//go:build ios || ptinside

// Package pt keeps the ways to reach Tor from networks that block it, for systems where they cannot be
// programs of their own. Only Snowflake and WebTunnel are here: the obfs4 and meek of the Tor Project
// come with parts under the GPL, which would then cover the whole app.
package pt

import (
	"io"
	"net"
	"sync"

	"gitlab.torproject.org/tpo/anti-censorship/pluggable-transports/lyrebird/common/socks5"
	"gitlab.torproject.org/tpo/anti-censorship/pluggable-transports/lyrebird/transports/base"
	"gitlab.torproject.org/tpo/anti-censorship/pluggable-transports/lyrebird/transports/snowflake"
	"gitlab.torproject.org/tpo/anti-censorship/pluggable-transports/lyrebird/transports/webtunnel"
	"golang.org/x/net/proxy"
)

var all = map[string]base.Transport{"snowflake": new(snowflake.Transport), "webtunnel": webtunnel.Transport}

// Names are the transports there are.
var Names = []string{"snowflake", "webtunnel"}

var (
	mu    sync.Mutex
	doors = map[string]net.Listener{}
)

// Listen gives where a transport waits for Tor. It opens only once.
func Listen(name, stateDir string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if ln := doors[name]; ln != nil {
		if c, err := net.Dial("tcp", ln.Addr().String()); err == nil { // the system closes them while we sleep
			_ = c.Close()
			return ln.Addr().String(), nil
		}
		_ = ln.Close()
	}
	t := all[name]
	if t == nil {
		return "", net.UnknownNetworkError(name)
	}
	f, err := t.ClientFactory(stateDir)
	if err != nil {
		return "", err
	}
	f.OnEvent(func(base.TransportEvent) {})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	doors[name] = ln
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(f, c)
		}
	}()
	return ln.Addr().String(), nil
}

func serve(f base.ClientFactory, c net.Conn) {
	defer c.Close()
	ask, err := socks5.Handshake(c)
	if err != nil {
		return
	}
	args, err := f.ParseArgs(&ask.Args)
	if err != nil {
		_ = ask.Reply(socks5.ReplyGeneralFailure)
		return
	}
	far, err := f.Dial("tcp", ask.Target, proxy.Direct.Dial, args)
	if err != nil {
		_ = ask.Reply(socks5.ErrorToReplyCode(err))
		return
	}
	defer far.Close()
	if ask.Reply(socks5.ReplySucceeded) != nil {
		return
	}
	go func() {
		_, _ = io.Copy(far, c)
		_ = far.Close()
		_ = c.Close()
	}()
	_, _ = io.Copy(c, far)
}
