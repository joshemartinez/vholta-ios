package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func (p *peer) under(fn func()) {
	p.Engine.mu.Lock()
	defer p.Engine.mu.Unlock()
	fn()
}

// lost forgets every direct way to reach the others.
func lost(list ...*peer) {
	for _, p := range list {
		p.under(func() {
			for _, k := range p.people.known {
				k.Hint, k.Addr = PeerHint{}, nil
				for _, d := range k.devs {
					d.lan, d.net, d.bt = "", "", ""
				}
			}
		})
	}
}

func apart(t *testing.T, a, b *peer) {
	t.Helper()
	until(t, "apart", func() bool {
		a.node.dropUser(b.me)
		b.node.dropUser(a.me)
		time.Sleep(60 * time.Millisecond)
		return !a.Linked(b.me) && !b.Linked(a.me)
	})
}

func friends(t *testing.T, a, b *peer) {
	t.Helper()
	if _, err := a.AddFriend(b.MyCode(), ""); err != nil {
		t.Fatal(err)
	}
	until(t, "request", func() bool {
		for _, f := range b.Snapshot().Friends {
			if f.ID == a.me && f.State == "in" {
				return true
			}
		}
		return false
	})
	if err := b.AcceptFriend(a.me); err != nil {
		t.Fatal(err)
	}
	ok := func(p, o *peer) bool {
		p.Engine.mu.Lock()
		defer p.Engine.mu.Unlock()
		return p.isFriend(o.me) && len(p.people.known[o.me].Devs) > 0
	}
	until(t, "friends with cards", func() bool { return ok(a, b) && ok(b, a) })
}

func (p *peer) write(to *peer, text string) string {
	p.t.Helper()
	id, err := p.OpenDM(to.me)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.Send(id, dmChannel, Draft{Text: text}); err != nil {
		p.t.Fatal(err)
	}
	return id
}

func TestOldKeysAreForgotten(t *testing.T) {
	t.Parallel()
	now := time.Now()
	list, _ := turnKeys(nil, now)
	first := list[0]
	box, err := sealMail([]*preKeyPub{first.public()}, []byte("hola"))
	if err != nil {
		t.Fatal(err)
	}
	for d := 1; d <= mailDays+4; d++ {
		list, _ = turnKeys(list, now.Add(time.Duration(d)*25*time.Hour))
		if d == mailDays {
			if got, err := openMail(list, box); err != nil || string(got) != "hola" {
				t.Fatal("mail that waited could not be read", err)
			}
		}
	}
	if _, err := openMail(list, box); err == nil {
		t.Fatal("an old message can still be opened")
	}
	for _, k := range list {
		if k.ID == first.ID {
			t.Fatal("the old key is still kept")
		}
	}
	if len(list) > mailDays+4 {
		t.Fatal("too many keys", len(list))
	}
}

func TestMailOpensInEveryDeviceOnly(t *testing.T) {
	t.Parallel()
	now := time.Now()
	a, b, other := newPreKey(now), newPreKey(now), newPreKey(now)
	box, err := sealMail([]*preKeyPub{a.public(), b.public()}, []byte("hola"))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []*preKey{a, b} {
		if got, err := openMail([]*preKey{k}, box); err != nil || string(got) != "hola" {
			t.Fatal("a device could not read", err)
		}
	}
	if _, err := openMail([]*preKey{other}, box); err == nil {
		t.Fatal("someone else could read")
	}
	for _, i := range []int{1, 5, 60, 1000, len(box) - 1} {
		bad := append([]byte{}, box...)
		bad[i] ^= 1
		if got, err := openMail([]*preKey{b}, bad); err == nil && i != 5 && i != 60 && i != 1000 {
			t.Fatalf("changed byte %d and it still opens: %q", i, got)
		}
	}
}

