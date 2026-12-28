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
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"acr/internal/model"
	"acr/internal/winutil"

	"golang.org/x/net/proxy"
)

var bootstrapRe = regexp.MustCompile(`Bootstrapped\s+(\d+)%\s*\(([^)]+)\):\s*(.*)`)

// Manager supervises a portable Tor daemon (Zero CGO), publishes an Onion Service v3
// over ControlPort, and provides a SOCKS5 ContextDialer for outbound .onion connections.
type Manager struct {
	dataDir  string
	onStatus func(model.TorStatus)
	loadKey  func() string // where the onion key is kept, instead of a plain file
	saveKey  func(string)

	mu           sync.Mutex
	disabled     bool
	cmd          *process
	ctrlConn     net.Conn
	ctrlReader   *bufio.Reader
	cancel       context.CancelFunc
	targetPort   int
	persistOnion bool
	serviceID    string
	status       model.TorStatus

	// Bridge / pluggable-transport state for the current Start() session.
	parent       context.Context
	bin          string
	ptDir        string
	bridges      BridgeConfig
	plan         []string
	planIdx      int
	attemptStart time.Time
	lastProgress time.Time
	session      int           // changes every time somebody stops Tor on purpose
	launching    sync.Mutex    // one program at a time gets to start
	crashes      int           // in a row
	exited       chan struct{} // closed when the current process is gone
}

func NewManager(dataDir string, onStatus func(model.TorStatus)) *Manager {
	bin := FindTorBinary("")
	return &Manager{
		dataDir:  dataDir,
		onStatus: onStatus,
		status: model.TorStatus{
			Summary:          "Stopped",
			BinaryPath:       bin,
			BinaryFound:      bin != "",
			BridgesAvailable: FindPTDir(bin) != "",
		},
	}
}

// Program is where tor is on systems that decide it for us, such as Android.
var Program string

// process is the Tor that runs now: another program or, where the system allows none, a part of this one.
type process struct {
	out  io.Reader // what it tells, until it ends
	kill func()
	wait func()
}

func (m *Manager) startProgram(ctx context.Context, bin, dir string, args []string) (*process, error) {
	cmd := exec.CommandContext(ctx, bin, append(args,
		"--__OwningControllerProcess", strconv.Itoa(os.Getpid()), // it goes away with us, even after a crash
		"--Log", "notice stdout")...)
	// Pluggable transports are referenced relative to the tor directory.
	cmd.Dir = dir
	if runtime.GOOS == "linux" { // the bundle of the Tor Project brings its own libraries
		if own, _ := filepath.Glob(filepath.Join(dir, "libevent*")); len(own) > 0 {
			cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+dir)
		}
	}
	winutil.HideProcessWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &process{out: stdout, kill: func() { _ = cmd.Process.Kill() }, wait: func() { _ = cmd.Wait() }}, nil
}

// FindTorBinary locates a standalone tor executable (custom -> portable/tor -> PATH -> Tor Browser).
func FindTorBinary(customPath string) string {
	if Inside != nil {
		return insideName
	}
	if Program != "" {
		return Program
	}
	candidates := []string{}
	if s := strings.TrimSpace(customPath); s != "" {
		candidates = append(candidates, s)
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "tor", "tor.exe"),
			filepath.Join(exeDir, "tor", "tor"),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(wd, "portable", "tor", "tor.exe"),
			filepath.Join(wd, "tor", "tor.exe"),
			filepath.Join(wd, "tor", "tor"),
		)
	}
	if p, err := exec.LookPath("tor"); err == nil {
		candidates = append(candidates, p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, "Desktop", "Tor Browser", "Browser", "TorBrowser", "Tor", "tor.exe"),
			filepath.Join(home, "AppData", "Local", "Tor Browser", "Browser", "TorBrowser", "Tor", "tor.exe"),
		)
	}
	candidates = append(candidates,
		`C:\Program Files\Tor\tor.exe`,
		`C:\ProgramData\chocolatey\bin\tor.exe`,
	)
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

