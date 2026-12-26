package tor

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Embedded is for systems that do not let a program start others, such as iOS: Tor and its transports
// live inside this one.
type Embedded struct {
	// Run starts Tor. The channel closes if it ever ends.
	Run func(args []string) (ended <-chan struct{}, err error)
	// Bridges are the transports there are, and Listen gives where one of them waits for Tor (SOCKS5).
	Bridges []string
	Listen  func(name, stateDir string) (addr string, err error)

	tor resident
}

// Inside is nil where Tor is a program of its own.
var Inside *Embedded

const insideName = "inside" // instead of the path of a program

// How long Tor may take to answer after the system froze the app: it looks at its doors once a minute.
const insidePatience = 100 * time.Second

// resident is the Tor that lives in this program. It starts once and is never told to end, because on its
// way out it frees locks that its own threads still use, and that takes the whole app with it. So
// stopping it means that it leaves the network, and starting it again that it gets new settings.
type resident struct {
	mu     sync.Mutex // for what follows, and to ask one thing at a time
	ended  <-chan struct{}
	left   chan struct{} // closes when the last one that used it has finished
	turn   int
	doors  []string // where its control port may be, the likeliest first
	cookie []byte
	jar    string // the file of the cookie
	conn   net.Conn
	reader *bufio.Reader
}

func over(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func (t *resident) liveLocked() bool { return t.ended != nil && !over(t.ended) }

// tidy gets the folder ready: a new Tor writes a new cookie, and one that is already there never does.
func (t *resident) tidy(jar string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.liveLocked() {
		_ = os.Remove(jar)
	} else if _, err := os.Stat(t.jar); err != nil && len(t.cookie) > 0 {
		_ = os.WriteFile(t.jar, t.cookie, 0o600)
	}
}

// option gives the value of an argument.
func option(args []string, name string) string {
	if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

var quoter = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "", "\n", "")

// settings is the order that gives a Tor that is already there what a new one would read when it starts.
func settings(args, torrc []string) string {
	var b strings.Builder
	set := func(name, value string) { fmt.Fprintf(&b, ` %s="%s"`, name, quoter.Replace(value)) }
	b.WriteString("SETCONF DisableNetwork=0")
	set("SocksPort", option(args, "--SocksPort"))
	set("ControlPort", option(args, "--ControlPort"))
	had := map[string]bool{}
	for _, l := range torrc {
		if name, value, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
			set(name, strings.TrimSpace(value))
			had[name] = true
		}
	}
	for _, name := range []string{"UseBridges", "Bridge", "ClientTransportPlugin"} {
		if !had[name] {
			b.WriteString(" " + name) // as it comes
		}
	}
	return b.String() + "\r\n"
}

