package netx

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	upnpLease     = 2 * time.Hour
	reprobeEvery  = 25 * time.Minute
	probeDeadline = 12 * time.Second
)

// Status tells how this computer is seen from the internet.
type Status struct {
	Enabled      bool   `json:"enabled"`
	Probing      bool   `json:"probing"`
	LocalPort    int    `json:"localPort"`
	PublicIP     string `json:"publicIp,omitempty"`
	PublicPort   int    `json:"publicPort,omitempty"`
	UPnP         bool   `json:"upnp"`
	UPnPExternal string `json:"upnpExternalIp,omitempty"`
	CGNAT        bool   `json:"cgnat"`
	Manual       bool   `json:"manual"`
	Addr         string `json:"addr,omitempty"` // where others can call us, if they can
	Error        string `json:"error,omitempty"`
}

// Reach keeps this computer reachable from the internet without Tor: it opens the port on the
// router by UPnP and finds out the public address. It only runs for those who chose it.
type Reach struct {
	servers  func() []string
	onStatus func(Status)

	mu       sync.Mutex
	cancel   context.CancelFunc
	mapping  *upnpMapping
	status   Status
	cfgKey   string
	probeGen int
}

func NewReach(servers func() []string, onStatus func(Status)) *Reach {
	return &Reach{servers: servers, onStatus: onStatus}
}

func (r *Reach) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

func (r *Reach) emitLocked() {
	snap := r.status
	if cb := r.onStatus; cb != nil {
		go cb(snap)
	}
}

// Configure (re)starts reachability probing. It is a no-op when nothing changed unless force is set.
func (r *Reach) Configure(parent context.Context, enabled bool, localPort int, manualAddr string, force bool) {
	key := fmt.Sprintf("%v|%d|%s", enabled, localPort, strings.TrimSpace(manualAddr))
	r.mu.Lock()
	if key == r.cfgKey && !force {
		r.mu.Unlock()
		return
	}
	r.cfgKey = key
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	old := r.mapping
	r.mapping = nil
	r.mu.Unlock()

	if old != nil && (!enabled || old.internalPort != localPort) {
		releaseMapping(old)
	} else if old != nil {
		// Keep using the same mapping; the probe loop will refresh it.
		r.mu.Lock()
		r.mapping = old
		r.mu.Unlock()
	}

	if !enabled || localPort <= 0 {
		r.mu.Lock()
		r.status = Status{LocalPort: localPort}
		r.emitLocked()
		r.mu.Unlock()
		return
	}

	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()
	go r.loop(ctx, localPort, strings.TrimSpace(manualAddr))
}

// Refresh forces an immediate re-probe with the current configuration.
func (r *Reach) Refresh(parent context.Context) {
	r.mu.Lock()
	key := r.cfgKey
	r.mu.Unlock()
	parts := strings.SplitN(key, "|", 3)
	if len(parts) != 3 {
		return
	}
	port, _ := strconv.Atoi(parts[1])
	r.Configure(parent, parts[0] == "true", port, parts[2], true)
}

// Stop cancels probing and removes the router port mapping.
func (r *Reach) Stop() {
	r.mu.Lock()
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	m := r.mapping
	r.mapping = nil
	r.cfgKey = ""
	r.mu.Unlock()
	if m != nil {
		releaseMapping(m)
	}
}

func releaseMapping(m *upnpMapping) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = m.gw.deletePortMapping(ctx, m.externalPort)
}

func (r *Reach) loop(ctx context.Context, localPort int, manual string) {
	for {
		r.probe(ctx, localPort, manual)
		select {
		case <-ctx.Done():
			return
		case <-time.After(reprobeEvery):
		}
	}
}

func (r *Reach) probe(ctx context.Context, localPort int, manual string) {
	r.mu.Lock()
	r.probeGen++
	gen := r.probeGen
	r.status.Enabled = true
	r.status.Probing = true
	r.status.LocalPort = localPort
	r.emitLocked()
	r.mu.Unlock()

	pctx, cancel := context.WithTimeout(ctx, probeDeadline)
	defer cancel()

	next := Status{Enabled: true, LocalPort: localPort}

	// 1. UPnP port mapping (also yields the router's WAN IP).
	var errs []string
	mapping, wanIP, err := mapPort(pctx, localPort, upnpLease)
	if err != nil {
		errs = append(errs, err.Error())
	}
	if wanIP != nil {
		next.UPnPExternal = wanIP.String()
	}

	// 2. STUN public IP (what the internet actually sees).
	stunIP, stunErr := DiscoverPublicIP(pctx, r.servers())
	if stunIP != nil {
		next.PublicIP = stunIP.String()
	} else if wanIP != nil && IsPublicIPv4(wanIP) {
		next.PublicIP = wanIP.String()
	}
	if stunErr != nil && stunIP == nil {
		errs = append(errs, "STUN: "+stunErr.Error())
	}

	// 3. Router WAN address that is private / CGNAT, or different from the STUN address => double NAT.
	if wanIP != nil && (!IsPublicIPv4(wanIP) || (stunIP != nil && !wanIP.Equal(stunIP))) {
		next.CGNAT = true
	}

	if mapping != nil {
		next.UPnP = true
		next.PublicPort = mapping.externalPort
	}

	// 4. Decide which address others can call.
	switch {
	case manual != "":
		host, port := splitManual(manual, localPort)
		if host != "" {
			next.Manual = true
			next.PublicPort = port
			next.Addr = net.JoinHostPort(host, strconv.Itoa(port))
		}
	case next.UPnP && !next.CGNAT && next.PublicIP != "":
		next.Addr = net.JoinHostPort(next.PublicIP, strconv.Itoa(next.PublicPort))
	}

	if next.Addr == "" && len(errs) > 0 {
		next.Error = strings.Join(errs, "; ")
	}
	if next.CGNAT && !next.Manual {
		next.Error = "cgnat"
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if gen != r.probeGen || ctx.Err() != nil {
		if mapping != nil && (r.mapping == nil || r.mapping.externalPort != mapping.externalPort) {
			go releaseMapping(mapping)
		}
		return
	}
	if r.mapping != nil && mapping != nil && r.mapping.externalPort != mapping.externalPort {
		go releaseMapping(r.mapping)
	}
	if mapping != nil {
		r.mapping = mapping
	}
	r.status = next
	r.emitLocked()
}

// splitManual parses "host", "host:port", "[v6]:port" or a full URL into host and port.
func splitManual(raw string, defPort int) (string, int) {
	s := strings.TrimSpace(raw)
	for _, p := range []string{"wss://", "ws://", "https://", "http://"} {
		s = strings.TrimPrefix(s, p)
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return "", defPort
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n <= 65535 {
			return h, n
		}
		return h, defPort
	}
	return strings.Trim(s, "[]"), defPort
}