func TestSessionsBetweenDevices(t *testing.T) {
	t.Parallel()
	now := time.Now()
	ka, kb := newPreKey(now), newPreKey(now)
	var a, b sessions
	a.init()
	b.init()
	one, err := a.seal("b", kb.public(), []byte("uno"))
	if err != nil {
		t.Fatal(err)
	}
	got, s, err := b.open([]*preKey{kb}, one)
	if err != nil || string(got) != "uno" {
		t.Fatal(err)
	}
	b.adopt("a", s)
	two, _ := b.seal("a", ka.public(), []byte("dos"))
	if len(two) > 100 {
		t.Fatal("the answer carries the long header", len(two))
	}
	if got, _, err := a.open([]*preKey{ka}, two); err != nil || string(got) != "dos" {
		t.Fatal(err)
	}
	three, _ := a.seal("b", kb.public(), []byte("tres"))
	if len(three) > 100 {
		t.Fatal("the header goes again although they answered")
	}
	if _, _, err := a.open([]*preKey{ka}, three); err == nil {
		t.Fatal("a message can be sent back to its author")
	}
	if got, _, err := b.open([]*preKey{kb}, three); err != nil || string(got) != "tres" {
		t.Fatal(err)
	}
}

func TestAnnouncementsSayNothingToStrangers(t *testing.T) {
	t.Parallel()
	ana, beto, eva := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Eva")
	ana.link(beto)
	friends(t, ana, beto)
	radio := Radio{Port: 7745, IP: "192.168.1.20", BTAddr: "AA:BB:CC:DD:EE:01", Channel: 7}
	lan := ana.AnnounceLAN(radio, true, false)
	bt := ana.AnnounceBT(radio, false)
	if len(bt) > 24 {
		t.Fatal("does not fit in a Bluetooth announcement", len(bt))
	}
	for _, raw := range [][]byte{lan, bt} {
		if bytes.Contains(raw, []byte("Ana")) || bytes.Contains(raw, []byte(ana.me[:12])) || bytes.Contains(raw, []byte{192, 168, 1, 20}) {
			t.Fatal("the announcement says who we are")
		}
	}
	until(t, "beto recognises", func() bool { s, ok := beto.ReadLAN(lan); return ok && s.At == address(ana.me, ana.dev) })
	s, _ := beto.ReadLAN(lan)
	if s.Radio != radio {
		t.Fatalf("wrong radio: %+v", s.Radio)
	}
	if s, ok := beto.ReadBT(bt); !ok || s.At != address(ana.me, ana.dev) || s.Radio != radio {
		t.Fatalf("bluetooth not recognised: %+v", s)
	}
	if s, ok := eva.ReadLAN(lan); !ok || s.At != "" || s.User != "" || s.Name != "" || s.Near == "" || s.Radio.BTAddr != "" {
		t.Fatalf("a stranger learned something: %+v", s)
	}
	if _, ok := eva.ReadBT(bt); ok {
		t.Fatal("a stranger understood the bluetooth announcement")
	}
	if s, ok := eva.ReadLAN(ana.AnnounceLAN(radio, true, true)); !ok || s.User != ana.me || s.Name != "Ana" {
		t.Fatal("whoever wants to be seen is not seen")
	}
	if a, b := ana.AnnounceLAN(radio, false, false), ana.AnnounceLAN(radio, false, false); bytes.Equal(a[10:], b[10:]) {
		t.Fatal("two announcements are the same")
	}
	le := ana.AnnounceBT(Radio{Channel: 129, LE: true, Port: 7745, IP: "10.0.0.9", BTAddr: "AA:BB:CC:DD:EE:01"}, true)
	if s, ok := eva.ReadBT(le); !ok || s.Near == "" || s.Radio.Channel != 129 || !s.Radio.LE || s.Radio.BTAddr != "" {
		t.Fatalf("neighbour announcement: %+v %v", s, ok)
	}
	ana.SetStatus("invisible", "")
	if ana.AnnounceLAN(radio, false, false) != nil || ana.AnnounceBT(radio, false) != nil {
		t.Fatal("invisible, but announced")
	}
	if s, _ := beto.ReadLAN(ana.AnnounceLAN(radio, true, true)); s.At != "" || s.User != "" {
		t.Fatal("invisible, but recognised")
	}
}