func (m *Manager) Status() model.TorStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// SetDisabled turns the entire Tor subsystem off (immediately stopping tor.exe and blocking SOCKS5 dialing) or back on.
func (m *Manager) SetDisabled(disabled bool) model.TorStatus {
	if disabled {
		m.mu.Lock()
		m.disabled = true
		m.status.Disabled = true
		m.mu.Unlock()
		m.Stop()
		m.mu.Lock()
		m.status.Disabled = true
		m.status.Summary = "Disabled"
		m.status.Error = ""
		snap := m.status
		m.emitLocked()
		m.mu.Unlock()
		return snap
	}
	m.mu.Lock()
	m.disabled = false
	m.status.Disabled = false
	if !m.status.Running {
		m.status.Summary = "Stopped"
	}
	snap := m.status
	m.emitLocked()
	m.mu.Unlock()
	return snap
}

func (m *Manager) IsDisabled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.disabled
}

func (m *Manager) emitLocked() {
	snap := m.status
	cb := m.onStatus
	if cb != nil {
		go cb(snap)
	}
}

// Start boots the portable Tor process and publishes an Onion Service v3 forwarding to targetPort.
// In "auto" bridge mode it first tries a direct connection and automatically falls back to
// censorship-resistant pluggable transports (snowflake, obfs4, meek, conjure, custom bridges)
// whenever bootstrap stalls, remembering the transport that worked for the next launch.
func (m *Manager) Start(parent context.Context, targetPort int, persistOnion bool, customBinary string, bridges BridgeConfig) (model.TorStatus, error) {
	m.mu.Lock()
	if m.disabled {
		snap := m.status
		m.mu.Unlock()
		return snap, errors.New("Tor is disabled in Settings")
	}
	if m.status.Running && m.targetPort == targetPort {
		snap := m.status
		m.mu.Unlock()
		return snap, nil
	}
	m.mu.Unlock()

	session := m.stop()

	bin := FindTorBinary(customBinary)
	if bin == "" {
		err := errors.New("tor.exe not found (place tor.exe in ./tor/tor.exe or install Tor Browser)")
		m.mu.Lock()
		m.status = model.TorStatus{
			Running:     false,
			Summary:     "Tor binary not found",
			BinaryFound: false,
			Error:       err.Error(),
		}
		snap := m.status
		m.emitLocked()
		m.mu.Unlock()
		return snap, err
	}

	ptDir := FindPTDir(bin)
	bridges.Mode = NormalizeBridgeMode(bridges.Mode)
	plan := buildPlan(bridges, ptDir, m.loadPreferredTransport())
	if len(plan) == 0 {
		err := fmt.Errorf("transport %q unavailable: pluggable transports or bridge lines missing in %s", bridges.Mode, filepath.Join(filepath.Dir(bin), "pluggable_transports"))
		m.mu.Lock()
		m.status = model.TorStatus{
			Summary:          "Bridge transport unavailable",
			BinaryPath:       bin,
			BinaryFound:      true,
			BridgesAvailable: ptDir != "",
			Error:            err.Error(),
		}
		snap := m.status
		m.emitLocked()
		m.mu.Unlock()
		return snap, err
	}

	m.mu.Lock()
	if !m.wantedLocked(session) {
		snap := m.status
		m.mu.Unlock()
		return snap, errStopped
	}
	m.parent = parent
	m.bin = bin
	m.ptDir = ptDir
	m.bridges = bridges
	m.plan = plan
	m.targetPort = targetPort
	m.persistOnion = persistOnion
	m.mu.Unlock()

	return m.launch(0, session)
}

// Restart relaunches Tor with new bridge settings if it is currently running.
func (m *Manager) Restart(parent context.Context, customBinary string, bridges BridgeConfig) (model.TorStatus, error) {
	m.mu.Lock()
	running := m.status.Running
	port := m.targetPort
	persist := m.persistOnion
	m.mu.Unlock()
	if !running {
		return m.Status(), nil
	}
	m.Stop()
	return m.Start(parent, port, persist, customBinary, bridges)
}

var errStopped = errors.New("Tor was stopped while it was starting")

// wantedLocked tells whether nobody has stopped Tor since that session began.
func (m *Manager) wantedLocked(session int) bool {
	return m.session == session && !m.disabled && m.cmd == nil
}

