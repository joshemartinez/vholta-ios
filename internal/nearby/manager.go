// Package nearby finds the apps that are on the same local network or within Bluetooth range. What
// it broadcasts is written by the engine and means nothing to whoever does not know us already.
package nearby

import (
	"context"
	"encoding/binary"
	"net"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"time"

	"acr/internal/core"
)

const (
	DiscoveryPort = 7743
	announceEvery = 3 * time.Second
	lanLife       = 14 // seconds without hearing someone
	btLife        = 40
)

// Voice writes and reads the announcements. The engine is one.
type Voice interface {
	AnnounceLAN(r core.Radio, neighbour, visible bool) []byte
	ReadLAN(data []byte) (core.Sighting, bool)
	AnnounceBT(r core.Radio, neighbour bool) []byte
	ReadBT(data []byte) (core.Sighting, bool)
}

type Options struct {
	LAN, LANAuto bool
	BT, BTAuto   bool
	Relay        bool // be a neighbour of people we do not know
	Visible      bool // tell strangers our name
}

type Hooks struct {
	Voice
	Port    func() int
	IP      func() string
	OnSight func(s core.Sighting, kind string) // at most every 20 s for each address
	OnBT    func(addr string, c net.Conn)
	OnStat  func(Status)
	Linked  func() []string // addresses in this network we are linked to, or nil
}

// Person is someone we know, or who chose to be seen by strangers.
type Person struct {
	ID        string   `json:"id"`
	Name      string   `json:"name,omitempty"`
	Known     bool     `json:"known"`
	Via       []string `json:"via"`
	RSSI      int      `json:"rssi,omitempty"`
	Proximity string   `json:"proximity,omitempty"` // near, mid, far
	LastSeen  int64    `json:"lastSeen"`

	Radios map[string]core.Radio `json:"-"`
	At     string                `json:"-"`
}

// Thing is any other Bluetooth device around.
type Thing struct {
	Addr      string `json:"addr"`
	Name      string `json:"name"`
	RSSI      int    `json:"rssi"`
	Proximity string `json:"proximity"`
}

type Status struct {
	LAN         bool     `json:"lan"`
	BT          bool     `json:"bt"`
	BTHardware  bool     `json:"btHardware"`
	BTOn        bool     `json:"btOn"`
	BTScanning  bool     `json:"btScanning"`
	BTAnnounced bool     `json:"btAnnounced"`
	BTError     string   `json:"btError,omitempty"`
	People      []Person `json:"people"`
	Strangers   int      `json:"strangers"` // apps around whose owner we do not know
	Things      []Thing  `json:"things"`
}

type seen struct {
	s    core.Sighting
	kind string
	rssi int
	at   int64
}

type thing struct {
	Thing
	at int64
}

// btState is what the Bluetooth of a platform tells about itself.
type btState struct {
	hardware, on, scanning, announced bool
	channel                           int // where we listen
	le                                bool
	addr, err                         string
}

type btHooks struct {
	payloads func(channel int, le bool, addr string) [][]byte
	heard    func(addr string, rssi int, data []byte, deaf bool) // deaf: it cannot hear us
	other    func(addr string, rssi int, name string)
	conn     func(addr string, c net.Conn)
	state    func(btState)
}

// Manager joins the local network and Bluetooth.
type Manager struct {
	h  Hooks
	bt btDriver

	mu     sync.Mutex
	opt    Options
	btNow  btState
	sights map[string]*seen // kind|name
	things map[string]*thing
	told   map[string]int64
	cancel context.CancelFunc
	poke   chan struct{}
	again  chan struct{}
	ear    *net.UDPConn
}

// btDriver is implemented once for each platform.
type btDriver interface {
	start(ctx context.Context, enabled bool)
	enable(on bool)
	refresh()
	stop()
}

func NewManager(h Hooks) *Manager {
	m := &Manager{h: h, sights: map[string]*seen{}, things: map[string]*thing{}, told: map[string]int64{}, poke: make(chan struct{}, 2), again: make(chan struct{}, 1)}
	m.bt = newBluetooth(btHooks{payloads: m.payloads, heard: m.heardBT, other: m.heardThing, conn: h.OnBT, state: m.btChanged})
	return m
}

func (m *Manager) Start(parent context.Context, o Options) {
	m.mu.Lock()
	if m.cancel != nil {
		m.mu.Unlock()
		m.Configure(o)
		return
	}
	ctx, cancel := context.WithCancel(parent)
	m.opt, m.cancel = o, cancel
	m.mu.Unlock()
	go m.listenLAN(ctx)
	go m.announceLAN(ctx)
	go m.sweep(ctx)
	m.bt.start(ctx, o.BT)
	m.tell()
}

