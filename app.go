package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"acr/internal/bots"
	"acr/internal/core"
	"acr/internal/model"
	"acr/internal/nearby"
	"acr/internal/netx"
	"acr/internal/release"
	"acr/internal/tor"
	"acr/internal/vault"
	"acr/internal/winutil"
)

// Version is shown in the settings and in problem reports.
const Version = "3.1.0"

var errLocked = errors.New("vault_locked")

// App joins the interface with the engine. There is no server: the only socket it opens is the one
// where the apps of other people knock.
type App struct {
	ctx  context.Context // of the window
	exe  string          // folder of the program
	dir  string          // folder of the data
	node bool            // an always-on node, without window or person
	sink func(batch []any)
	sh   shell

	vault *vault.Vault
	tor   *tor.Manager
	reach *netx.Reach

	life    sync.Mutex // unlocking, locking and restoring, one at a time
	started chan struct{}

	mu        sync.Mutex
	set       Settings
	eng       *core.Engine
	near      *nearby.Manager
	punch     *netx.Puncher
	netStop   context.CancelFunc
	wakeCheck context.CancelFunc
	lastWake  time.Time
	linking   context.CancelFunc
	calls     map[string]time.Time // neighbours called a moment ago
	quit      bool
	torUp     int // 0 not yet, 1 connected, 2 others can find us
	hint      core.PeerHint
	kinds     map[string]bool // platforms of the devices of this account
	uploads   map[string]*upload
	keyStop   context.CancelFunc // while the keys of a call are watched

	bots  *bots.Runner
	botMu sync.Mutex // of the document where they are kept

	outMu sync.Mutex
	out   []any
	wake  chan struct{}
}

func NewApp(dir string, sh shell, guard vault.Guard) (*App, error) {
	a := &App{dir: dir, sh: sh, wake: make(chan struct{}, 1), started: make(chan struct{}), uploads: map[string]*upload{}, calls: map[string]time.Time{}, kinds: map[string]bool{}}
	if exe, err := os.Executable(); err == nil {
		a.exe = filepath.Dir(exe)
	}
	v, err := vault.Open(dir, guard)
	if err != nil {
		return nil, err
	}
	a.vault = v
	a.bots = bots.New(botHost{a})
	a.set = a.loadSettings()
	a.tor = tor.NewManager(dir, a.onTor)
	a.tor.SetKeyStore(v.OnionKey, func(key string) { _ = v.SetOnionKey(key) })
	a.reach = netx.NewReach(a.stunServers, func(st netx.Status) {
		a.emit("reach", st)
		a.addressChanged()
	})
	return a, nil
}

// home is the folder of the installed version, in the part of the disk that belongs to this person.
var home = "Vholta"

// installed tells whether the installer put this program here. It leaves a note next to it.
func installed() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(exe), "installed.txt"))
	return err == nil
}

// dataDir picks where everything is kept: next to the program, so it can live on a USB stick, or in the
// person's own folder when it was installed.
func dataDir(custom string) string {
	if custom == "" {
		custom = strings.TrimSpace(os.Getenv("VHOLTA_DATA_DIR"))
	}
	if custom != "" {
		if abs, err := filepath.Abs(custom); err == nil {
			return abs
		}
		return custom
	}
	if installed() {
		if local, err := os.UserCacheDir(); err == nil {
			return filepath.Join(local, home, "vholta-data")
		}
	}
	base, err := os.Executable()
	if err != nil {
		base = "."
	}
	dir := filepath.Join(filepath.Dir(base), "vholta-data")
	if _, err := os.Stat(filepath.Join(dir, "rooms.json")); err == nil { // version 1 lives there: leave it alone
		dir = filepath.Join(filepath.Dir(base), "vholta-data-2")
	}
	return dir
}

// ---------------------------------------------------------------------------
// Talking to the interface
// ---------------------------------------------------------------------------

type event struct {
	N uint64 `json:"n,omitempty"`
	T string `json:"t"`
	D any    `json:"d"`
}