// launch starts tor.exe using plan[idx] as its network transport. Starting takes a moment, and somebody may
// turn Tor off meanwhile: then the new program does not stay.
func (m *Manager) launch(idx, session int) (model.TorStatus, error) {
	m.launching.Lock()
	defer m.launching.Unlock()
	m.mu.Lock()
	if !m.wantedLocked(session) {
		snap := m.status
		m.mu.Unlock()
		return snap, errStopped
	}
	parent := m.parent
	bin := m.bin
	ptDir := m.ptDir
	bridges := m.bridges
	plan := append([]string(nil), m.plan...)
	targetPort := m.targetPort
	persistOnion := m.persistOnion
	m.mu.Unlock()

	if parent == nil {
		parent = context.Background()
	}
	if idx < 0 || idx >= len(plan) {
		return m.Status(), errors.New("no Tor transport left to try")
	}
	transport := plan[idx]

	socksPort, err := pickFreePort()
	if err != nil {
		return m.Status(), err
	}
	ctrlPort, err := pickFreePort()
	if err != nil {
		return m.Status(), err
	}

	torDataDir := filepath.Join(m.dataDir, "tor-data")
	if err := os.MkdirAll(torDataDir, 0o700); err != nil {
		return m.Status(), err
	}
	cookiePath := filepath.Join(torDataDir, "control_auth_cookie")
	if Inside != nil {
		Inside.tor.tidy(cookiePath)
	} else {
		_ = os.Remove(cookiePath)
	}

	torBinDir := filepath.Dir(bin)
	torrcPath := filepath.Join(torDataDir, "torrc-vholta")
	torrc := torrcLinesFor(transport, torBinDir, ptDir, bridges.Custom)
	if err := os.WriteFile(torrcPath, []byte(strings.Join(torrc, "\n")+"\n"), 0o600); err != nil {
		return m.Status(), err
	}

	ctx, cancel := context.WithCancel(parent)
	socksAddr := fmt.Sprintf("127.0.0.1:%d", socksPort)
	ctrlAddr := fmt.Sprintf("127.0.0.1:%d", ctrlPort)

	args := []string{
		"-f", torrcPath,
		"--DataDirectory", torDataDir,
		"--SocksPort", socksAddr + " ExtendedErrors",
		"--ControlPort", ctrlAddr,
		"--CookieAuthentication", "1",
		"--CookieAuthFile", cookiePath,
		"--AvoidDiskWrites", "1",
	}
	var cmd *process
	if Inside != nil {
		cmd, err = startInside(ctx, args, torrc)
	} else {
		cmd, err = m.startProgram(ctx, bin, torBinDir, args)
	}
	if err != nil {
		cancel()
		m.mu.Lock()
		m.status = model.TorStatus{
			Running:          false,
			Summary:          "Failed to start Tor",
			BinaryPath:       bin,
			BinaryFound:      true,
			BridgesAvailable: ptDir != "",
			Transport:        transport,
			Error:            err.Error(),
		}
		snap := m.status
		m.emitLocked()
		m.mu.Unlock()
		return snap, err
	}

	now := time.Now()
	exited := make(chan struct{})
	m.mu.Lock()
	if !m.wantedLocked(session) {
		snap := m.status
		m.mu.Unlock()
		cancel()
		cmd.kill()
		cmd.wait() // the folder is free for the next one
		return snap, errStopped
	}
	m.exited = exited
	m.cmd = cmd
	m.cancel = cancel
	m.planIdx = idx
	m.serviceID = ""
	m.attemptStart = now
	m.lastProgress = now
	summary := "Starting Tor daemon..."
	if transport != TransportDirect {
		summary = fmt.Sprintf("Starting Tor via %s bridges...", transport)
	}
	m.status = model.TorStatus{
		Running:          true,
		Bootstrapped:     false,
		Progress:         5,
		Summary:          summary,
		SocksAddr:        socksAddr,
		BinaryPath:       bin,
		BinaryFound:      true,
		BridgesAvailable: ptDir != "",
		BridgeMode:       bridges.Mode,
		Transport:        transport,
		Attempt:          idx + 1,
		Attempts:         len(plan),
	}
	snap := m.status
	m.emitLocked()
	m.mu.Unlock()

	// Monitor Tor stdout bootstrap progress and process exit.
	go func() {
		scanner := bufio.NewScanner(cmd.out)
		for scanner.Scan() {
			line := scanner.Text()
			if matches := bootstrapRe.FindStringSubmatch(line); len(matches) == 4 {
				pct, _ := strconv.Atoi(matches[1])
				summary := strings.TrimSpace(matches[3])
				m.mu.Lock()
				if m.cmd == cmd {
					if pct > m.status.Progress {
						m.lastProgress = time.Now()
					}
					m.status.Progress = pct
					m.status.Summary = summary
					if pct >= 100 && !m.status.Bootstrapped {
						m.status.Bootstrapped = true
						m.status.Error = ""
						m.savePreferredTransport(transport)
					}
					m.emitLocked()
				}
				m.mu.Unlock()
			}
		}
		cmd.wait()
		close(exited)
		m.mu.Lock()
		if m.cmd == cmd {
			go m.revive(session, idx, time.Since(now))
			m.cmd = nil
			m.status.Running = false
			m.status.Bootstrapped = false
			m.status.Progress = 0
			m.status.Summary = "Stopped"
			m.status.OnionAddr = ""
			m.status.Published = false
			m.status.OnionWebURL = ""
			m.status.OnionWSURL = ""
			m.status.OnionMeshURL = ""
			m.status.SocksAddr = ""
			m.emitLocked()
		}
		m.mu.Unlock()
	}()

	// Connect ControlPort and publish Onion Service v3 asynchronously so UI returns immediately.
	go m.setupControlAndOnion(ctx, cmd, ctrlAddr, cookiePath, targetPort, persistOnion)
	// Fall back to the next transport if bootstrap stalls (auto mode only).
	go m.bootstrapWatchdog(ctx, cmd, transport, idx, len(plan), session)

	return snap, nil
}