func (m *Manager) Configure(o Options) {
	m.mu.Lock()
	m.opt = o
	for k, x := range m.sights {
		if x.kind == core.KindLAN && !o.LAN || x.kind == core.KindBT && !o.BT {
			delete(m.sights, k)
		}
	}
	if !o.BT {
		m.things = map[string]*thing{}
	}
	m.mu.Unlock()
	m.bt.enable(o.BT)
	m.Refresh()
}

// Refresh announces us again right now.
func (m *Manager) Refresh() {
	m.mu.Lock()
	m.told = map[string]int64{}
	m.mu.Unlock()
	select {
	case m.poke <- struct{}{}:
	default:
	}
	m.bt.refresh()
	m.tell()
}

// Reopen listens to the network again after the system froze the app, which leaves the socket deaf.
func (m *Manager) Reopen() {
	select {
	case m.again <- struct{}{}:
	default:
	}
	m.mu.Lock()
	ear := m.ear
	m.mu.Unlock()
	if ear != nil {
		_ = ear.Close()
	}
	m.Refresh()
}

func (m *Manager) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.bt.stop()
}

func (m *Manager) options() Options {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.opt
}

func (m *Manager) tell() {
	if m.h.OnStat != nil {
		go m.h.OnStat(m.Status())
	}
}

// saw notes an announcement and tells the app if it was not told a moment ago.
func (m *Manager) saw(s core.Sighting, kind string, rssi int) {
	name := s.At
	if name == "" {
		name = s.User
	}
	if name == "" {
		name = "~" + s.Near
	}
	now := time.Now().Unix()
	key := kind + "|" + name
	call := key + "|" + s.Near + "|" + s.Radio.IP + "|" + s.Radio.BTAddr + "|" + strconv.Itoa(s.Radio.Port) + "|" + strconv.Itoa(s.Radio.Channel)
	m.mu.Lock()
	old := m.sights[key]
	m.sights[key] = &seen{s, kind, rssi, now}
	if s.Near != "" && name[0] != '~' { // now we know who it was
		delete(m.sights, kind+"|~"+s.Near)
	}
	due := now-m.told[call] >= 20
	if due {
		m.told[call] = now
	}
	m.mu.Unlock()
	if due && m.h.OnSight != nil {
		go m.h.OnSight(s, kind)
	}
	if old == nil || abs(old.rssi-rssi) > 8 {
		m.tell()
	}
}

func (m *Manager) heardBT(addr string, rssi int, data []byte, deaf bool) {
	o := m.options()
	if !o.BT {
		return
	}
	s, ok := m.h.ReadBT(data)
	if !ok || s.At == "" && !o.Relay {
		return
	}
	s.Radio.Deaf = deaf
	if s.Radio.LE { // phones listen at the address they announce from, which changes with them
		s.Radio.BTAddr = addr
	}
	m.mu.Lock()
	delete(m.things, addr)
	m.mu.Unlock()
	m.saw(s, core.KindBT, rssi)
}

func (m *Manager) heardThing(addr string, rssi int, name string) {
	if addr == "" || name == "" || !m.options().BT {
		return
	}
	now := time.Now().Unix()
	m.mu.Lock()
	old := m.things[addr]
	m.things[addr] = &thing{Thing{addr, name, rssi, Proximity(rssi)}, now}
	if len(m.things) > 40 {
		oldest := ""
		for k, x := range m.things {
			if oldest == "" || x.at < m.things[oldest].at {
				oldest = k
			}
		}
		delete(m.things, oldest)
	}
	m.mu.Unlock()
	if old == nil || abs(old.RSSI-rssi) > 12 {
		m.tell()
	}
}

func (m *Manager) btChanged(st btState) {
	m.mu.Lock()
	same := m.btNow == st
	m.btNow = st
	if !st.on {
		m.things = map[string]*thing{}
		for k, x := range m.sights {
			if x.kind == core.KindBT {
				delete(m.sights, k)
			}
		}
	}
	m.mu.Unlock()
	if !same {
		m.tell()
	}
}

func (m *Manager) radio() core.Radio {
	r := core.Radio{Port: m.h.Port(), IP: m.h.IP(), Deaf: hushed}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.btNow.on && !m.btNow.le {
		r.BTAddr, r.Channel = m.btNow.addr, m.btNow.channel
	}
	return r
}

// payloads are the Bluetooth announcements of this moment.
func (m *Manager) payloads(channel int, le bool, addr string) (out [][]byte) {
	r := core.Radio{Port: m.h.Port(), IP: m.h.IP(), BTAddr: addr, Channel: channel, LE: le}
	if b := m.h.AnnounceBT(r, false); b != nil {
		out = append(out, b)
	}
	if m.options().Relay {
		if b := m.h.AnnounceBT(r, true); b != nil {
			out = append(out, b)
		}
	}
	return out
}

