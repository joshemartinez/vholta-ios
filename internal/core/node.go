package core

import (
	"context"
	"encoding/binary"
	"errors"
	"math/rand"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	packetTTL     = 6
	maxPacketBody = 160 << 10
	seenFor       = 12 * time.Minute
	routeFor      = 6 * time.Minute
	ridFor        = 40 * time.Minute
	maxLinks      = 128 // a full group of 99 other people, with room for other devices
	maxNeighbours = 8
	maxDials      = 10

	// Every packet crosses each stretch of the mesh once: whoever gets it twice asks one of the two
	// to only announce what it has, and asks for it if the other road fails.
	beatEvery   = 120 * time.Millisecond
	wantAfter   = 350 * time.Millisecond
	cacheFor    = 90 * time.Second
	cacheBytes  = 24 << 20
	maxAnnounce = 2000
)

// Packet kinds.
const (
	pkSpace = 1 // sealed for the members of a space
	pkUser  = 2 // sealed for one person
	pkBoard = 3 // public notice: communities that want to be found
	pkHere  = 5 // "I am around", for whoever has our card
)

type packetID [16]byte
type routeID [8]byte

// packet travels hop by hop. Nobody on the way can tell who wrote it, who reads it or what it says.
type packet struct {
	id   packetID
	ttl  byte
	kind byte
	tag  routeID
	src  routeID // per-session random address of the sender, to answer along the same path
	dst  routeID // zero when it must be flooded
	body []byte
}

const packetHead = 16 + 1 + 1 + 8 + 8 + 8

func (p *packet) encode() []byte {
	out := make([]byte, 0, packetHead+len(p.body))
	out = append(out, p.id[:]...)
	out = append(out, p.ttl, p.kind)
	out = append(out, p.tag[:]...)
	out = append(out, p.src[:]...)
	out = append(out, p.dst[:]...)
	return append(out, p.body...)
}

func decodePacket(b []byte) (*packet, bool) {
	if len(b) < packetHead || len(b) > packetHead+maxPacketBody {
		return nil, false
	}
	p := &packet{ttl: b[16], kind: b[17], body: b[packetHead:]}
	copy(p.id[:], b)
	copy(p.tag[:], b[18:])
	copy(p.src[:], b[26:])
	copy(p.dst[:], b[34:])
	return p, true
}

// Endpoint is one way to reach someone.
type Endpoint struct {
	Kind string `json:"kind"`
	Addr string `json:"addr"`
}

// Target is someone we want to be linked with.
type Target struct {
	User   string
	Device string // empty when we do not know their devices yet
	Points []Endpoint
	Prio   int // higher first
}

// NodeConfig connects the network layer with the rest of the app.
type NodeConfig struct {
	ID       *Identity
	Device   string
	DialTor  func(ctx context.Context, addr string) (net.Conn, error)
	DialBT   func(ctx context.Context, addr string, channel int) (net.Conn, error)
	RouteAll func() bool // everything that leaves the local network must use Tor
	Relay    func() bool // carry other people's packets
	Allow    func(user string) bool
	Targets  func() []Target
	OnLink   func(l *Link)
	OnUnlink func(l *Link)
	OnFrame  func(l *Link, typ byte, data []byte)
	OnPacket func(l *Link, p *packet)
}

type route struct {
	link *Link
	at   time.Time
}

type cached struct {
	data []byte
	at   time.Time
}

type want struct {
	from []*Link // who announced it
	due  time.Time
}

type dialState struct {
	next   time.Time
	fails  int
	cancel context.CancelFunc
}

// Node keeps the links with other people and moves packets across the mesh.
type Node struct {
	cfg    NodeConfig
	self   string // our address
	mask   []byte // see maskNow
	maskAt time.Time
	rid    routeID // how packets come back to us; a new one from time to time
	rid0   routeID // the one before, still good
	ridAt  time.Time

	mu     sync.Mutex
	links  map[string][]*Link
	seen   map[packetID]time.Time
	cache  map[packetID]*cached
	kept   int // bytes in cache
	wants  map[packetID]*want
	routes map[routeID]route
	dials  map[string]*dialState
	nDial  int
	ln     net.Listener
	ctx    context.Context
	stop   context.CancelFunc
	wake   chan struct{}
	wg     sync.WaitGroup

	sent, saved int // whole packets sent, and announced instead
}