// revive starts Tor again after it closed by itself, for example because the Tor of a copy of the app
// that has just closed was still using the folder.
func (m *Manager) revive(session, idx int, lived time.Duration) {
	m.mu.Lock()
	if lived > 5*time.Minute {
		m.crashes = 0
	}
	wait := min(2*time.Second<<min(m.crashes, 5), time.Minute)
	m.crashes++
	m.mu.Unlock()
	time.Sleep(wait)
	_, _ = m.launch(idx, session)
}

// bootstrapWatchdog moves on to the next transport when the current one stops making progress.
func (m *Manager) bootstrapWatchdog(ctx context.Context, cmd *process, transport string, idx, total, session int) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	last := time.Now().Round(0) // the clock of the wall, which goes on while the system has us frozen
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		m.mu.Lock()
		if m.cmd != cmd {
			m.mu.Unlock()
			return
		}
		now := time.Now().Round(0)
		if now.Sub(last) > 9*time.Second {
			m.againLocked()
		}
		last = now
		if m.status.Bootstrapped {
			check := Inside != nil && !m.status.Published && m.targetPort > 0
			m.mu.Unlock()
			if check {
				m.checkPublication(ctx, cmd)
			}
			return
		}
		stalled := time.Since(m.lastProgress) > stallTimeout(transport)
		tooLong := time.Since(m.attemptStart) > maxAttemptDuration(transport)
		if !stalled && !tooLong {
			m.mu.Unlock()
			continue
		}
		if idx+1 >= total {
			// Nothing left to try: keep Tor retrying on its own and tell the user.
			if m.status.Error == "" {
				if total > 1 {
					m.status.Error = "Tor could not connect with any built-in transport. Paste fresh bridges (bridges.torproject.org) in Settings."
				} else {
					m.status.Error = fmt.Sprintf("Tor is not making progress via %s. Try another bridge mode.", transport)
				}
				m.emitLocked()
			}
			m.mu.Unlock()
			return
		}
		m.mu.Unlock()

		m.teardown(cmd)
		_, _ = m.launch(idx+1, session)
		return
	}
}