func (m *Manager) announceLAN(ctx context.Context) {
	tick := time.NewTicker(announceEvery)
	defer tick.Stop()
	var round time.Time
	for {
		if o := m.options(); o.LAN && m.h.Port() > 0 {
			if raw := m.h.AnnounceLAN(m.radio(), o.Relay, o.Visible); raw != nil {
				for _, ip := range m.targets() {
					if c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: ip, Port: DiscoveryPort}); err == nil {
						_, _ = c.Write(raw)
						_ = c.Close()
					}
				}
				if hushed && time.Since(round) > roundEvery {
					round = time.Now()
					knock(ctx, raw)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-m.poke:
			round = time.Time{}
		case <-tick.C:
		}
	}
}

func (m *Manager) listenLAN(ctx context.Context) {
	for ctx.Err() == nil {
		if conn, err := listenUDPReuse(DiscoveryPort); err == nil {
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			m.mu.Lock()
			m.ear = conn
			m.mu.Unlock()
			buf := make([]byte, 2048)
			for {
				n, from, err := conn.ReadFromUDP(buf)
				if err != nil {
					break
				}
				o := m.options()
				if !o.LAN {
					continue
				}
				s, ok := m.h.ReadLAN(buf[:n])
				if !ok || s.Radio.Port <= 0 && s.User == "" {
					continue
				}
				if !o.Relay {
					s.Near = ""
				}
				if s.At == "" && s.User == "" && s.Near == "" {
					continue
				}
				s.Radio.IP = from.IP.String() // where it really came from
				if s.Radio.Deaf {
					m.answer(conn, from.IP)
					s.Radio.Deaf = !hushed // two of them take turns like anybody else
				}
				m.saw(s, core.KindLAN, 0)
			}
			stop()
			_ = conn.Close()
		}
		select { // the port was taken, or the network changed
		case <-ctx.Done():
		case <-m.again:
		case <-time.After(10 * time.Second):
		}
	}
}

// answer tells who we are to someone who cannot hear what is said to everybody.
func (m *Manager) answer(c *net.UDPConn, to net.IP) {
	key, now := "answer|"+to.String(), time.Now().Unix()
	m.mu.Lock()
	wait := now-m.told[key] < lanLife/3
	if !wait {
		m.told[key] = now
	}
	m.mu.Unlock()
	if o := m.options(); !wait && m.h.Port() > 0 {
		if raw := m.h.AnnounceLAN(m.radio(), o.Relay, o.Visible); raw != nil {
			_, _ = c.WriteToUDP(raw, &net.UDPAddr{IP: to, Port: DiscoveryPort})
		}
	}
}

func (m *Manager) sweep(ctx context.Context) {
	tick := time.NewTicker(4 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now, changed := time.Now().Unix(), false
		m.mu.Lock()
		for k, x := range m.sights {
			if x.kind == core.KindLAN && now-x.at > lanLife || now-x.at > btLife {
				delete(m.sights, k)
				changed = true
			}
		}
		for k, x := range m.things {
			if now-x.at > btLife {
				delete(m.things, k)
				changed = true
			}
		}
		for k, at := range m.told {
			if now-at > 60 {
				delete(m.told, k)
			}
		}
		m.mu.Unlock()
		if changed {
			m.tell()
		}
	}
}