func newNode(cfg NodeConfig) *Node {
	n := &Node{cfg: cfg, self: address(cfg.ID.ID, cfg.Device), links: map[string][]*Link{}, seen: map[packetID]time.Time{},
		cache: map[packetID]*cached{}, wants: map[packetID]*want{}, routes: map[routeID]route{}, dials: map[string]*dialState{}, wake: make(chan struct{}, 1)}
	copy(n.rid[:], randBytes(8))
	n.ridAt = time.Now()
	n.ctx, n.stop = context.WithCancel(context.Background())
	return n
}

// listen opens the door other people's nodes knock on. It prefers the given port and takes any free
// one when it is busy.
func (n *Node) listen(host string, port int) (int, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		if ln, err = net.Listen("tcp", net.JoinHostPort(host, "0")); err != nil {
			return 0, err
		}
	}
	n.mu.Lock()
	n.ln = ln
	n.mu.Unlock()
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		gate := make(chan struct{}, 24) // handshakes at a time
		for {
			c, err := ln.Accept()
			if err != nil {
				if n.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(100 * time.Millisecond)
				continue
			}
			select {
			case gate <- struct{}{}:
				go func() {
					defer func() { <-gate }()
					n.Accept(c, inboundKind(c), "")
				}()
			default:
				_ = c.Close()
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

// awake puts things back after the system froze the app for a while, as phones do: the door may be gone,
// and links that look fine may be dead. It gives the port of the door.
func (n *Node) awake(host string) int {
	n.mu.Lock()
	ln := n.ln
	// A dial started on the old network must not occupy a slot until its
	// timeout or put the contact into backoff on the new network.
	for _, d := range n.dials {
		if d.cancel != nil {
			d.cancel()
		}
	}
	var all []*Link
	for _, list := range n.links {
		all = append(all, list...)
	}
	n.mu.Unlock()
	if ln == nil || n.ctx.Err() != nil {
		return 0
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second); err == nil {
		_ = c.Close()
	} else {
		_ = ln.Close()
		if p, err := n.listen(host, port); err == nil {
			port = p
		}
	}
	for _, l := range all {
		wait := 3 * time.Second
		if l.Kind == KindTor {
			wait = 9 * time.Second
		}
		asked := time.Now().UnixMilli()
		l.Send(prioHigh, frPing, nil)
		time.AfterFunc(wait, func() {
			if l.lastRecv.Load() < asked {
				l.Close()
				n.poke()
			}
		})
	}
	n.RetryAll()
	return port
}

func inboundKind(c net.Conn) string {
	host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	ip := net.ParseIP(host)
	switch {
	case ip == nil:
		return KindNet
	case ip.IsLoopback():
		return KindTor // the onion service hands connections over from this PC
	case ip.IsPrivate() || ip.IsLinkLocalUnicast():
		return KindLAN
	}
	return KindNet
}

func (n *Node) start() {
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-n.ctx.Done():
				return
			case <-tick.C:
			case <-n.wake:
			}
			n.dialRound()
			n.sweep()
		}
	}()
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		tick := time.NewTicker(beatEvery)
		defer tick.Stop()
		for {
			select {
			case <-n.ctx.Done():
				return
			case <-tick.C:
				n.beat()
			}
		}
	}()
}

func (n *Node) close() {
	n.stop()
	n.mu.Lock()
	if n.ln != nil {
		_ = n.ln.Close()
	}
	var all []*Link
	for _, list := range n.links {
		all = append(all, list...)
	}
	n.mu.Unlock()
	var wg sync.WaitGroup
	for _, l := range all {
		wg.Add(1)
		go func(l *Link) { defer wg.Done(); l.flushClose(400 * time.Millisecond) }(l)
	}
	wg.Wait()
	n.wg.Wait()
}

func (n *Node) name() routeID {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.rid
}

func (n *Node) isName(id routeID) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return id == n.rid || id == n.rid0 && id != routeID{}
}