// The embedded Tor can lose its descriptor event during a network transition.
// A bridge may also take longer to publish than to bootstrap. Keep checking
// the current service with a bounded backoff, even if it is still being added.
func (m *Manager) checkPublication(ctx context.Context, cmd *process) {
	for delay := 10 * time.Second; ; delay = min(2*delay, time.Minute) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		m.mu.Lock()
		st := m.status
		current := m.cmd == cmd && !st.Published
		m.mu.Unlock()
		if !current {
			return
		}
		if st.OnionAddr != "" && m.checkOnion(ctx, cmd, st) {
			return
		}
	}
}

// againLocked gives Tor its time again: while the system had us frozen, it could not make progress either.
func (m *Manager) againLocked() {
	if m.status.Running && !m.status.Bootstrapped {
		m.attemptStart = time.Now()
		m.lastProgress = m.attemptStart
	}
}

// Resume checks the local daemon. A slow rendezvous is not a reason to tear
// down working connections. On iOS also check the onion route to recover a
// missed publication event, without treating it as a test of the daemon.
func (m *Manager) Resume(ctx context.Context, targetPort int) bool {
	m.mu.Lock()
	m.againLocked()
	cmd, st := m.cmd, m.status
	m.mu.Unlock()
	if !m.Alive(targetPort) {
		return false
	}
	if Inside != nil && st.Bootstrapped && st.OnionAddr != "" && !m.checkOnion(ctx, cmd, st) {
		return ctx.Err() != nil || m.Alive(targetPort)
	}
	return true
}

// Woke checks the route through Tor after a suspension or network change.
// Use our own service so the check needs neither an online friend nor a third party.
func (m *Manager) Woke(ctx context.Context, targetPort int) bool {
	m.mu.Lock()
	m.againLocked()
	cmd := m.cmd
	st := m.status
	m.mu.Unlock()
	// A missed HS_DESC event can leave Published false even when the service is reachable.
	if !st.Bootstrapped {
		return m.Alive(targetPort)
	}
	if st.OnionAddr == "" {
		return false
	}
	if _, ok := m.activate(targetPort); !ok {
		return false
	}
	return m.checkOnion(ctx, cmd, st)
}

func (m *Manager) checkOnion(ctx context.Context, cmd *process, st model.TorStatus) bool {
	addr := net.JoinHostPort(st.OnionAddr, "80")
	for attemptNo := range 2 {
		attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
		conn, err := dialSOCKS(attempt, st.SocksAddr, "tcp", addr)
		cancel()
		if err == nil {
			_ = conn.Close()
			m.mu.Lock()
			if m.cmd == cmd && m.status.OnionAddr == st.OnionAddr && !m.status.Published {
				m.status.Published = true
				m.emitLocked()
			}
			m.mu.Unlock()
			return true
		}
		m.mu.Lock()
		changed := m.cmd != cmd || m.status.OnionAddr != st.OnionAddr
		m.mu.Unlock()
		if changed || ctx.Err() != nil {
			return true
		}
		if attemptNo == 1 {
			break
		}
		// Refresh just this service, leaving other conversations on their circuits.
		m.mu.Lock()
		if m.cmd == cmd && m.status.OnionAddr == st.OnionAddr && m.ctrlConn != nil && m.serviceID != "" {
			_, _ = askControl(m.ctrlConn, m.ctrlReader, "HSFETCH "+m.serviceID+"\r\n", 2*time.Second)
		}
		m.mu.Unlock()
	}
	return false
}

// teardown kills a specific tor process without publishing a "Stopped" status (used between attempts).
func (m *Manager) teardown(cmd *process) {
	m.mu.Lock()
	if m.cmd != cmd {
		m.mu.Unlock()
		return
	}
	ctrl := m.ctrlConn
	cancel := m.cancel
	m.ctrlConn = nil
	m.ctrlReader = nil
	m.cancel = nil
	m.cmd = nil
	m.serviceID = ""
	m.mu.Unlock()

	if ctrl != nil {
		_ = ctrl.Close()
	}
	if cancel != nil {
		cancel()
	}
	if cmd != nil {
		cmd.kill()
	}
}