// Status joins what was heard on the network and by Bluetooth.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{LAN: m.opt.LAN, BT: m.opt.BT, BTHardware: m.btNow.hardware, BTOn: m.btNow.on, BTScanning: m.btNow.scanning,
		BTAnnounced: m.btNow.announced, BTError: m.btNow.err, People: []Person{}, Things: []Thing{}}
	people := map[string]*Person{}
	strangers, onLAN := map[string]bool{}, map[string]bool{}
	phones, byLE := map[string]bool{}, map[string]bool{}
	for _, x := range m.sights {
		id := core.UserOf(x.s.At)
		if id == "" {
			id = x.s.User
		}
		if id == "" {
			where := x.s.Near
			if x.kind == core.KindLAN { // their name changes every few minutes, their place does not
				where = x.s.Radio.IP + "|" + strconv.Itoa(x.s.Radio.Port)
				onLAN[x.s.Near] = true
			}
			strangers[where] = true
			if x.kind == core.KindBT && x.s.Radio.Channel >= lowestPSM {
				byLE[where] = true
			}
			continue
		}
		p := people[id]
		if p == nil {
			p = &Person{ID: id, Radios: map[string]core.Radio{}}
			people[id] = p
		}
		if x.s.At != "" {
			p.Known, p.At = true, x.s.At
		}
		if x.s.Name != "" {
			p.Name = x.s.Name
		}
		if _, dup := p.Radios[x.kind]; !dup {
			p.Via = append(p.Via, x.kind)
		}
		p.Radios[x.kind] = x.s.Radio
		if x.kind == core.KindBT && x.s.Radio.Channel >= lowestPSM {
			phones[id] = true
		}
		p.LastSeen = max(p.LastSeen, x.at)
		if x.rssi != 0 {
			p.RSSI, p.Proximity = x.rssi, Proximity(x.rssi)
		}
	}
	for _, p := range people {
		sort.Sort(sort.Reverse(sort.StringSlice(p.Via)))
		st.People = append(st.People, *p)
	}
	sort.Slice(st.People, func(i, j int) bool { return st.People[i].ID < st.People[j].ID })
	for near := range onLAN {
		delete(strangers, near) // heard on both sides
	}
	// A phone also calls without a name, from another address: its owner is not one more person.
	twice := 0
	for id := range byLE {
		if strangers[id] {
			twice++
		}
	}
	st.Strangers = len(strangers) - min(twice, len(phones))
	for _, x := range m.things {
		st.Things = append(st.Things, x.Thing)
	}
	sort.Slice(st.Things, func(i, j int) bool { return st.Things[i].Addr < st.Things[j].Addr })
	if len(st.Things) > 18 {
		st.Things = st.Things[:18]
	}
	return st
}

// Find gives the last known addresses of someone in the list.
func (m *Manager) Find(id string) (Person, bool) {
	for _, p := range m.Status().People {
		if p.ID == id {
			return p, true
		}
	}
	return Person{}, false
}

func broadcastTargets() []net.IP {
	out := []net.IP{net.IPv4bcast, net.IPv4(127, 0, 0, 1)} // and other copies on this computer
	seen := map[string]bool{}
	for _, n := range Nets() {
		ip := n.IP.To4()
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || len(n.Mask) != 4 {
			continue
		}
		b := make(net.IP, 4)
		for i := range b {
			b[i] = ip[i] | ^n.Mask[i]
		}
		if !seen[b.String()] {
			seen[b.String()] = true
			out = append(out, b)
		}
	}
	return out
}

// hushed is true on iOS: only apps with a special permission of Apple may speak to everyone in the
// network, or hear who does. We go from door to door instead, once in a while.
var hushed = runtime.GOOS == "ios"

const (
	roundEvery = 40 * time.Second
	mostDoors  = 1024
)

// targets are who hears each announcement.
func (m *Manager) targets() []net.IP {
	if !hushed {
		return broadcastTargets()
	}
	had := map[string]bool{"127.0.0.1": true}
	if m.h.Linked != nil {
		for _, s := range m.h.Linked() {
			had[s] = true
		}
	}
	m.mu.Lock()
	for _, x := range m.sights {
		if x.kind == core.KindLAN {
			had[x.s.Radio.IP] = true
		}
	}
	m.mu.Unlock()
	var out []net.IP
	for s := range had {
		if ip := net.ParseIP(s).To4(); ip != nil {
			out = append(out, ip)
		}
	}
	return out
}

// doors are the addresses of a network, except ours. Of a very big one, only those around us.
func doors(n *net.IPNet) (out []net.IP) {
	me := n.IP.To4()
	if me == nil || me.IsLoopback() || me.IsLinkLocalUnicast() || len(n.Mask) != 4 {
		return nil
	}
	mask := n.Mask
	if ones, _ := mask.Size(); ones < 22 {
		mask = net.CIDRMask(24, 32)
	}
	first := binary.BigEndian.Uint32(me.Mask(mask))
	last := first | ^binary.BigEndian.Uint32(mask)
	for a := first + 1; a < last && len(out) < mostDoors; a++ {
		if ip := net.IP(binary.BigEndian.AppendUint32(nil, a)); !ip.Equal(me) {
			out = append(out, ip)
		}
	}
	return out
}

func knock(ctx context.Context, raw []byte) {
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return
	}
	defer c.Close()
	n := 0
	for _, net4 := range Nets() {
		for _, ip := range doors(net4) {
			_, _ = c.WriteToUDP(raw, &net.UDPAddr{IP: ip, Port: DiscoveryPort})
			if n++; n%16 == 0 { // the phone only holds so many at once
				select {
				case <-ctx.Done():
					return
				case <-time.After(15 * time.Millisecond):
				}
			}
		}
	}
}

func abs(x int) int { return max(x, -x) }