// maskNow lets the neighbours around know that two links lead to the same device. It says nothing
// else, and there is a new one soon after no neighbour is left to compare it.
func (n *Node) maskNow() []byte {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, list := range n.links {
		if list[0].neighbour() && len(n.mask) > 0 {
			return n.mask
		}
	}
	if now := time.Now(); now.Sub(n.maskAt) > 5*time.Minute {
		n.mask, n.maskAt = randBytes(8), now
	}
	return n.mask
}

func (n *Node) sweep() {
	now := time.Now()
	n.mu.Lock()
	defer n.mu.Unlock()
	if now.Sub(n.ridAt) > ridFor { // whoever carries our packets cannot follow us for long
		n.rid0, n.ridAt = n.rid, now
		copy(n.rid[:], randBytes(8))
	}
	for id, at := range n.seen {
		if now.Sub(at) > seenFor {
			delete(n.seen, id)
		}
	}
	for id, r := range n.routes {
		if now.Sub(r.at) > routeFor || r.link.Closed() {
			delete(n.routes, id)
		}
	}
	for id, c := range n.cache {
		if now.Sub(c.at) > cacheFor {
			n.kept -= len(c.data)
			delete(n.cache, id)
		}
	}
}

// Accept runs the handshake on an incoming connection and keeps the link.
func (n *Node) Accept(c net.Conn, kind, addr string) {
	near := (kind == KindLAN || kind == KindBT) && n.cfg.Relay != nil && n.cfg.Relay()
	l, err := handshake(n.ctx, c, handshakeConfig{id: n.cfg.ID, device: n.cfg.Device, kind: kind, neighbours: near, mask: n.maskNow()})
	if err != nil {
		_ = c.Close()
		return
	}
	l.Addr = addr
	if l.Addr == "" {
		l.Addr = c.RemoteAddr().String()
	}
	n.adopt(l)
}

// Connect dials one endpoint. With an empty user it becomes a neighbour: neither side says who it is.
func (n *Node) Connect(ctx context.Context, user string, ep Endpoint) (*Link, error) {
	c, err := n.dial(ctx, ep)
	if err != nil {
		return nil, err
	}
	return n.Greet(ctx, c, user, ep)
}

// Greet starts a link over a connection that is already open.
func (n *Node) Greet(ctx context.Context, c net.Conn, user string, ep Endpoint) (*Link, error) {
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	l, err := handshake(ctx, c, handshakeConfig{id: n.cfg.ID, device: n.cfg.Device, kind: ep.Kind, initiator: true, expect: user, mask: n.maskNow()})
	if !stop() || ctx.Err() != nil {
		_ = c.Close()
		return nil, ctx.Err()
	}
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	l.Addr = ep.Addr
	if !n.adopt(l) {
		return nil, errClosed
	}
	return l, nil
}

func (n *Node) dial(ctx context.Context, ep Endpoint) (net.Conn, error) {
	var d net.Dialer
	switch ep.Kind {
	case KindTor:
		if n.cfg.DialTor == nil {
			return nil, errors.New("tor_off")
		}
		return n.cfg.DialTor(ctx, ep.Addr)
	case KindNet:
		if n.cfg.RouteAll != nil && n.cfg.RouteAll() {
			if n.cfg.DialTor == nil {
				return nil, errors.New("tor_off")
			}
			return n.cfg.DialTor(ctx, ep.Addr)
		}
		return d.DialContext(ctx, "tcp", ep.Addr)
	case KindLAN:
		return d.DialContext(ctx, "tcp", ep.Addr)
	case KindBT:
		mac, ch, ok := strings.Cut(ep.Addr, "|")
		channel, err := strconv.Atoi(ch)
		if !ok || err != nil || n.cfg.DialBT == nil {
			return nil, errors.New("bluetooth_off")
		}
		return n.cfg.DialBT(ctx, mac, channel)
	}
	return nil, errors.New("unknown_transport")
}

func dialTimeout(kind string, fails int) time.Duration {
	switch kind {
	case KindLAN:
		return 6 * time.Second
	case KindNet:
		return 10 * time.Second
	case KindBT:
		return 20 * time.Second
	}
	if fails < 3 { // Tor may be working with an address from before; asking again is faster
		return time.Duration(15+8*fails) * time.Second
	}
	return 75 * time.Second
}