func startInside(ctx context.Context, args, torrc []string) (*process, error) {
	t := &Inside.tor
	t.mu.Lock()
	left := t.left
	t.mu.Unlock()
	if left != nil {
		select {
		case <-left: // two at once would undo what the other does
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(30 * time.Second):
			return nil, errors.New("the last Tor has not finished yet")
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	order, door := "", option(args, "--ControlPort")
	if t.liveLocked() {
		order = settings(args, torrc)
		t.doors = append([]string{door}, t.doors[:min(len(t.doors), 3)]...)
	} else {
		ended, err := Inside.Run(append(slices.Clone(args),
			"--__DisableSignalHandlers", "1", // they are ours
			"--DisableDebuggerAttachment", "0"))
		if err != nil {
			return nil, err
		}
		t.dropLocked()
		t.ended, t.doors, t.cookie, t.jar = ended, []string{door}, nil, option(args, "--CookieAuthFile")
	}
	t.turn++
	turn, ended := t.turn, t.ended
	gone, quit := make(chan struct{}), make(chan struct{})
	t.left = gone
	r, w := io.Pipe()
	kill := sync.OnceFunc(func() {
		close(quit)
		_ = w.Close()
	})
	stop := context.AfterFunc(ctx, kill)
	go func() {
		defer close(gone)
		defer stop()
		if order == "" || t.insist(order, insidePatience, quit, ended) == nil {
			t.follow(w, quit, ended)
		}
		kill()
		if err := t.insist(leave, 2*time.Second, nil, ended); err != nil {
			go t.leaveLater(turn, ended)
		}
	}()
	return &process{out: r, kill: kill, wait: func() { <-gone }}, nil
}

const leave = "SETCONF DisableNetwork=1\r\n"

// leaveLater is for a Tor that did not answer when it had to leave the network, unless it is wanted again.
func (t *resident) leaveLater(turn int, ended <-chan struct{}) {
	for end := time.Now().Add(2 * insidePatience); time.Now().Before(end); time.Sleep(3 * time.Second) {
		t.mu.Lock()
		wanted := t.turn == turn && !over(ended)
		var err error
		if wanted {
			_, err = t.askLocked(leave)
		}
		t.mu.Unlock()
		if !wanted || err == nil {
			return
		}
	}
}

var errRefused = errors.New("Tor did not accept it")

// insist asks until there is an answer.
func (t *resident) insist(order string, most time.Duration, quit, ended <-chan struct{}) error {
	for end := time.Now().Add(most); ; {
		t.mu.Lock()
		_, err := t.askLocked(order)
		t.mu.Unlock()
		if err == nil || errors.Is(err, errRefused) || time.Now().After(end) {
			return err
		}
		select {
		case <-quit:
			return errStopped
		case <-ended:
			return errStopped
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// follow tells how the connection to the network goes, as Tor itself writes it, until nobody wants it.
func (t *resident) follow(w io.Writer, quit, ended <-chan struct{}) {
	said, since := "", time.Now()
	for tick := time.NewTicker(400 * time.Millisecond); ; {
		select {
		case <-quit:
			tick.Stop()
			return
		case <-ended:
			tick.Stop()
			return
		case <-tick.C:
		}
		if said == "100" {
			continue
		}
		t.mu.Lock()
		pct, what := t.progressLocked()
		if pct == almost && time.Since(since) > 4*time.Second { // it had no reason to make a way through
			since = time.Now()
			_, _ = t.askLocked("EXTENDCIRCUIT 0\r\n")
		}
		t.mu.Unlock()
		if now := strconv.Itoa(pct); pct > 0 && now != said {
			said = now
			fmt.Fprintf(w, "Bootstrapped %d%% (inside): %s\n", pct, what)
		}
	}
}

const almost = 90

var (
	phaseRe = regexp.MustCompile(`PROGRESS=(\d+).*SUMMARY="([^"]*)"`)
	builtRe = regexp.MustCompile(`(?m)^(?:250[-+]circuit-status=)?\d+ BUILT `)
)

// progressLocked looks further than Tor's own count: once it reaches the end, it stays there even if Tor leaves
// the network and comes back. What counts then is whether there is a way through it.
func (t *resident) progressLocked() (pct int, what string) {
	lines, err := t.askLocked("GETINFO status/bootstrap-phase circuit-status orconn-status\r\n")
	if err != nil {
		return 0, ""
	}
	for _, l := range lines {
		if m := phaseRe.FindStringSubmatch(l); m != nil {
			pct, _ = strconv.Atoi(m[1])
			what = m[2]
			break
		}
	}
	if pct < 100 {
		return min(pct, almost-1), what
	}
	near := false
	for _, l := range lines {
		if builtRe.MatchString(l) && !strings.Contains(l, "ONEHOP_TUNNEL") {
			return 100, "Done"
		}
		near = near || strings.HasSuffix(l, " CONNECTED")
	}
	if near {
		return almost, "Establishing a Tor circuit"
	}
	return 10, "Connecting to the Tor network"
}

func (t *resident) dropLocked() {
	if t.conn != nil {
		_ = t.conn.Close()
	}
	t.conn, t.reader = nil, nil
}

// askLocked talks to Tor, and knocks again at its doors if the line was lost.
func (t *resident) askLocked(order string) ([]string, error) {
	if !t.liveLocked() {
		return nil, errStopped
	}
	if t.conn == nil {
		if err := t.connectLocked(); err != nil {
			return nil, err
		}
	}
	lines, err := askControl(t.conn, t.reader, order, 4*time.Second)
	if err != nil {
		t.dropLocked()
		return nil, err
	}
	if !isControlOK(lines) {
		return lines, fmt.Errorf("%w: %s", errRefused, lines[len(lines)-1])
	}
	return lines, nil
}

func (t *resident) connectLocked() error {
	if len(t.cookie) == 0 {
		raw, err := os.ReadFile(t.jar)
		if err != nil {
			return err
		}
		if len(raw) != 32 {
			return errors.New("the cookie is not ready")
		}
		t.cookie = raw
	}
	var last error
	for i, door := range t.doors {
		conn, err := net.DialTimeout("tcp", door, time.Second)
		if err != nil {
			last = err
			continue
		}
		reader := bufio.NewReader(conn)
		lines, err := askControl(conn, reader, "AUTHENTICATE "+hex.EncodeToString(t.cookie)+"\r\n", 3*time.Second)
		if err != nil || !isControlOK(lines) {
			_ = conn.Close()
			last = errors.New("the control port did not open")
			continue
		}
		t.conn, t.reader = conn, reader
		if i > 0 {
			t.doors = append([]string{door}, slices.Delete(slices.Clone(t.doors), i, i+1)...)
		}
		return nil
	}
	return last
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