func (a *App) emit(name string, data any) { a.push(event{0, name, data}) }

func (a *App) push(ev event) {
	a.outMu.Lock()
	a.out = append(a.out, ev)
	a.outMu.Unlock()
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// pump sends events in order and in groups, so a big download does not flood the window.
func (a *App) pump(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.wake:
		}
		time.Sleep(4 * time.Millisecond)
		a.outMu.Lock()
		batch := a.out
		a.out = nil
		a.outMu.Unlock()
		if len(batch) > 0 && a.sink != nil {
			a.sink(batch)
		}
	}
}

// ---------------------------------------------------------------------------
// Life of the window
// ---------------------------------------------------------------------------

// begin starts what does not need a window.
func (a *App) begin(ctx context.Context) {
	a.ctx = ctx
	a.life.Lock()
	defer a.life.Unlock()
	defer close(a.started)
	if st := a.vault.State(); !st.New && !st.Locked && !st.Foreign {
		if err := a.goOnline(); err != nil {
			a.emit("fatal", err.Error())
		}
	}
	if !a.node {
		go a.watchIdle(ctx)
	}
}

func (a *App) shutdown() {
	a.LinkCancel()
	a.life.Lock()
	defer a.life.Unlock()
	a.goOffline()
	a.vault.Lock()
}

func (a *App) settings() Settings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.set
}

// engine is nil while the vault is closed.
func (a *App) engine() (*core.Engine, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.eng == nil {
		return nil, errLocked
	}
	return a.eng, nil
}