// adopt registers a fresh link and starts its loops.
func (n *Node) adopt(l *Link) bool {
	near := l.neighbour()
	if !near && n.cfg.Allow != nil && !n.cfg.Allow(l.Peer) {
		l.Close()
		return false
	}
	n.mu.Lock()
	total, around := 0, 0
	for _, list := range n.links {
		total += len(list)
		if list[0].neighbour() {
			around++
		}
	}
	if near && l.Mask == string(n.mask) { // ourselves: in another network somebody else has our address
		n.mu.Unlock()
		l.Close()
		return false
	}
	if near && l.Mask != "" { // the same neighbour twice: only the faster way stays
		for _, list := range n.links {
			if o := list[0]; o.neighbour() && o.Mask == l.Mask && !o.Closed() {
				if kindRank(l.Kind) < kindRank(o.Kind) || l.Kind == o.Kind && !again(l, o) {
					n.mu.Unlock()
					l.Close()
					return false
				}
				defer o.Close()
			}
		}
	}
	if n.ctx.Err() != nil || total >= maxLinks && len(n.links[l.Peer]) == 0 || near && around >= maxNeighbours {
		n.mu.Unlock()
		l.Close()
		return false
	}
	n.links[l.Peer] = append(n.links[l.Peer], l)
	delete(n.dials, l.Peer)
	delete(n.dials, l.at())
	n.mu.Unlock()

	n.wg.Add(2)
	go func() { defer n.wg.Done(); l.writeLoop() }()
	if n.cfg.OnLink != nil && !near {
		n.cfg.OnLink(l)
	}
	go func() {
		defer n.wg.Done()
		l.readLoop(func(typ byte, data []byte) {
			switch typ {
			case frPacket:
				n.onPacket(l, data)
			case frHave, frWant, frPrune:
				n.onTree(l, typ, data)
			default:
				if n.cfg.OnFrame != nil && !near {
					n.cfg.OnFrame(l, typ, data)
				}
			}
		})
		n.drop(l)
	}()
	n.prune(l.at())
	return true
}

func (n *Node) drop(l *Link) {
	n.mu.Lock()
	list := n.links[l.Peer]
	for i, x := range list {
		if x == l {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(n.links, l.Peer)
	} else {
		n.links[l.Peer] = list
	}
	for _, x := range n.links { // the tree may have lost a branch: push again until it settles
		for _, o := range x {
			o.lazy = false
		}
	}
	n.mu.Unlock()
	if n.cfg.OnUnlink != nil && !l.neighbour() {
		n.cfg.OnUnlink(l)
	}
	n.poke()
}

// again is true if a came so much later than b that whoever started it must have lost b. This side may
// take long to notice, for example when the other changed network.
func again(a, b *Link) bool { return a.Since.Sub(b.Since) > 5*time.Second }

func better(a, b *Link, me string) bool {
	if ra, rb := kindRank(a.Kind), kindRank(b.Kind); ra != rb {
		return ra > rb
	}
	if x, y := again(a, b), again(b, a); x != y {
		return x
	}
	// Both sides must pick the same one: the link started by the smaller address wins.
	starter := func(l *Link) string {
		if l.Inbound {
			return l.at()
		}
		return me
	}
	if sa, sb := starter(a), starter(b); sa != sb {
		return sa < sb
	}
	return a.Since.Before(b.Since)
}

// prune leaves a single link per device, the best one. One side does it at once, the other only if
// that did not happen.
func (n *Node) prune(at string) {
	user := userOf(at)
	count := func() (list []*Link) {
		for _, l := range n.links[user] {
			if l.at() == at {
				list = append(list, l)
			}
		}
		return
	}
	n.mu.Lock()
	many := len(count()) > 1
	n.mu.Unlock()
	if !many {
		return
	}
	wait := 2 * time.Second
	if n.self > at {
		wait = 25 * time.Second
	}
	time.AfterFunc(wait, func() {
		n.mu.Lock()
		list := count()
		best := n.linkLocked(at)
		n.mu.Unlock()
		for _, l := range list {
			if l != best {
				l.flushClose(time.Second)
			}
		}
	})
}

// LinkTo returns the best open link with someone, or with one of their devices, or nil.
func (n *Node) LinkTo(at string) *Link {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.linkLocked(at)
}

func (n *Node) linkLocked(at string) *Link {
	var best *Link
	dev := deviceOf(at)
	for _, l := range n.links[userOf(at)] {
		if !l.Closed() && (dev == "" || l.Device == dev) && (best == nil || better(l, best, n.self)) {
			best = l
		}
	}
	return best
}

// LinksTo returns the best link with each connected device of a person.
func (n *Node) LinksTo(user string) (out []*Link) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.linksLocked(user)
}