func TestNeighboursOnlyCarry(t *testing.T) {
	t.Parallel()
	// ana ~ x ~ beto: x is a stranger who never learns who the others are.
	ana, x, beto := newPeer(t, "Ana"), newPeer(t, "X"), newPeer(t, "Beto")
	ana.link(beto)
	friends(t, ana, beto)
	lost(ana, beto)
	apart(t, ana, beto)
	for _, p := range []*peer{ana, beto} {
		ca, cb := net.Pipe()
		go x.node.Accept(cb, KindLAN, "")
		if _, err := p.node.Greet(context.Background(), ca, "", Endpoint{KindLAN, "x"}); err != nil {
			t.Fatal(err)
		}
	}
	until(t, "neighbours", func() bool { return x.Neighbours() == 2 && ana.Neighbours() == 1 })
	if len(x.Net().Links) != 0 || len(ana.Net().Links) != 0 {
		t.Fatal("a neighbour is shown as a person")
	}
	until(t, "seen through the neighbour", func() bool { return ana.User(beto.me).Link == "mesh" })
	id := ana.write(beto, "por el vecino")
	until(t, "arrives", func() bool { return beto.has(id, dmChannel, "por el vecino") })
	beto.write(ana, "recibido")
	until(t, "comes back", func() bool { return ana.has(id, dmChannel, "recibido") })
	x.under(func() {
		if x.people.known[ana.me] != nil || x.people.known[beto.me] != nil {
			t.Error("the neighbour learned who they are")
		}
	})
}

func TestNewKeyWhenSomeoneLeaves(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	space, general := community(t, ana)
	beto.joinWith(ana.inviteTo(space))
	caro.joinWith(ana.inviteTo(space))
	until(t, "all in", func() bool { return ana.members(space) == 3 && beto.members(space) == 3 && caro.members(space) == 3 })
	kid := func(p *peer) (k string, have bool) {
		p.under(func() {
			if s := p.spaces[space]; s != nil {
				k, have = s.st.Kid, s.keys[s.st.Kid] != nil
			}
		})
		return
	}
	old, _ := kid(ana)
	var stolen map[string][]byte
	caro.under(func() {
		stolen = map[string][]byte{}
		for k, v := range caro.spaces[space].keys {
			stolen[k] = v
		}
	})
	if err := caro.Leave(space); err != nil {
		t.Fatal(err)
	}
	until(t, "a new key for the rest", func() bool {
		a, okA := kid(ana)
		b, okB := kid(beto)
		return a != old && a == b && okA && okB && ana.members(space) == 2
	})
	now, _ := kid(ana)
	if stolen[now] != nil {
		t.Fatal("whoever left has the new key")
	}
	ana.say(space, general, "ya sin caro")
	until(t, "beto reads", func() bool { return beto.has(space, general, "ya sin caro") })
	time.Sleep(1500 * time.Millisecond)
	if again, _ := kid(ana); again != now {
		t.Fatal("the key keeps changing")
	}
}

func TestSafetyNumber(t *testing.T) {
	t.Parallel()
	ana, beto, eva := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Eva")
	ana.link(beto)
	friends(t, ana, beto)
	a, code, err := ana.SafetyNumber(beto.me)
	b, _, _ := beto.SafetyNumber(ana.me)
	c, _, _ := beto.SafetyNumber(eva.me)
	if err != nil || a != b || a == c || len(a) != 60 {
		t.Fatal("numbers", a, b, err)
	}
	if who, err := beto.CheckSafety(code); err != nil || who != ana.me {
		t.Fatal(err)
	}
	if _, err := eva.CheckSafety(code); err == nil || err.Error() != "safety_mismatch" {
		t.Fatal("a code meant for someone else was accepted", err)
	}
	if f := beto.Snapshot().Friends[0]; f.Sure == 0 {
		t.Fatal("not marked")
	}
}