// watchIdle shows us as away, and locks the vault, when nobody touches the computer.
func (a *App) watchIdle(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		idle, set := a.sh.idle(), a.settings()
		if e, err := a.engine(); err == nil {
			e.SetAway(set.AutoAway > 0 && idle >= time.Duration(set.AutoAway)*time.Minute)
			if set.AutoLock > 0 && idle >= time.Duration(set.AutoLock)*time.Minute {
				a.Lock()
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Going online
// ---------------------------------------------------------------------------

func (a *App) goOnline() error {
	id, err := a.vault.Identity()
	if err != nil {
		return err
	}
	set := a.settings()
	name, platform := a.sh.device()
	if set.DeviceName != "" {
		name = set.DeviceName
	}
	e, err := core.New(core.Config{
		Store: a.vault, ID: id, Device: a.vault.Device(), Port: set.Port,
		DialTor:    func(ctx context.Context, addr string) (net.Conn, error) { return a.tor.DialContext(ctx, "tcp", addr) },
		DialBT:     nearby.DialBluetooth,
		RouteAll:   func() bool { return a.settings().TorOnly },
		Relay:      func() bool { return a.settings().Relay },
		Self:       a.self,
		Emit:       a.fromEngine,
		App:        Version,
		DeviceName: name,
		Platform:   platform,
		Keeper:     a.node,
		Keep:       func() bool { return a.settings().KeepFiles },
		Direct:     a.direct,
		Candidates: a.candidates,
		Punch:      a.punchThrough,
		Judge:      a.judge,
		Prove:      prove,
		Heard:      a.bots.Hear,
		CallRelay:  func() string { return a.settings().CallRelay },
		Lend: func() int {
			switch s := a.settings(); {
			case !s.LendRelay || s.CallRelay == "off":
				return 0
			case s.TorOnly || !s.Direct || nearby.OnPhone:
				return 1
			}
			return 2
		},
	})
	if err != nil {
		return err
	}
	if _, err := e.Start(); err != nil {
		e.Close()
		return err
	}
	ctx, stop := context.WithCancel(context.Background())
	near := nearby.NewManager(nearby.Hooks{
		Voice: e, Port: e.Port, IP: lanIP,
		OnSight: func(s core.Sighting, kind string) { a.onSight(ctx, e, s, kind) },
		OnBT:    e.AcceptBluetooth,
		OnStat:  func(st nearby.Status) { a.emit("nearby", st) },
		Linked:  e.LinkedAround,
	})
	a.mu.Lock()
	a.eng, a.near, a.netStop, a.torUp = e, near, stop, 0
	a.mu.Unlock()
	a.learnKinds(e)
	near.Start(ctx, set.nearby())
	a.applyNetwork(set, set, true)
	if !a.node {
		go a.shareSelf(ctx, e)
		go a.startBots(e)
	}
	return nil
}

// fromEngine passes the events of the engine on. A few of them also concern the app. The engine
// may be busy while it calls: nothing here can ask it anything.
func (a *App) fromEngine(n uint64, name string, data any) {
	switch name {
	case "unlinked": // another device of ours took this one off the account
		go a.unlinked()
	case "devices":
		go run(a, a.learnKinds)
	case "update":
		go run(a, func(e *core.Engine) { a.emit("versions", a.versions(e)) })
	}
	a.push(event{n, name, data})
}

func (a *App) unlinked() {
	a.life.Lock()
	defer a.life.Unlock()
	a.goOffline()
	a.vault.Wipe()
	a.wiped()
	a.emit("wiped", a.boot())
}

func (a *App) goOffline() {
	a.mu.Lock()
	if a.wakeCheck != nil {
		a.wakeCheck()
		a.wakeCheck = nil
	}
	a.lastWake = time.Time{}
	e, near, stop, punch := a.eng, a.near, a.netStop, a.punch
	a.eng, a.near, a.netStop, a.punch = nil, nil, nil, nil
	for id, u := range a.uploads {
		u.fail(errLocked)
		delete(a.uploads, id)
	}
	a.mu.Unlock()
	if e == nil {
		return
	}
	a.HoldKeys(false)
	a.bots.StopAll()
	stop()
	var wg sync.WaitGroup
	for _, fn := range []func(){near.Stop, a.tor.Stop, a.reach.Stop, e.Close} {
		wg.Add(1)
		go func() { defer wg.Done(); fn() }()
	}
	wg.Wait()
	if punch != nil {
		punch.Close()
	}
}

// applyNetwork starts, stops or adjusts the ways of reaching others.
func (a *App) applyNetwork(old, set Settings, first bool) {
	e, err := a.engine()
	if err != nil {
		return
	}
	a.reach.Configure(context.Background(), a.direct(), e.Port(), set.PublicAddr, false)
	a.applyPunch(e)
	switch {
	case !set.Tor:
		a.tor.SetDisabled(true)
	case first || !old.Tor:
		a.tor.SetDisabled(false)
		go a.startTor()
	case old.TorBridges != set.TorBridges || old.TorCustom != set.TorCustom || old.TorBinary != set.TorBinary || old.TorKeep != set.TorKeep:
		a.tor.Stop()
		go a.startTor()
	}
	a.mu.Lock()
	near := a.near
	a.mu.Unlock()
	if !first && near != nil {
		a.mu.Lock()
		a.calls = map[string]time.Time{} // there may be new ways to reach them
		a.mu.Unlock()
		near.Configure(set.nearby())
	}
	if old.Relay && !set.Relay {
		e.Alone()
	}
	a.addressChanged()
}

func (a *App) startTor() {
	e, err := a.engine()
	if err != nil {
		return
	}
	set := a.settings()
	_, _ = a.tor.Start(context.Background(), e.Port(), set.TorKeep, set.TorBinary, tor.BridgeConfig{Mode: set.TorBridges, Custom: tor.ParseCustomBridges(set.TorCustom)})
	if _, err := a.engine(); err != nil {
		a.tor.Stop() // locked while Tor was starting
	}
}

func (a *App) onTor(st model.TorStatus) {
	a.emit("tor", st)
	level := 0
	if st.Bootstrapped {
		level = 1
		if st.Published {
			level = 2
		}
	}
	a.mu.Lock()
	ready := level > a.torUp
	a.torUp = level
	e := a.eng
	a.mu.Unlock()
	a.addressChanged()
	if ready && e != nil {
		e.RetryAll()
	}
}

// self is how others can reach us right now.
func (a *App) self() core.PeerHint {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hint
}

// addressChanged works out our addresses and tells the engine if they are new.
func (a *App) addressChanged() {
	a.mu.Lock()
	set, e := a.set, a.eng
	a.mu.Unlock()
	if e == nil {
		return
	}
	var h core.PeerHint
	if set.Tor {
		h.Onion = strings.TrimSuffix(a.tor.Status().OnionAddr, ".onion")
		if h.Onion == "" && set.TorKeep {
			h.Onion = a.vault.OnionName()
		} else if h.Onion != "" && set.TorKeep {
			_ = a.vault.SetOnionName(h.Onion)
		}
	}
	if a.direct() {
		h.Net = a.reach.Status().Addr
	}
	if set.LAN {
		if ip := lanIP(); ip != "" {
			h.LAN = net.JoinHostPort(ip, strconv.Itoa(e.Port()))
		}
	}
	a.mu.Lock()
	changed := a.hint != h
	a.hint = h
	a.mu.Unlock()
	if changed {
		e.AddressChanged()
	}
}

// lanIP is the address of this computer in its network, without asking anyone.
func lanIP() string {
	if !nearby.OnPhone { // a phone would answer with its address in the mobile network
		if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil { // no packet is sent
			defer c.Close()
			if ip := c.LocalAddr().(*net.UDPAddr).IP; ip.IsPrivate() {
				return ip.String()
			}
		}
	}
	for _, n := range nearby.Nets() {
		if n.IP.IsPrivate() && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// People nearby
// ---------------------------------------------------------------------------

func (s Settings) nearby() nearby.Options {
	return nearby.Options{LAN: s.LAN, LANAuto: s.LANAuto, BT: s.Bluetooth, BTAuto: s.BTAuto, Relay: s.Relay, Visible: s.Visible}
}

const maxNeighbours = 6

// endpointOf is where an announcement can be called.
func endpointOf(kind string, r core.Radio) (core.Endpoint, bool) {
	if kind == core.KindBT {
		return core.Endpoint{Kind: core.KindBT, Addr: fmt.Sprintf("%s|%d", r.BTAddr, r.Channel)}, r.BTAddr != "" && r.Channel > 0
	}
	return core.Endpoint{Kind: core.KindLAN, Addr: net.JoinHostPort(r.IP, strconv.Itoa(r.Port))}, r.IP != "" && r.Port > 0
}

// onSight is called when an announcement is heard on the network or by Bluetooth.
func (a *App) onSight(ctx context.Context, e *core.Engine, s core.Sighting, kind string) {
	set := a.settings()
	if kind == core.KindLAN && !set.LANAuto || kind == core.KindBT && !set.BTAuto || ctx.Err() != nil {
		return
	}
	lan, bt := "", ""
	if kind == core.KindBT && set.LAN { // it also says where to call if we share the network, which is much faster
		if ep, ok := endpointOf(core.KindLAN, s.Radio); ok {
			lan = ep.Addr
		}
	}
	if ep, ok := endpointOf(kind, s.Radio); ok {
		if kind == core.KindBT {
			bt = ep.Addr
		} else {
			lan = ep.Addr
		}
	}
	if s.At != "" {
		e.SeenNearby(s.At, lan, bt)
		return
	}
	// Strangers are linked too, without names: together they carry packets where there is no internet.
	if s.Near == "" || lan == "" && bt == "" || !set.Relay || !s.Radio.Deaf && !e.NearFirst(s.Near) || e.Neighbours() >= maxNeighbours {
		return
	}
	if !a.mayCall(s.Near) {
		return
	}
	if at := (core.Endpoint{Kind: core.KindLAN, Addr: lan}); lan != "" && (e.NeighbourAt(at) || e.ConnectTo("", at, 6*time.Second) == nil) {
		return
	}
	if at := (core.Endpoint{Kind: core.KindBT, Addr: bt}); bt != "" && ctx.Err() == nil && !e.NeighbourAt(at) {
		_ = e.ConnectTo("", at, 20*time.Second)
	}
}

// mayCall is true once a minute for each neighbour: hearing them often is no reason to insist.
func (a *App) mayCall(near string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, at := range a.calls {
		if now.Sub(at) > time.Minute {
			delete(a.calls, k)
		}
	}
	if _, wait := a.calls[near]; wait {
		return false
	}
	a.calls[near] = now
	return true
}

func (a *App) nearbyStatus() nearby.Status {
	a.mu.Lock()
	near := a.near
	a.mu.Unlock()
	if near == nil {
		return nearby.Status{People: []nearby.Person{}, Things: []nearby.Thing{}}
	}
	return near.Status()
}

// ---------------------------------------------------------------------------
// Direct internet: only for those who chose it
// ---------------------------------------------------------------------------

func (a *App) direct() bool {
	s := a.settings()
	return s.Direct && !s.TorOnly
}

// stunServers tell us how we are seen from outside: our own nodes first, then public ones.
func (a *App) stunServers() []string {
	var out []string
	if e, err := a.engine(); err == nil {
		out = e.NodeAddrs()
	}
	return append(out, netx.PublicServers...)
}

func (a *App) applyPunch(e *core.Engine) {
	on := a.direct()
	a.mu.Lock()
	defer a.mu.Unlock()
	if on == (a.punch != nil) {
		return
	}
	if !on {
		go a.punch.Close()
		a.punch = nil
		return
	}
	if p, err := netx.NewPuncher(e.Port(), a.node, a.stunServers); err == nil {
		a.punch = p
	}
}

// A network change and a return to the foreground can arrive together.
// Only the most recent check may restart Tor.
func (a *App) awake() {
	a.life.Lock()
	defer a.life.Unlock()
	e, err := a.engine()
	if err != nil {
		return
	}
	// iOS can report the same wake through the scene, the network and the
	// clock. Do not cancel a fresh dial because a second notice arrived.
	now := time.Now()
	if now.Sub(a.lastWake) < time.Second {
		return
	}
	a.lastWake = now
	e.Awake()
	a.mu.Lock()
	if a.wakeCheck != nil {
		a.wakeCheck()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.wakeCheck = cancel
	near, punch := a.near, a.punch
	a.punch = nil
	a.mu.Unlock()
	if punch != nil {
		punch.Close()
	}
	set := a.settings()
	a.applyPunch(e)
	a.reach.Configure(context.Background(), a.direct(), e.Port(), set.PublicAddr, false)
	if near != nil {
		near.Reopen()
	}
	a.addressChanged()
	go func() {
		defer cancel()
		if !set.Tor || ctx.Err() != nil {
			return
		}
		alive := a.tor.Resume(ctx, e.Port())
		a.life.Lock()
		defer a.life.Unlock()
		if ctx.Err() != nil || !a.settings().Tor {
			return
		}
		if !alive {
			a.tor.Stop()
			go a.startTor()
			return
		}
		e.RetryAll()
	}()
}

func (a *App) puncher() *netx.Puncher {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.punch
}

func (a *App) candidates(ctx context.Context) []string {
	if p := a.puncher(); p != nil {
		return p.Candidates(ctx)
	}
	return nil
}

func (a *App) punchThrough(ctx context.Context, token [16]byte, addrs []string, caller bool) (net.Conn, error) {
	p := a.puncher()
	if p == nil {
		return nil, errors.New("not_direct")
	}
	return p.Punch(ctx, token, addrs, caller)
}

// ---------------------------------------------------------------------------
// Vault
// ---------------------------------------------------------------------------

// Boot is everything the interface needs when it opens or after unlocking.
type Boot struct {
	Vault    vault.State     `json:"vault"`
	Settings Settings        `json:"settings"`
	Version  string          `json:"version"`
	DataDir  string          `json:"dataDir"`
	Old      *vault.Old      `json:"old,omitempty"`
	Snapshot *core.Snapshot  `json:"snapshot,omitempty"`
	UI       json.RawMessage `json:"ui,omitempty"`
	Tor      model.TorStatus `json:"tor"`
	Reach    netx.Status     `json:"reach"`
	Nearby   nearby.Status   `json:"nearby"`
	Platform string          `json:"platform"` // windows-amd64, android, ios
	Device   string          `json:"device"`   // name of this device for the others of the account
	Versions []VersionView   `json:"versions,omitempty"`
	Bots     bool            `json:"bots"` // this device can run them
	Keys     bool            `json:"keys"` // keys can be heard inside other programs
}

// Boot waits until the start is over, so the interface gets everything at once.
func (a *App) Boot() *Boot {
	<-a.started
	a.life.Lock()
	defer a.life.Unlock()
	return a.boot()
}

func (a *App) boot() *Boot {
	b := &Boot{Vault: a.vault.State(), Settings: a.settings(), Version: Version, DataDir: a.dir, Tor: a.tor.Status(), Reach: a.reach.Status(),
		Nearby: a.nearbyStatus(), Platform: release.Platform(), Device: a.settings().DeviceName,
		Bots: bots.Available && !a.node, Keys: winutil.CanWatchKeys}
	if b.Device == "" {
		b.Device, _ = a.sh.device()
	}
	if b.Vault.New {
		for _, dir := range vault.OldFolders(a.exe) {
			if dir != a.dir {
				if b.Old = vault.ReadOld(dir); b.Old != nil {
					break
				}
			}
		}
	}
	if e, err := a.engine(); err == nil {
		b.Snapshot = e.Snapshot()
		b.Versions = a.versions(e)
		_, _ = a.vault.LoadDoc("ui", &b.UI)
	}
	return b
}

// Setup is what the welcome screens collect.
type Setup struct {
	Name     string `json:"name"`
	Avatar   string `json:"avatar"`
	Color    string `json:"color"`
	Bio      string `json:"bio"`
	Password string `json:"password"`
	Old      string `json:"old"` // folder of version 1 to bring the identity from
}

// Create makes the identity and goes online.
func (a *App) Create(s Setup) (*Boot, error) {
	a.life.Lock()
	defer a.life.Unlock()
	var old *vault.Old
	if s.Old != "" {
		for _, dir := range vault.OldFolders(a.exe) {
			if dir == s.Old {
				old = vault.ReadOld(dir)
			}
		}
		if old == nil {
			return nil, errors.New("old_not_found")
		}
	}
	var seed []byte
	if old != nil {
		seed = old.Seed
	}
	if err := a.vault.Create(seed); err != nil {
		return nil, err
	}
	if s.Password != "" {
		if err := a.vault.SetPassword("", s.Password); err != nil {
			a.vault.Wipe() // nothing was in there yet
			return nil, err
		}
	}
	if old != nil && old.Onion != "" {
		_ = a.vault.SetOnionKey(old.Onion)
	}
	if err := saveSettings(a.settingsPath(), a.settings()); err != nil {
		return nil, err
	}
	if err := a.goOnline(); err != nil {
		return nil, err
	}
	e, err := a.engine()
	if err != nil {
		return nil, err
	}
	if err := e.SetProfile(core.Profile{Name: s.Name, Avatar: s.Avatar, Color: s.Color, Bio: s.Bio}); err != nil {
		return nil, err
	}
	if old != nil {
		for _, f := range old.Friends {
			e.BringFriend(f.ID, f.Onion)
		}
	}
	return a.boot(), nil
}

func (a *App) Unlock(secret string, pin bool) (*Boot, error) {
	a.life.Lock()
	defer a.life.Unlock()
	if err := a.vault.Unlock(secret, pin); err != nil {
		if errors.Is(err, vault.ErrPanic) {
			a.wiped()
			return a.boot(), nil // looks like the first day
		}
		return nil, err
	}
	return a.afterUnlock()
}

func (a *App) UnlockBiometric() (*Boot, error) {
	a.life.Lock()
	defer a.life.Unlock()
	if err := a.vault.UnlockBiometric(); err != nil {
		return nil, err
	}
	return a.afterUnlock()
}

func (a *App) SetBiometric(password string, enabled bool) (vault.State, error) {
	a.life.Lock()
	defer a.life.Unlock()
	err := a.vault.SetBiometric(password, enabled)
	return a.vault.State(), err
}

func (a *App) afterUnlock() (*Boot, error) {
	if _, err := a.engine(); err != nil {
		if err := a.goOnline(); err != nil {
			a.vault.Lock()
			return nil, err
		}
	}
	return a.boot(), nil
}

// Lock closes the vault: disconnects and forgets the keys.
func (a *App) Lock() bool {
	a.life.Lock()
	defer a.life.Unlock()
	if !a.vault.State().Password {
		return false
	}
	a.goOffline()
	if !a.vault.Lock() {
		return false
	}
	a.emit("locked", nil)
	return true
}

// OpenRescue opens a folder that came from another computer with its recovery code.
func (a *App) OpenRescue(code string) (*Boot, error) {
	a.life.Lock()
	defer a.life.Unlock()
	if err := a.vault.OpenRescue(code); err != nil {
		return nil, err
	}
	if _, err := a.engine(); err != nil {
		if err := a.goOnline(); err != nil {
			return nil, err
		}
	}
	return a.boot(), nil
}

// Rescue is the recovery code of this folder.
func (a *App) Rescue() string { return a.vault.Rescue() }

func (a *App) RescueNoted() (vault.State, error) {
	err := a.vault.RescueNoted()
	return a.vault.State(), err
}

// LinkDevice makes this a new device of the account whose code is given. The person confirms on the
// other one after comparing the digits, which arrive here as an event.
func (a *App) LinkDevice(code string) (*Boot, error) {
	pair, err := core.ParsePairCode(code)
	if err != nil {
		return nil, err
	}
	a.life.Lock()
	defer a.life.Unlock()
	if !a.vault.State().New {
		return nil, vault.ErrExists
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.mu.Lock()
	a.linking = cancel
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.linking = nil; a.mu.Unlock() }()
	set := a.settings()
	if set.Tor && pair.Onion != "" { // the other device may be anywhere
		a.tor.SetDisabled(false)
		go func() {
			_, _ = a.tor.Start(ctx, 9, false, set.TorBinary, tor.BridgeConfig{Mode: set.TorBridges, Custom: tor.ParseCustomBridges(set.TorCustom)})
		}()
		defer a.tor.Stop() // it starts again with the address of this device
	}
	name, platform := a.sh.device()
	if set.DeviceName != "" {
		name = set.DeviceName
	}
	dev := vault.NewDevice()
	gift, err := core.PairJoin(ctx, core.PairConfig{Code: code, Device: dev, Name: name, Platform: platform,
		DialTor: func(ctx context.Context, addr string) (net.Conn, error) { return a.tor.DialContext(ctx, "tcp", addr) },
		Digits:  func(digits string) { a.emit("pair.digits", digits) }})
	if err != nil {
		return nil, err
	}
	a.tor.Stop()
	if err := a.vault.CreateAs(gift.Seed, dev); err != nil {
		return nil, err
	}
	err = gift.Adopt(a.vault, dev)
	if err == nil {
		err = saveSettings(a.settingsPath(), set)
	}
	if err == nil {
		err = a.goOnline()
	}
	if err != nil {
		a.vault.Wipe() // nothing of value was in there yet
		return nil, err
	}
	return a.boot(), nil
}

func (a *App) LinkCancel() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.linking != nil {
		a.linking()
	}
}

func (a *App) wiped() {
	a.mu.Lock()
	a.set = defaultSettings()
	a.hint = core.PeerHint{}
	a.mu.Unlock()
}

// WipeAll deletes the identity and every message on this device.
func (a *App) WipeAll(password string) (*Boot, error) {
	a.life.Lock()
	defer a.life.Unlock()
	if a.vault.State().Password {
		if err := a.vault.Check(password); err != nil {
			return nil, err
		}
	}
	a.goOffline()
	a.vault.Wipe()
	a.wiped()
	return a.boot(), nil
}

func (a *App) SetPassword(current, next string) (vault.State, error) {
	err := a.vault.SetPassword(current, next)
	return a.vault.State(), err
}

func (a *App) RemovePassword(current string) (vault.State, error) {
	err := a.vault.RemovePassword(current)
	return a.vault.State(), err
}

func (a *App) SetPin(password, pin string) (vault.State, error) {
	err := a.vault.SetPin(password, pin)
	return a.vault.State(), err
}

func (a *App) SetPanicPin(password, pin string) (vault.State, error) {
	err := a.vault.SetPanic(password, pin)
	return a.vault.State(), err
}

// ExportBackup asks where and writes a sealed copy. files adds the attachments we sent.
func (a *App) ExportBackup(password string, files bool) (string, error) {
	e, err := a.engine()
	if err != nil {
		return "", err
	}
	path, err := a.sh.saveAs("vholta-" + time.Now().Format("2006-01-02") + ".vholta-backup")
	if err != nil || path == "" {
		return "", err
	}
	e.Flush()
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	err = a.vault.Export(f, password, func(name string) bool {
		return files && e.OwnFile(strings.TrimSuffix(name, filepath.Ext(name)))
	})
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return path, a.sh.saved(path)
}

// ImportBackup replaces everything with a sealed copy. It returns nil when nothing was chosen.
func (a *App) ImportBackup(password string) (*Boot, error) {
	path, err := a.sh.pick("*.vholta-backup")
	if err != nil || path == "" {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	a.life.Lock()
	defer a.life.Unlock()
	backup, err := a.vault.ReadBackup(f, password) // checked to the end before anything changes
	if err != nil {
		return nil, err
	}
	defer backup.Discard()
	a.goOffline()
	if err := a.vault.Restore(backup); err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.set = a.loadSettings()
	a.mu.Unlock()
	if err := a.goOnline(); err != nil {
		return nil, err
	}
	return a.boot(), nil
}

// ---------------------------------------------------------------------------
// Settings and window
// ---------------------------------------------------------------------------

func (a *App) SaveSettings(s Settings) (Settings, error) {
	s = s.clean()
	a.mu.Lock()
	old := a.set
	a.set = s
	a.mu.Unlock()
	if err := saveSettings(a.settingsPath(), s); err != nil {
		return s, err
	}
	a.sh.apply(old, s)
	a.applyNetwork(old, s, false)
	return s, nil
}

// SaveUI keeps private details of the interface, such as which channel was open, in the vault.
func (a *App) SaveUI(ui json.RawMessage) error {
	if len(ui) > 256<<10 || !json.Valid(ui) {
		return errors.New("bad_state")
	}
	return a.vault.SaveDoc("ui", ui)
}

func (a *App) WinMin() { a.sh.minimise() }
func (a *App) WinMax() { a.sh.maximise() }

func (a *App) WinClose() {
	if a.settings().Tray {
		a.sh.hide()
		return
	}
	a.WinQuit()
}

func (a *App) WinQuit() {
	a.mu.Lock()
	a.quit = true
	a.mu.Unlock()
	a.sh.quit()
}

func (a *App) quitting() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.quit
}

// TrayText translates the menu of the tray icon and sets what it says when hovered.
func (a *App) TrayText(tip, show, quit string) { a.sh.tray(tip, show, quit) }

// Toast shows a notification of the system; clicking it opens whatever tag points to.
func (a *App) Toast(title, text, tag string) {
	if a.settings().Notify {
		a.sh.notify(title, text, tag)
	}
}

func (a *App) OpenURL(u string) {
	if strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") {
		a.sh.openURL(u)
	}
}

// SaveText lets the user keep a text, such as the transcript of a channel.
func (a *App) SaveText(name, text string) (string, error) {
	path, err := a.sh.saveAs(safeName(name))
	if err != nil || path == "" {
		return "", err
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return "", err
	}
	return path, a.sh.saved(path)
}

func safeName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, filepath.Base(name))
	name = strings.Trim(name, " .")
	if name == "" {
		return "vholta"
	}
	return name
}