func (n *Node) linksLocked(user string) (out []*Link) {
	for _, l := range n.links[user] {
		if n.linkLocked(l.at()) == l {
			out = append(out, l)
		}
	}
	return out
}

// Links returns the best link with every device of every person connected right now.
func (n *Node) Links() []*Link { return n.roads(false) }

func (n *Node) roads(neighbours bool) []*Link {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]*Link, 0, len(n.links))
	for u, list := range n.links {
		if len(list) > 0 && list[0].neighbour() {
			if neighbours && !list[0].Closed() {
				out = append(out, list[0])
			}
			continue
		}
		out = append(out, n.linksLocked(u)...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at() < out[j].at() })
	return out
}

// Neighbours counts the links where nobody said who they are.
func (n *Node) Neighbours() (count int) {
	for _, l := range n.roads(true) {
		if l.neighbour() {
			count++
		}
	}
	return count
}

// nearTo tells whether a neighbour is already linked with us from that place. Their announced names
// change every few minutes, so the name alone would link the same one again and again.
func (n *Node) nearTo(ep Endpoint) bool {
	place := func(addr string) string {
		if mac, _, ok := strings.Cut(addr, "|"); ok {
			return mac
		}
		if host, _, err := net.SplitHostPort(addr); err == nil {
			return host
		}
		return addr
	}
	for _, l := range n.roads(true) {
		if l.neighbour() && l.Kind == ep.Kind && place(l.Addr) == place(ep.Addr) {
			return true
		}
	}
	return false
}

// closeNeighbours is for when this node stops carrying packets for others.
func (n *Node) closeNeighbours() {
	for _, l := range n.roads(true) {
		if l.neighbour() {
			l.Close()
		}
	}
}

func (n *Node) dropUser(user string) {
	n.mu.Lock()
	list := append([]*Link{}, n.links[user]...)
	n.mu.Unlock()
	for _, l := range list {
		l.Close()
	}
}

// ---------------------------------------------------------------------------
// Dialing
// ---------------------------------------------------------------------------

func (n *Node) poke() {
	select {
	case n.wake <- struct{}{}:
	default:
	}
}

// Retry forgets past failures with someone, because there is news that they are around.
func (n *Node) Retry(user string) {
	n.mu.Lock()
	for at, d := range n.dials {
		if userOf(at) == user && d.cancel == nil {
			delete(n.dials, at)
		}
	}
	n.mu.Unlock()
	n.poke()
}

func (n *Node) RetryAll() {
	n.mu.Lock()
	for u, d := range n.dials {
		if d.cancel == nil {
			delete(n.dials, u)
		}
	}
	n.mu.Unlock()
	n.poke()
}

func backoff(fails int) time.Duration {
	steps := []time.Duration{3 * time.Second, 6 * time.Second, 15 * time.Second, 40 * time.Second, 90 * time.Second, 3 * time.Minute, 6 * time.Minute, 10 * time.Minute}
	d := steps[min(fails, len(steps)-1)]
	return d + time.Duration(rand.Int63n(int64(d)/3+1))
}