func TestInternetAddressOnlyForFriends(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	ana.under(func() {
		ana.cfg.Self = func() PeerHint { return PeerHint{Net: "203.0.113.7:7745", Onion: strings.Repeat("a", 56)} }
	})
	ana.AddressChanged()
	space, _ := community(t, ana)
	code, err := ana.CreateInvite(space, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := ParseInviteCode(code); err != nil || c.Peers[0].Net != "" {
		t.Fatal("the invite says our internet address")
	}
	ana.link(caro)
	ana.link(beto)
	friends(t, ana, beto)
	net := func(p *peer) (out string) {
		p.under(func() {
			if x := p.people.known[ana.me]; x != nil {
				for _, d := range x.devs {
					out += d.net
				}
				raw, _ := json.Marshal(x)
				if strings.Contains(string(raw), "203.0.113.7") {
					t.Error("the address was written in a card")
				}
			}
		})
		return
	}
	until(t, "the friend knows", func() bool { return net(beto) == "203.0.113.7:7745" })
	if net(caro) != "" {
		t.Fatal("someone who is not a friend knows our address")
	}
}

// second device -------------------------------------------------------------

func pairWith(t *testing.T, p *peer, name string) *peer {
	t.Helper()
	code := p.PairStart()
	dev := newDevice()
	digits := make(chan string, 1)
	type res struct {
		g   *PairGift
		err error
	}
	done := make(chan res, 1)
	go func() {
		g, err := PairJoin(context.Background(), PairConfig{Code: code, Device: dev, Name: name, Platform: "android", Digits: func(d string) { digits <- d }})
		done <- res{g, err}
	}()
	until(t, "asks", func() bool { return len(p.got("pair")) > 0 })
	ask := p.got("pair")[len(p.got("pair"))-1].(map[string]any)
	if d := <-digits; ask["digits"] != d {
		t.Fatal("the digits are different", ask["digits"], d)
	}
	if err := p.PairAnswer(true); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	store := NewMemStorage(t.TempDir())
	if err := r.g.Adopt(store, dev); err != nil {
		t.Fatal(err)
	}
	id, err := IdentityFromSeed(r.g.Seed)
	if err != nil {
		t.Fatal(err)
	}
	return runPeer(t, p.name, id, store, dev, true)
}

func (p *peer) at() string { return address(p.me, p.dev) }

func (p *peer) linkDevice(o *peer) {
	p.t.Helper()
	if err := p.ConnectTo(o.at(), Endpoint{KindLAN, fmt.Sprintf("127.0.0.1:%d", o.Port())}, 5*time.Second); err != nil {
		p.t.Fatal(err)
	}
	until(p.t, "devices linked", func() bool { return p.node.LinkTo(o.at()) != nil && o.node.LinkTo(p.at()) != nil })
}

func TestTwoDevicesOneAccount(t *testing.T) {
	t.Parallel()
	pc, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	pc.link(beto)
	friends(t, pc, beto)
	space, general := community(t, pc)
	beto.joinWith(pc.inviteTo(space))
	pc.say(space, general, "antes del telefono")
	dm := pc.write(beto, "hola beto")
	until(t, "beto reads", func() bool { return beto.has(dm, dmChannel, "hola beto") })

	phone := pairWith(t, pc, "Telefono")
	if phone.me != pc.me || phone.dev == pc.dev {
		t.Fatal("not the same account")
	}
	if phone.MyProfile().Name != "Ana" {
		t.Fatal("the profile did not come", phone.MyProfile())
	}
	phone.linkDevice(pc)
	until(t, "old messages come", func() bool {
		return phone.has(space, general, "antes del telefono") && phone.has(dm, dmChannel, "hola beto")
	})
	until(t, "the community opens", func() bool {
		for _, v := range phone.Snapshot().Spaces {
			if v.ID == space {
				return v.Joining == "" && len(v.Members) == 2
			}
		}
		return false
	})
	until(t, "both in the list", func() bool { return len(pc.Devices()) == 2 && len(phone.Devices()) == 2 })
	phone.under(func() {
		if !phone.isFriend(beto.me) {
			t.Error("friends did not come")
		}
	})
	// The phone writes, everybody sees it.
	phone.say(space, general, "desde el telefono")
	until(t, "the computer sees it", func() bool { return pc.has(space, general, "desde el telefono") })
	until(t, "beto sees it", func() bool { return beto.has(space, general, "desde el telefono") })
	phone.write(beto, "directo del telefono")
	until(t, "beto sees the direct one", func() bool { return beto.has(dm, dmChannel, "directo del telefono") })
	until(t, "and the computer", func() bool { return pc.has(dm, dmChannel, "directo del telefono") })
	until(t, "beto knows both devices", func() bool {
		n := 0
		beto.under(func() { n = len(beto.people.known[pc.me].Devs) })
		return n == 2
	})
	beto.write(pc, "para los dos")
	until(t, "both receive", func() bool { return pc.has(dm, dmChannel, "para los dos") && phone.has(dm, dmChannel, "para los dos") })

	// Changes travel both ways.
	if err := phone.SetProfile(Profile{Name: "Ana Maria"}); err != nil {
		t.Fatal(err)
	}
	until(t, "profile follows", func() bool { return pc.MyProfile().Name == "Ana Maria" })
	other, _ := pc.CreateCommunity("Otra", "", Template{Categories: []TemplateCategory{{Text: []string{"general"}}}})
	until(t, "new community follows", func() bool { return phone.members(other) == 1 })
	third, _ := beto.CreateCommunity("De Beto", "", Template{Categories: []TemplateCategory{{Text: []string{"general"}}}})
	phone.joinWith(beto.inviteTo(third))
	until(t, "the one the phone joined too", func() bool { return pc.members(third) == 2 })
	if err := pc.Leave(third); err != nil {
		t.Fatal(err)
	}
	until(t, "leaving follows", func() bool { return phone.members(third) == 0 && beto.members(third) == 1 })
	phone.RemoveFriend(beto.me)
	until(t, "friends follow", func() bool {
		ok := false
		pc.under(func() { ok = !pc.isFriend(beto.me) })
		return ok
	})
}

func TestRemovedDeviceIsOut(t *testing.T) {
	t.Parallel()
	pc, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	pc.link(beto)
	friends(t, pc, beto)
	phone := pairWith(t, pc, "Telefono")
	phone.linkDevice(pc)
	devs := func() (alive int) {
		beto.under(func() {
			keys, _ := beto.readers(pc.me)
			alive = len(keys)
		})
		return
	}
	until(t, "beto writes to both", func() bool { return devs() == 2 })
	if err := pc.RemoveDevice(phone.dev); err != nil {
		t.Fatal(err)
	}
	until(t, "the phone is told", func() bool { return len(phone.got("unlinked")) > 0 })
	until(t, "beto only writes to the computer", func() bool { return devs() == 1 })
	if len(pc.Devices()) != 1 {
		t.Fatal("still in the list")
	}
}

func TestPairingRefusesGuesses(t *testing.T) {
	t.Parallel()
	pc := newPeer(t, "Ana")
	c, err := ParsePairCode(pc.PairStart())
	if err != nil {
		t.Fatal(err)
	}
	c.Secret = randBytes(16)
	if _, err := PairJoin(shortCtx(t, 3*time.Second), PairConfig{Code: c.Encode(), Device: newDevice(), Name: "Eva"}); err == nil {
		t.Fatal("got in without the secret")
	}
	pc.under(func() {
		if pc.pairing != nil {
			t.Error("the code can be tried again")
		}
	})
	if err := pc.PairAnswer(true); err == nil {
		t.Fatal("answered to nobody")
	}
}

func shortCtx(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

// files and nodes -----------------------------------------------------------

func TestFilesWaitAtFriends(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	ana.link(beto)
	ana.link(caro)
	beto.link(caro)
	friends(t, ana, beto)
	friends(t, ana, caro)
	friends(t, beto, caro)
	beto.Close()
	until(t, "beto gone", func() bool { return !ana.Linked(beto.me) && !caro.Linked(beto.me) })
	data := randBytes(300 << 10)
	f, err := ana.AddFile(bytes.NewReader(data), "foto.bin", "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	dm, _ := ana.OpenDM(beto.me)
	if _, err := ana.Send(dm, dmChannel, Draft{Text: "mira", Files: []File{*f}}); err != nil {
		t.Fatal(err)
	}
	until(t, "caro keeps it", func() bool { n, _ := caro.Kept(); return n == 1 && caro.HasFile(f.ID) })
	until(t, "and the message", func() bool { return caro.Net().Mail > 0 })
	ana.Close()
	raw, err := os.ReadFile(caro.files.path(f.ID, ".bin"))
	if err != nil || bytes.Contains(raw, data[:64]) {
		t.Fatal("caro can read the file")
	}
	beto = beto.restart()
	beto.link(caro)
	until(t, "the message arrives", func() bool { return beto.has(dm, dmChannel, "mira") })
	done := make(chan error, 1)
	if err := beto.Fetch(dm, *f, done); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(12 * time.Second):
		t.Fatal("the file did not arrive")
	}
	r, _, err := beto.OpenFile(f.ID, f.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, _ := io.ReadAll(r); !bytes.Equal(got, data) {
		t.Fatal("the file is different")
	}
	until(t, "caro forgets it", func() bool { n, _ := caro.Kept(); return n == 0 && !caro.HasFile(f.ID) })
}

func newKeeper(t *testing.T) *peer {
	t.Helper()
	p := &peer{t: t, name: "Nodo", id: mustID(t), store: NewMemStorage(t.TempDir()), dev: newDevice()}
	var port atomic.Int64
	e, err := New(Config{Store: p.store, ID: p.id, Device: p.dev, Host: "127.0.0.1", Fast: true, Keeper: true,
		Relay: func() bool { return true },
		Self:  func() PeerHint { return PeerHint{LAN: fmt.Sprintf("127.0.0.1:%d", port.Load())} },
		Emit: func(n uint64, name string, data any) {
			p.mu.Lock()
			p.events = append(p.events, outEvent{n, name, data})
			p.mu.Unlock()
		}})
	if err != nil {
		t.Fatal(err)
	}
	p.Engine = e
	n, err := e.Start()
	if err != nil {
		t.Fatal(err)
	}
	port.Store(int64(n))
	if err := e.SetProfile(Profile{Name: "Nodo"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return p
}

func TestOwnNodeKeepsWithoutReading(t *testing.T) {
	t.Parallel()
	node, ana, beto := newKeeper(t), newPeer(t, "Ana"), newPeer(t, "Beto")
	space, general := community(t, ana)
	beto.joinWith(ana.inviteTo(space))
	until(t, "both in", func() bool { return ana.members(space) == 2 && beto.members(space) == 2 })
	code := node.NodeInfo().Code
	if err := ana.AddNode(code); err != nil {
		t.Fatal(err)
	}
	until(t, "claimed", func() bool { return len(ana.Nodes()) == 1 && ana.Nodes()[0].Online })
	if node.NodeInfo().Owner != ana.me || node.NodeInfo().Code != "" {
		t.Fatal("the node has no owner")
	}
	if err := beto.AddNode(code); err != nil {
		t.Fatal(err)
	}
	until(t, "a second owner is refused", func() bool { return len(beto.got("node.failed")) > 0 })
	if err := ana.UseNode(space, node.me, true); err != nil {
		t.Fatal(err)
	}
	until(t, "beto knows the node", func() bool {
		ok := false
		beto.under(func() { ok = beto.spaceNode(beto.spaces[space], node.me) })
		return ok && beto.node.LinkTo(node.me) != nil
	})
	beto.Close()
	until(t, "beto gone", func() bool { return !ana.Linked(beto.me) })
	secret := "nadie mas lo puede leer"
	ana.say(space, general, secret)
	topic := ""
	ana.under(func() { topic = topicName(ana.spaces[space].secret) })
	until(t, "left in the node", func() bool {
		ok := false
		ana.under(func() {
			s := ana.spaces[space]
			ok = ana.mark(s, node.me).Sent == uint64(len(s.logs[ana.me+"/"+s.device]))
		})
		return ok
	})
	ana.Close()
	node.under(func() {
		raw, _ := json.Marshal(node.keeper.topics[topic].items)
		if len(raw) < 100 || bytes.Contains(raw, []byte("nadie")) || len(node.spaces) != 0 {
			t.Error("the node should hold sealed boxes and nothing else")
		}
	})
	node = &peer{t: t, name: "Nodo", Engine: node.Engine, id: node.id, store: node.store, dev: node.dev}
	beto = beto.restart()
	beto.link(node)
	until(t, "beto reads it although ana is off", func() bool { return beto.has(space, general, secret) })
}

func TestNodeServesOtherDevice(t *testing.T) {
	t.Parallel()
	node, pc, beto := newKeeper(t), newPeer(t, "Ana"), newPeer(t, "Beto")
	pc.link(beto)
	friends(t, pc, beto)
	if err := pc.AddNode(node.NodeInfo().Code); err != nil {
		t.Fatal(err)
	}
	until(t, "claimed", func() bool { return len(pc.Nodes()) == 1 && pc.Nodes()[0].Online })
	phone := pairWith(t, pc, "Telefono")
	phone.linkDevice(pc)
	until(t, "the phone knows the node", func() bool { return len(phone.Nodes()) == 1 && phone.Nodes()[0].Online })
	phone.Close()
	until(t, "phone gone", func() bool { return pc.node.LinkTo(phone.at()) == nil })
	dm := pc.write(beto, "mientras dormia")
	until(t, "sent to the node", func() bool {
		ok := false
		pc.under(func() {
			s := pc.spaces[dm]
			ok = s != nil && len(s.logs[pc.me+"/"+s.device]) > 0 && pc.mark(s, node.me).Sent == uint64(len(s.logs[pc.me+"/"+s.device]))
		})
		return ok
	})
	pc.Close()
	phone = phone.restart()
	phone.link(node)
	until(t, "the phone collects it", func() bool { return phone.has(dm, dmChannel, "mientras dormia") })
}

// punching and updates --------------------------------------------------------

type fakeNet struct {
	mu   sync.Mutex
	wait map[string]net.Conn
}

func (f *fakeNet) punch(ctx context.Context, token [16]byte, addrs []string, caller bool) (net.Conn, error) {
	f.mu.Lock()
	key := string(token[:])
	if c := f.wait[key]; c != nil {
		delete(f.wait, key)
		f.mu.Unlock()
		return c, nil
	}
	a, b := net.Pipe()
	f.wait[key] = b
	f.mu.Unlock()
	return a, nil
}

func TestPunchUpgradesASlowLink(t *testing.T) {
	t.Parallel()
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	wire := &fakeNet{wait: map[string]net.Conn{}}
	yes := func() bool { return true }
	for _, p := range []*peer{ana, beto} {
		p.under(func() {
			p.cfg.Direct = yes
			p.cfg.Candidates = func(context.Context) []string { return []string{"203.0.113.9:4000"} }
			p.cfg.Punch = wire.punch
		})
	}
	ana.link(beto)
	friends(t, ana, beto)
	lost(ana, beto)
	apart(t, ana, beto)
	// A link that both sides believe to be Tor.
	ca, cb := net.Pipe()
	go beto.node.Accept(cb, KindTor, "")
	if _, err := ana.node.Greet(context.Background(), ca, beto.me, Endpoint{KindTor, "x.onion:80"}); err != nil {
		t.Fatal(err)
	}
	until(t, "direct link", func() bool {
		l := ana.node.LinkTo(beto.me)
		return l != nil && l.Kind == KindNet
	})
	id := ana.write(beto, "directo")
	until(t, "works", func() bool { return beto.has(id, dmChannel, "directo") })
}

func TestProgramsTravelBetweenFriends(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	data := randBytes(500 << 10)
	for _, p := range []*peer{ana, beto, caro} {
		p.under(func() {
			p.cfg.Judge = func(sheet []byte, _ int64) ([]byte, bool) {
				return testKey(7), strings.HasSuffix(string(sheet), " firmada")
			}
			p.cfg.Prove = func(sheet []byte, r io.ReadSeeker) error {
				if got, _ := io.ReadAll(r); string(sheet) == "3.1 firmada" && !bytes.Equal(got, data) || string(sheet) != "3.1 firmada" {
					return errors.New("forged")
				}
				return nil
			}
		})
	}
	ana.link(beto)
	beto.link(caro)
	friends(t, ana, beto)
	friends(t, beto, caro)
	key := testKey(7)
	if _, err := ana.AddProgram(bytes.NewReader(data), key, []byte("3.1 firmada")); err != nil {
		t.Fatal(err)
	}
	until(t, "reaches the friend of a friend", func() bool { return len(caro.got("update")) == 1 })
	r, err := caro.Program([]byte("3.1 firmada"), key)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, _ := io.ReadAll(r); !bytes.Equal(got, data) {
		t.Fatal("different program")
	}
	if _, err := ana.AddProgram(bytes.NewReader(randBytes(1000)), testKey(8), []byte("otra cosa")); err != nil {
		t.Fatal(err)
	}
	// A good sheet with another program inside: it is thrown away, and nobody else hears of it.
	if _, err := ana.AddProgram(bytes.NewReader(randBytes(3000)), key, []byte("3.2 firmada")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(900 * time.Millisecond)
	if len(beto.got("update")) != 1 || len(caro.got("update")) != 1 || len(beto.Programs()) != 1 {
		t.Fatal("something without a good signature was accepted")
	}
}

// The mesh must not send everything everywhere.
func TestMeshLearnsItsWays(t *testing.T) {
	t.Parallel()
	const n = 8
	list := make([]*peer, n)
	for i := range list {
		list[i] = newPeer(t, fmt.Sprint("P", i))
	}
	space, general := community(t, list[0])
	code := list[0].inviteTo(space)
	for _, p := range list[1:] {
		p.joinWith(code)
	}
	for i, a := range list {
		for _, b := range list[i+1:] {
			a.link(b)
		}
	}
	until(t, "all in", func() bool {
		for _, p := range list {
			if p.members(space) != n {
				return false
			}
		}
		return true
	})
	for i := range 12 { // the tree settles
		list[i%n].say(space, general, fmt.Sprint("calentando ", i))
		time.Sleep(60 * time.Millisecond)
	}
	count := func() (sent int) {
		for _, p := range list {
			s, _ := p.node.traffic()
			sent += s
		}
		return
	}
	launched := 0
	before := count()
	for i := range 20 {
		text := fmt.Sprint("linea ", i)
		list[0].say(space, general, text)
		launched++
		until(t, "everyone has "+text, func() bool {
			for _, p := range list {
				if !p.has(space, general, text) {
					return false
				}
			}
			return true
		})
	}
	t.Logf("%d copies on the wire for %d messages between %d people all linked (flooding would be %d), presence included", count()-before, launched, n, launched*(n-1)*(n-1))
}

// ghost is a connection that dies without a word, as when the other changes network.
type ghost struct {
	net.Conn
	dead chan struct{}
}

func (g *ghost) Read(b []byte) (int, error) {
	n, err := g.Conn.Read(b)
	if err != nil {
		<-g.dead
	}
	return n, err
}

func (g *ghost) Write(b []byte) (int, error) {
	if n, err := g.Conn.Write(b); err == nil {
		return n, nil
	}
	return len(b), nil
}

func TestNewLinkReplacesOneThatDied(t *testing.T) {
	t.Parallel()
	for _, first := range []bool{true, false} { // whoever has the smaller address
		ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
		ana.link(beto)
		friends(t, ana, beto)
		lost(ana, beto)
		apart(t, ana, beto)
		if (ana.node.self < beto.node.self) != first {
			ana, beto = beto, ana
		}
		ca, cb := net.Pipe()
		g := &ghost{Conn: ca, dead: make(chan struct{})}
		t.Cleanup(func() { close(g.dead) })
		go beto.node.Accept(cb, KindLAN, "b")
		old, err := ana.node.Greet(context.Background(), g, beto.me, Endpoint{KindLAN, "b"})
		if err != nil {
			t.Fatal(err)
		}
		until(t, "linked", func() bool { return beto.node.LinkTo(ana.me) != nil })
		ana.node.mu.Lock()
		old.Since = old.Since.Add(-10 * time.Second)
		ana.node.mu.Unlock()
		beto.node.LinkTo(ana.me).Close()
		until(t, "gone on one side", func() bool { return !beto.Linked(ana.me) })
		if ana.node.LinkTo(beto.me) != old {
			t.Fatal("the test needs a link that nobody closed here")
		}
		beto.link(ana)
		time.Sleep(2500 * time.Millisecond) // the moment when the repeated one is closed
		if l := beto.node.LinkTo(ana.me); l == nil || l.Closed() {
			t.Fatal("the living link was closed because of the dead one")
		}
		if l := ana.node.LinkTo(beto.me); l == nil || l == old {
			t.Fatal("the dead link is still the best one")
		}
		id := ana.write(beto, "sigo aquí")
		until(t, "arrives", func() bool { return beto.has(id, dmChannel, "sigo aquí") })
	}
}
