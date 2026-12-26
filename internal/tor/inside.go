package tor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Embedded is for systems that do not let a program start others, such as iOS: Tor and its transports
// live inside this one.
type Embedded struct {
	// Run starts Tor. It ends when the door is closed, and then so does the channel. There can only be one
	// at a time.
	Run func(args []string) (door net.Conn, ended <-chan struct{}, err error)
	// Bridges are the transports there are, and Listen gives where one of them waits for Tor (SOCKS5).
	Bridges []string
	Listen  func(name, stateDir string) (addr string, err error)
}

// Inside is nil where Tor is a program of its own.
var Inside *Embedded

const insideName = "inside" // instead of the path of a program

var insideBusy = make(chan struct{}, 1)

func startInside(ctx context.Context, dir string, args []string) (*process, error) {
	select {
	case insideBusy <- struct{}{}: // two at once would break each other
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(30 * time.Second):
		return nil, errors.New("the last Tor has not finished yet")
	}
	path := filepath.Join(dir, "notices.log")
	_ = os.Remove(path)
	door, ended, err := Inside.Run(append(args,
		"--__DisableSignalHandlers", "1", // they are ours
		"--DisableDebuggerAttachment", "0",
		"--Log", "notice file "+path))
	if err != nil {
		<-insideBusy
		return nil, err
	}
	kill := sync.OnceFunc(func() {
		_, _ = door.Write([]byte("SIGNAL HALT\r\n"))
		_ = door.Close()
	})
	stop := context.AfterFunc(ctx, kill)
	go func() { _, _ = io.Copy(io.Discard, door) }()
	gone := make(chan struct{})
	go func() {
		<-ended
		stop()
		kill()
		<-insideBusy
		close(gone)
	}()
	r, w := io.Pipe()
	go follow(path, w, gone)
	return &process{out: r, kill: kill, wait: func() { <-gone }}, nil
}

// follow passes on what is written in a file until the one that writes it has gone.
func follow(path string, w *io.PipeWriter, gone <-chan struct{}) {
	defer w.Close()
	var f *os.File
	for last := false; ; {
		if f == nil {
			f, _ = os.Open(path)
		}
		if f != nil {
			if _, err := io.Copy(w, f); err != nil {
				break
			}
		}
		if last {
			break
		}
		select {
		case <-gone:
			last = true // and one more look
		case <-time.After(250 * time.Millisecond):
		}
	}
	if f != nil {
		_ = f.Close()
	}
	_ = os.Remove(path)
}

func bridgeName(line string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	return name
}

// insideBridges are the lines of a transport that can be used here. A bridge without a transport is just
// an address, which Tor understands by itself.
func insideBridges(transport string, custom []string) (out []string) {
	lines := custom
	if transport != TransportCustom {
		lines = loadPTConfig("").Bridges[bridgeKeyFor(transport)]
	}
	for _, l := range lines {
		name := bridgeName(l)
		if name == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(name); err == nil || slices.Contains(Inside.Bridges, name) {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return out
}

func insideLines(transport string, custom []string) []string {
	out := []string{"UseBridges 1"}
	had := map[string]bool{}
	for _, l := range insideBridges(transport, custom) {
		out = append(out, "Bridge "+l)
		name := bridgeName(l)
		if had[name] || !slices.Contains(Inside.Bridges, name) {
			continue
		}
		had[name] = true
		if addr, err := Inside.Listen(name, ""); err == nil {
			out = append(out, fmt.Sprintf("ClientTransportPlugin %s socks5 %s", name, addr))
		}
	}
	return out
}