func (n *Node) dialRound() {
	if n.cfg.Targets == nil {
		return
	}
	targets := n.cfg.Targets()
	sort.SliceStable(targets, func(i, j int) bool { return targets[i].Prio > targets[j].Prio })
	now := time.Now()
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, t := range targets {
		if n.nDial >= maxDials || n.ctx.Err() != nil {
			return
		}
		at := address(t.User, t.Device)
		if at == n.self || at == n.cfg.ID.ID {
			continue
		}
		points := t.Points
		if l := n.linkLocked(at); l != nil { // only worth it for a better road
			points = nil
			for _, p := range t.Points {
				if kindRank(p.Kind) > kindRank(l.Kind) && p.Kind != KindBT {
					points = append(points, p)
				}
			}
		}
		if len(points) == 0 {
			continue
		}
		d := n.dials[at]
		if d == nil {
			d = &dialState{}
			n.dials[at] = d
		}
		if d.cancel != nil || now.Before(d.next) {
			continue
		}
		ctx, cancel := context.WithCancel(n.ctx)
		d.cancel = cancel
		n.nDial++
		n.wg.Add(1)
		go n.dialTarget(ctx, at, points, d)
	}
}

// Trace is only set by test builds.
var Trace func(format string, args ...any)

func trace(format string, args ...any) {
	if Trace != nil {
		Trace(format, args...)
	}
}

func (n *Node) dialTarget(ctx context.Context, at string, points []Endpoint, d *dialState) {
	defer n.wg.Done()
	user := userOf(at)
	sort.SliceStable(points, func(i, j int) bool { return kindRank(points[i].Kind) > kindRank(points[j].Kind) })
	n.mu.Lock()
	fails := d.fails
	n.mu.Unlock()
	ok := false
	for _, p := range points {
		attempt, cancel := context.WithTimeout(ctx, dialTimeout(p.Kind, fails))
		began := time.Now()
		_, err := n.Connect(attempt, user, p)
		cancel()
		trace("dial %s %s: %v after %v", user[:4], p.Kind, err, time.Since(began).Round(time.Millisecond))
		if err == nil || ctx.Err() != nil {
			ok = true
			break
		}
	}
	n.mu.Lock()
	n.nDial--
	interrupted := ctx.Err() != nil
	d.cancel()
	d.cancel = nil
	n.poke() // let the next waiting contact use the freed slot
	if n.dials[at] != d {
		n.mu.Unlock()
		return
	}
	if ok || interrupted {
		delete(n.dials, at)
	} else {
		d.next = time.Now().Add(backoff(d.fails))
		d.fails++
		if n.linkLocked(at) != nil {
			d.next = time.Now().Add(4 * time.Minute)
		}
	}
	n.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Mesh
// ---------------------------------------------------------------------------

func (n *Node) markSeen(id packetID) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if _, ok := n.seen[id]; ok {
		return false
	}
	if len(n.seen) > 60000 {
		n.seen = map[packetID]time.Time{}
	}
	n.seen[id] = time.Now()
	return true
}

// launch sends a packet of ours into the mesh. With a known destination it goes straight there.
func (n *Node) launch(kind byte, tag, dst routeID, body []byte) bool {
	if len(body) > maxPacketBody {
		return false
	}
	p := &packet{ttl: packetTTL + byte(rand.Intn(2)), kind: kind, tag: tag, src: n.name(), dst: dst, body: body}
	copy(p.id[:], randBytes(16))
	n.markSeen(p.id)
	return n.forward(p, nil)
}

func (n *Node) forward(p *packet, from *Link) bool {
	data := p.encode()
	if p.dst != (routeID{}) {
		n.mu.Lock()
		r, ok := n.routes[p.dst]
		n.mu.Unlock()
		if ok && r.link != from && !r.link.Closed() && time.Since(r.at) < routeFor {
			return r.link.Send(prioNormal, frPacket, data)
		}
	}
	roads := n.roads(true)
	n.mu.Lock()
	if n.cache[p.id] == nil && n.kept+len(data) < cacheBytes {
		n.cache[p.id] = &cached{data, time.Now()}
		n.kept += len(data)
	}
	push := roads[:0]
	sent := false
	for _, l := range roads {
		if from != nil && l.at() == from.at() {
			continue
		}
		if l.lazy && len(l.haves) < maxAnnounce && n.cache[p.id] != nil {
			l.haves = append(l.haves, p.id)
			n.saved++
			sent = true
			continue
		}
		push = append(push, l)
		n.sent++
	}
	n.mu.Unlock()
	for _, l := range push {
		if l.Send(prioNormal, frPacket, data) {
			sent = true
		}
	}
	return sent
}