func (m *Manager) preferredTransportPath() string {
	return filepath.Join(m.dataDir, "tor-data", "vholta-transport.txt")
}

func (m *Manager) loadPreferredTransport() string {
	raw, err := os.ReadFile(m.preferredTransportPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func (m *Manager) savePreferredTransport(transport string) {
	_ = os.WriteFile(m.preferredTransportPath(), []byte(transport+"\n"), 0o600)
}

func (m *Manager) setupControlAndOnion(
	ctx context.Context,
	cmd *process,
	ctrlAddr string,
	cookiePath string,
	targetPort int,
	persistOnion bool,
) {
	deadline := time.Now().Add(25 * time.Second)
	if Inside != nil {
		deadline = time.Now().Add(insidePatience)
	}
	var conn net.Conn
	var cookie []byte
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return
		}
		cData, err := os.ReadFile(cookiePath)
		if err == nil && len(cData) > 0 {
			c, dialErr := net.DialTimeout("tcp", ctrlAddr, 2*time.Second)
			if dialErr == nil {
				conn = c
				cookie = cData
				break
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	if conn == nil {
		m.mu.Lock()
		if m.cmd == cmd {
			m.status.Error = "Timed out connecting to Tor ControlPort"
			m.emitLocked()
		}
		m.mu.Unlock()
		return
	}

	reader := bufio.NewReader(conn)
	authCmd := fmt.Sprintf("AUTHENTICATE %s\r\n", strings.ToUpper(hex.EncodeToString(cookie)))
	lines, err := sendControlCmd(conn, reader, authCmd)
	if err != nil || !isControlOK(lines) {
		_ = conn.Close()
		m.mu.Lock()
		if m.cmd == cmd {
			m.status.Error = "Tor ControlPort authentication failed"
			m.emitLocked()
		}
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	if m.cmd != cmd {
		m.mu.Unlock()
		_ = conn.Close()
		return
	}
	m.ctrlConn = conn
	m.ctrlReader = reader
	m.mu.Unlock()

	if targetPort > 0 {
		m.watchDescriptor(ctx, cmd, ctrlAddr, authCmd)
		_ = m.publishOnionLocked(targetPort, persistOnion, false)
	}
}

// SetKeyStore keeps the onion key somewhere safer than a plain file.
func (m *Manager) SetKeyStore(load func() string, save func(string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadKey, m.saveKey = load, save
}

func (m *Manager) readOnionKey() string {
	if m.loadKey != nil {
		return strings.TrimSpace(m.loadKey())
	}
	raw, _ := os.ReadFile(m.onionKeyPath())
	return strings.TrimSpace(string(raw))
}

func (m *Manager) writeOnionKey(key string) {
	switch {
	case m.saveKey != nil:
		m.saveKey(key)
	case key == "":
		_ = os.Remove(m.onionKeyPath())
	default:
		_ = os.WriteFile(m.onionKeyPath(), []byte(key+"\n"), 0o600)
	}
}

func (m *Manager) onionKeyPath() string {
	return filepath.Join(m.dataDir, "tor-onion.key")
}

func (m *Manager) publishOnionLocked(targetPort int, persistOnion bool, forceNew bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctrlConn == nil || m.ctrlReader == nil {
		return errors.New("tor control port not ready")
	}

	if forceNew && m.serviceID != "" {
		_, _ = sendControlCmd(m.ctrlConn, m.ctrlReader, fmt.Sprintf("DEL_ONION %s\r\n", m.serviceID))
		m.serviceID = ""
		m.writeOnionKey("")
	}

	keySpec := "NEW:ED25519-V3"
	if persistOnion && !forceNew {
		if saved := m.readOnionKey(); strings.HasPrefix(saved, "ED25519-V3:") {
			keySpec = saved
		}
	}

	cmdStr := fmt.Sprintf("ADD_ONION %s Port=80,127.0.0.1:%d\r\n", keySpec, targetPort)
	lines, err := sendControlCmd(m.ctrlConn, m.ctrlReader, cmdStr)
	if err != nil || !isControlOK(lines) {
		// Retry with a fresh key if saved key was invalid.
		if keySpec != "NEW:ED25519-V3" {
			m.writeOnionKey("")
			lines, err = sendControlCmd(m.ctrlConn, m.ctrlReader, fmt.Sprintf("ADD_ONION NEW:ED25519-V3 Port=80,127.0.0.1:%d\r\n", targetPort))
		}
		if err != nil || !isControlOK(lines) {
			m.status.Error = "Failed to publish Tor Onion v3 service"
			m.emitLocked()
			return errors.New("ADD_ONION failed")
		}
	}

	var sid, privKey string
	for _, ln := range lines {
		if strings.HasPrefix(ln, "250-ServiceID=") {
			sid = strings.TrimSpace(strings.TrimPrefix(ln, "250-ServiceID="))
		} else if strings.HasPrefix(ln, "250-PrivateKey=") {
			privKey = strings.TrimSpace(strings.TrimPrefix(ln, "250-PrivateKey="))
		}
	}
	if sid == "" {
		return errors.New("missing ServiceID in ADD_ONION response")
	}
	if persistOnion && privKey != "" {
		m.writeOnionKey(privKey)
	}

	m.serviceID = sid
	onion := sid + ".onion"
	m.status.Published = false
	m.status.OnionAddr = onion
	m.status.OnionWebURL = fmt.Sprintf("http://%s/", onion)
	m.status.OnionWSURL = fmt.Sprintf("ws://%s/ws", onion)
	m.status.OnionMeshURL = fmt.Sprintf("ws://%s/mesh", onion)
	m.status.Error = ""
	m.emitLocked()
	return nil
}

// RotateOnion burns the current .onion key and mints a fresh anonymous v3 Onion address live.
func (m *Manager) RotateOnion() (model.TorStatus, error) {
	m.mu.Lock()
	running := m.status.Running
	port := m.targetPort
	persist := m.persistOnion
	m.mu.Unlock()
	if !running || port <= 0 {
		return m.Status(), errors.New("Tor is not running")
	}
	if err := m.publishOnionLocked(port, persist, true); err != nil {
		return m.Status(), err
	}
	return m.Status(), nil
}

// Stop shuts down the managed Tor daemon cleanly.
func (m *Manager) Stop() { m.stop() }

// stop returns the session that begins.
func (m *Manager) stop() int {
	m.mu.Lock()
	ctrl := m.ctrlConn
	reader := m.ctrlReader
	cancel := m.cancel
	cmd := m.cmd
	exited := m.exited
	m.session++
	session := m.session
	m.crashes = 0
	m.ctrlConn = nil
	m.ctrlReader = nil
	m.cancel = nil
	m.cmd = nil
	m.serviceID = ""
	m.status.Running = false
	m.status.Bootstrapped = false
	m.status.Progress = 0
	m.status.Summary = "Stopped"
	m.status.OnionAddr = ""
	m.status.Published = false
	m.status.OnionWebURL = ""
	m.status.OnionWSURL = ""
	m.status.OnionMeshURL = ""
	m.status.SocksAddr = ""
	m.status.Error = ""
	m.emitLocked()
	m.mu.Unlock()

	if ctrl != nil && reader != nil {
		if Inside == nil {
			_, _ = sendControlCmd(ctrl, reader, "SIGNAL SHUTDOWN\r\n")
		}
		_ = ctrl.Close()
	}
	if cancel != nil {
		cancel()
	}
	if cmd != nil {
		cmd.kill()
		select { // the folder is free for the next one
		case <-exited:
		case <-time.After(3 * time.Second):
		}
	}
	return session
}

// ActiveSocksAddr returns our managed Tor SOCKS5 port, or falls back to a system Tor/Tor Browser proxy.
func (m *Manager) ActiveSocksAddr() string {
	m.mu.Lock()
	disabled := m.disabled
	managed := m.status.SocksAddr
	running := m.status.Running
	m.mu.Unlock()
	if disabled {
		return ""
	}
	if running && managed != "" {
		return managed
	}
	for _, candidate := range []string{"127.0.0.1:9050", "127.0.0.1:9150"} {
		if c, err := net.DialTimeout("tcp", candidate, 250*time.Millisecond); err == nil {
			_ = c.Close()
			return candidate
		}
	}
	return ""
}

// Alive asks Tor whether it is there. After the system froze the app its sockets may be gone.
func (m *Manager) Alive(targetPort int) bool {
	socks, ok := m.activate(targetPort)
	if !ok || socks == "" {
		return ok
	}
	c, err := net.DialTimeout("tcp", socks, time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// While Tor is starting, there is no SOCKS port to check yet.
func (m *Manager) activate(targetPort int) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	ctrl, reader, st, port := m.ctrlConn, m.ctrlReader, m.status, m.targetPort
	if !st.Running || port != targetPort {
		return "", false
	}
	if ctrl == nil { // it may be starting
		return "", time.Since(m.attemptStart) < time.Minute
	}
	lines, err := askControl(ctrl, reader, "SIGNAL ACTIVE\r\n", 4*time.Second) // and it wakes up, in case it was resting
	return st.SocksAddr, err == nil && isControlOK(lines)
}

// DialContext routes TCP connections through Tor SOCKS5 (supports .onion hostnames natively).
func (m *Manager) DialContext(ctx context.Context, network string, addr string) (net.Conn, error) {
	if m.IsDisabled() {
		return nil, errors.New("Tor is disabled in Settings")
	}
	socks := m.ActiveSocksAddr()
	if socks == "" {
		return nil, errors.New("Tor SOCKS5 proxy is not running — enable Tor in Settings > Tor & Mesh P2P")
	}
	return dialSOCKS(ctx, socks, network, addr)
}

func dialSOCKS(ctx context.Context, socks, network, addr string) (net.Conn, error) {
	d, err := proxy.SOCKS5("tcp", socks, nil, proxy.Direct)
	if err != nil {
		return nil, err
	}
	return d.(proxy.ContextDialer).DialContext(ctx, network, addr)
}

// watchDescriptor notices when the directories have our onion address, so that others can find it.
func (m *Manager) watchDescriptor(ctx context.Context, cmd *process, ctrlAddr, authCmd string) {
	conn, err := net.DialTimeout("tcp", ctrlAddr, 2*time.Second)
	if err != nil {
		return
	}
	reader := bufio.NewReader(conn)
	for _, c := range []string{authCmd, "SETEVENTS HS_DESC\r\n"} {
		if lines, err := sendControlCmd(conn, reader, c); err != nil || !isControlOK(lines) {
			_ = conn.Close()
			return
		}
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	go func() {
		defer stop()
		defer conn.Close()
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			f := strings.Fields(line) // 650 HS_DESC UPLOADED <address> ...
			if len(f) < 4 || f[1] != "HS_DESC" || f[2] != "UPLOADED" {
				continue
			}
			m.mu.Lock()
			if m.cmd == cmd && f[3] == m.serviceID && !m.status.Published {
				m.status.Published = true
				m.emitLocked()
			}
			m.mu.Unlock()
		}
	}()
}

func sendControlCmd(conn net.Conn, r *bufio.Reader, cmd string) ([]string, error) {
	return askControl(conn, r, cmd, 10*time.Second)
}

func askControl(conn net.Conn, r *bufio.Reader, cmd string, most time.Duration) ([]string, error) {
	_ = conn.SetDeadline(time.Now().Add(most))
	defer conn.SetDeadline(time.Time{})
	if _, err := conn.Write([]byte(cmd)); err != nil {
		return nil, err
	}
	var lines []string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return lines, err
		}
		line = strings.TrimRight(line, "\r\n")
		lines = append(lines, line)
		if len(line) < 4 || line[3] == ' ' {
			if len(line) >= 4 {
				break
			}
			continue
		}
		for line[3] == '+' { // several lines, up to one with just a dot
			more, err := r.ReadString('\n')
			if err != nil {
				return lines, err
			}
			if more = strings.TrimRight(more, "\r\n"); more == "." {
				break
			}
			lines = append(lines, more)
		}
	}
	return lines, nil
}

func isControlOK(lines []string) bool {
	if len(lines) == 0 {
		return false
	}
	last := lines[len(lines)-1]
	return strings.HasPrefix(last, "250 ")
}

func pickFreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}