func (n *Node) onPacket(l *Link, data []byte) {
	p, ok := decodePacket(data)
	if !ok {
		return
	}
	if !n.markSeen(p.id) {
		if p.dst == (routeID{}) { // we already had it: this road only needs to announce
			n.mu.Lock()
			first := !l.lazy
			l.lazy = true
			n.mu.Unlock()
			if first {
				l.Send(prioHigh, frPrune, nil)
			}
		}
		return
	}
	n.mu.Lock()
	delete(n.wants, p.id)
	n.routes[p.src] = route{l, time.Now()}
	allowed := l.rate.take(1+float64(len(data))/4096, 150, 900)
	n.mu.Unlock()
	if !allowed {
		return
	}
	if n.cfg.OnPacket != nil {
		n.cfg.OnPacket(l, p)
	}
	if n.isName(p.dst) || p.ttl <= 1 || n.cfg.Relay != nil && !n.cfg.Relay() {
		return
	}
	p.ttl = min(p.ttl, packetTTL+1) - 1
	n.forward(p, l)
}

func splitIDs(data []byte) (out []packetID) {
	for ; len(data) >= 16 && len(out) < maxAnnounce; data = data[16:] {
		out = append(out, packetID(data[:16]))
	}
	return out
}

// onTree handles what keeps the mesh from sending everything twice.
func (n *Node) onTree(l *Link, typ byte, data []byte) {
	switch typ {
	case frPrune:
		n.mu.Lock()
		l.lazy = true
		n.mu.Unlock()
	case frHave:
		n.mu.Lock()
		for _, id := range splitIDs(data) {
			if _, ok := n.seen[id]; ok || len(n.wants) > 5000 {
				continue
			}
			w := n.wants[id]
			if w == nil {
				w = &want{due: time.Now().Add(wantAfter)}
				n.wants[id] = w
			}
			w.from = append(w.from, l)
		}
		n.mu.Unlock()
	case frWant:
		var out [][]byte
		n.mu.Lock()
		l.lazy = false
		for _, id := range splitIDs(data) {
			if c := n.cache[id]; c != nil {
				out = append(out, c.data)
			}
		}
		n.mu.Unlock()
		for _, d := range out {
			l.Send(prioNormal, frPacket, d)
		}
	}
}

// beat announces what was not sent whole, and asks for what did not come by itself.
func (n *Node) beat() {
	type note struct {
		l    *Link
		typ  byte
		data []byte
	}
	var out []note
	now := time.Now()
	n.mu.Lock()
	for _, list := range n.links {
		for _, l := range list {
			if len(l.haves) == 0 {
				continue
			}
			buf := make([]byte, 0, len(l.haves)*16)
			for _, id := range l.haves {
				buf = append(buf, id[:]...)
			}
			l.haves = nil
			out = append(out, note{l, frHave, buf})
		}
	}
	ask := map[*Link][]byte{}
	for id, w := range n.wants {
		if now.Before(w.due) {
			continue
		}
		var l *Link
		for len(w.from) > 0 && l == nil {
			if l = w.from[0]; l.Closed() {
				l = nil
			}
			w.from = w.from[1:]
		}
		if l == nil {
			delete(n.wants, id)
			continue
		}
		l.lazy = false
		ask[l] = append(ask[l], id[:]...)
		w.due = now.Add(2*wantAfter + time.Duration(l.rtt.Load())*time.Millisecond)
	}
	n.mu.Unlock()
	for l, ids := range ask {
		out = append(out, note{l, frWant, ids})
	}
	for _, x := range out {
		x.l.Send(prioHigh, x.typ, x.data)
	}
}

func (n *Node) knowsRoute(dst routeID) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	r, ok := n.routes[dst]
	return ok && !r.link.Closed() && time.Since(r.at) < routeFor
}

func dayNumber(t time.Time) uint64 { return uint64(t.Unix() / 86400) }

func u64(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

// traffic counts packets passed on whole, and those that only had to be announced.
func (n *Node) traffic() (sent, saved int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.sent, n.saved
}
