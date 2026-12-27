package core

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// peer is a whole running copy of the app, minus the window.
type peer struct {
	*Engine
	t     testing.TB
	name  string
	id    *Identity
	store Storage
	dev   string

	mu     sync.Mutex
	events []outEvent
}

func runPeer(t testing.TB, name string, id *Identity, store Storage, dev string, relay bool) *peer {
	t.Helper()
	p := &peer{t: t, name: name, id: id, store: store, dev: dev}
	var port atomic.Int64
	e, err := New(Config{Store: store, ID: id, Device: dev, Host: "127.0.0.1", Fast: true,
		Relay: func() bool { return relay },
		Self:  func() PeerHint { return PeerHint{LAN: fmt.Sprintf("127.0.0.1:%d", port.Load())} },
		Emit: func(n uint64, name string, data any) {
			if _, err := json.Marshal(data); err != nil {
				t.Errorf("event %s is not JSON: %v", name, err)
			}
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
	if e.MyProfile().Name == "" {
		if err := e.SetProfile(Profile{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(e.Close)
	return p
}

func newPeer(t testing.TB, name string) *peer {
	return runPeer(t, name, mustID(t), NewMemStorage(t.TempDir()), newDevice(), true)
}

func (p *peer) restart() *peer {
	p.Close()
	return runPeer(p.t, p.name, p.id, p.store, p.dev, true)
}

func until(t testing.TB, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(end) {
			t.Fatal("timed out: " + what)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func (p *peer) got(name string) []any {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []any
	for _, ev := range p.events {
		if ev.name == name {
			out = append(out, ev.data)
		}
	}
	return out
}

func (p *peer) link(o *peer) {
	p.t.Helper()
	if err := p.ConnectTo(o.me, Endpoint{KindLAN, fmt.Sprintf("127.0.0.1:%d", o.Port())}, 5*time.Second); err != nil {
		p.t.Fatal(err)
	}
	until(p.t, "link", func() bool { return p.Linked(o.me) && o.Linked(p.me) })
}

func (p *peer) channel(space, name string) string {
	p.Engine.mu.Lock()
	defer p.Engine.mu.Unlock()
	if s := p.spaces[space]; s != nil {
		for id, c := range s.st.Channels {
			if c.Name == name {
				return id
			}
		}
	}
	return ""
}

func (p *peer) lines(space, ch string) []string {
	page, err := p.Messages(space, ch, "", "", 200)
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range page.Msgs {
		if m.Kind == "" {
			out = append(out, m.Text)
		}
	}
	return out
}

func (p *peer) members(space string) int {
	p.Engine.mu.Lock()
	defer p.Engine.mu.Unlock()
	if s := p.spaces[space]; s != nil {
		return len(s.st.Members)
	}
	return 0
}

func (p *peer) has(space, ch, text string) bool {
	for _, l := range p.lines(space, ch) {
		if l == text {
			return true
		}
	}
	return false
}

func (p *peer) say(space, ch, text string) *Message {
	p.t.Helper()
	m, err := p.Send(space, ch, Draft{Text: text})
	if err != nil {
		p.t.Fatal(p.name, err)
	}
	return m
}

func (p *peer) befriend(o *peer) {
	p.t.Helper()
	if _, err := p.AddFriend(o.MyCode(), "hola"); err != nil {
		p.t.Fatal(err)
	}
	until(p.t, "friend request", func() bool { return o.friendState(p.me) == "in" })
	if err := o.AcceptFriend(p.me); err != nil {
		p.t.Fatal(err)
	}
	until(p.t, "friendship", func() bool { return p.friendState(o.me) == "friend" && o.friendState(p.me) == "friend" })
}

func (p *peer) friendState(user string) string {
	p.Engine.mu.Lock()
	defer p.Engine.mu.Unlock()
	if f := p.people.friends[user]; f != nil {
		return f.State
	}
	return ""
}

var basic = Template{Categories: []TemplateCategory{{Name: "Texto", Text: []string{"general", "avisos"}}, {Name: "Voz", Voice: []string{"Sala"}}}}

func community(t testing.TB, owner *peer) (space, general string) {
	t.Helper()
	space, err := owner.CreateCommunity("Los de siempre", "", basic)
	if err != nil {
		t.Fatal(err)
	}
	return space, owner.channel(space, "general")
}

func (p *peer) joinWith(code string) {
	p.t.Helper()
	space, err := p.Join(code)
	if err != nil {
		p.t.Fatal(err)
	}
	until(p.t, p.name+" joins", func() bool {
		p.Engine.mu.Lock()
		defer p.Engine.mu.Unlock()
		s := p.spaces[space]
		return s != nil && s.st.Members[p.me] != nil && p.entries[space].Joining == nil
	})
}

func (p *peer) inviteTo(space string) string {
	p.t.Helper()
	code, err := p.CreateInvite(space, 0, 0)
	if err != nil {
		p.t.Fatal(err)
	}
	return code
}

func TestCodes(t *testing.T) {
	t.Parallel()
	a := mustID(t)
	onion := onionHost(randBytes(32))
	h := PeerHint{User: a.ID, Onion: onion, Net: "81.2.3.4:7742", LAN: "192.168.1.7:7743"}
	f, err := ParseFriendCode("mira: " + FriendCode{h, "Ana ✨"}.Encode())
	if err == nil {
		t.Fatal("text around a code must be removed first")
	}
	kind, code := FindCode("mira mi código: " + FriendCode{h, "Ana ✨"}.Encode() + " (cópialo)")
	f, err = ParseFriendCode(code)
	if kind != "friend" || err != nil || f.PeerHint != h || f.Name != "Ana ✨" {
		t.Fatal("friend code", kind, f, err)
	}
	c := InviteCode{Space: "c" + randID(18), Name: "Mi comunidad", Seed: randBytes(32), Peers: []PeerHint{h, {User: a.ID}}}
	got, err := ParseInviteCode(c.Encode())
	if err != nil || got.Space != c.Space || got.Name != c.Name || !bytes.Equal(got.Seed, c.Seed) || len(got.Peers) != 2 || got.Peers[0] != h {
		t.Fatal("invite code", got, err)
	}
	broken := []byte(c.Encode())
	broken[40] ^= 3
	if _, err := ParseInviteCode(string(broken)); err == nil {
		t.Fatal("typo not detected")
	}
	t.Logf("friend code %d chars, invite %d chars", len(FriendCode{h, "Ana"}.Encode()), len(c.Encode()))
}

func TestFriendsAndDirectMessages(t *testing.T) {
	t.Parallel()
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	ana.befriend(beto)
	dm, err := ana.OpenDM(beto.me)
	if err != nil {
		t.Fatal(err)
	}
	m := ana.say(dm, dmChannel, "hola Beto")
	until(t, "first message", func() bool { return beto.has(dm, dmChannel, "hola Beto") })
	beto.say(dm, dmChannel, "hola Ana")
	until(t, "answer", func() bool { return ana.has(dm, dmChannel, "hola Ana") })
	if err := beto.React(dm, m.ID, "👋", true); err != nil {
		t.Fatal(err)
	}
	if err := ana.Edit(dm, m.ID, "hola Beto!"); err != nil {
		t.Fatal(err)
	}
	until(t, "reaction and edit", func() bool {
		a, _ := ana.MessageByID(dm, m.ID)
		b, err := beto.MessageByID(dm, m.ID)
		return err == nil && len(a.React) == 1 && b.Text == "hola Beto!" && len(b.React) == 1
	})
	until(t, "delivery mark", func() bool {
		ana.Engine.mu.Lock()
		defer ana.Engine.mu.Unlock()
		return ana.acked[dm][ana.spaces[dm].device] >= m.ev.Seq
	})
	if n := len(beto.got("notify")); n != 1 {
		t.Fatal("notifications", n)
	}
	ana.Typing(dm, dmChannel)
	until(t, "typing", func() bool { return len(beto.got("typing")) > 0 })
	until(t, "presence", func() bool { return ana.User(beto.me).Status == "online" && ana.User(beto.me).Name == "Beto" })
	beto.Close()
	until(t, "goes offline", func() bool { return ana.User(beto.me).Status == "offline" })
}

func TestCommunityLife(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	space, general := community(t, ana)
	for i := 0; i < 30; i++ {
		ana.say(space, general, fmt.Sprint("historia ", i))
	}
	beto.joinWith(ana.inviteTo(space))
	until(t, "history arrives", func() bool { return len(beto.lines(space, general)) == 30 })
	if v := beto.Snapshot(); len(v.Spaces) != 1 || v.Spaces[0].Channels[1].N != 0 {
		t.Fatal("old messages must not be unread")
	}
	// Caro only knows Beto: an invite made by a member works too.
	caro.joinWith(beto.inviteTo(space))
	caro.say(space, general, "hola a todos")
	until(t, "everyone reads caro", func() bool {
		return ana.has(space, general, "hola a todos") && beto.has(space, general, "hola a todos")
	})
	until(t, "names travel", func() bool { return ana.User(caro.me).Name == "Caro" && caro.User(ana.me).Name == "Ana" })
	until(t, "everyone online", func() bool { return ana.User(caro.me).Status == "online" && caro.User(ana.me).Status == "online" })

	// Mentions count and notify, normal chatter does not.
	before := len(beto.got("notify"))
	ana.say(space, general, "nada especial")
	ana.say(space, general, "oye <@"+beto.me+"> mira")
	until(t, "mention", func() bool { return len(beto.got("notify")) == before+1 })
	until(t, "unread", func() bool {
		beto.Engine.mu.Lock()
		defer beto.Engine.mu.Unlock()
		u := beto.unread(beto.spaces[space], general)
		return u.N == 3 && u.Pings == 1
	})
	beto.MarkRead(space, general)
	if r := beto.Search(Query{Text: "ESPECIAL"}); r.Total != 1 {
		t.Fatal("search", r.Total)
	}

	// The owner removes Caro: she is told, and no longer gets anything.
	if err := ana.Remove(space, caro.me, "prueba", false); err != nil {
		t.Fatal(err)
	}
	until(t, "caro learns it", func() bool { return len(caro.got("removed")) == 1 && caro.members(space) == 0 })
	until(t, "beto learns it", func() bool { return beto.members(space) == 2 })
	ana.say(space, general, "sin caro")
	until(t, "beto still reads", func() bool { return beto.has(space, general, "sin caro") })
	// The key changed and beto got the new one.
	until(t, "new key", func() bool {
		beto.Engine.mu.Lock()
		defer beto.Engine.mu.Unlock()
		s := beto.spaces[space]
		return s.keys[s.st.Kid] != nil && len(s.keys) >= 2
	})
	// She can come back with a fresh invite.
	caro.joinWith(ana.inviteTo(space))
	caro.say(space, general, "volví")
	until(t, "return", func() bool { return beto.has(space, general, "volví") })

	// Closing removes it for everyone.
	if err := ana.CloseCommunity(space); err != nil {
		t.Fatal(err)
	}
	until(t, "closed", func() bool { return len(beto.got("removed")) == 1 && len(caro.got("removed")) == 2 })
	if len(ana.Snapshot().Spaces) != 0 {
		t.Fatal("closed community still listed")
	}
}

func TestOfflineCatchUpAndRestart(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	space, general := community(t, ana)
	code := ana.inviteTo(space)
	beto.joinWith(code)
	caro.joinWith(code)
	until(t, "three members", func() bool { return ana.members(space) == 3 && beto.members(space) == 3 })
	beto.Close()
	for i := 0; i < 5; i++ {
		ana.say(space, general, fmt.Sprint("sin beto ", i))
	}
	until(t, "caro has them", func() bool { return caro.has(space, general, "sin beto 4") })
	ana.Close() // the author leaves; caro can still serve what ana said
	beto = beto.restart()
	beto.link(caro)
	until(t, "beto catches up from caro", func() bool { return beto.has(space, general, "sin beto 4") })
	beto.say(space, general, "gracias caro")
	until(t, "caro reads it", func() bool { return caro.has(space, general, "gracias caro") })
	ana = ana.restart()
	if got := len(ana.lines(space, general)); got != 5 {
		t.Fatal("ana lost her own messages after restarting", got)
	}
	ana.link(beto)
	until(t, "ana catches up", func() bool { return ana.has(space, general, "gracias caro") })
}

func TestMeshCarriesThroughStrangers(t *testing.T) {
	t.Parallel()
	// ana - x - y - beto: the two in the middle belong to nothing.
	ana, x, y, beto := newPeer(t, "Ana"), newPeer(t, "X"), newPeer(t, "Y"), newPeer(t, "Beto")
	space, general := community(t, ana)
	code := ana.inviteTo(space)
	beto.joinWith(code)
	until(t, "both in", func() bool { return ana.members(space) == 2 })
	// From now on they cannot reach each other directly.
	for _, p := range []*peer{ana, beto} {
		p.Engine.mu.Lock()
		for _, k := range p.people.known {
			k.Hint, k.Addr = PeerHint{}, nil
			for _, d := range k.devs {
				d.lan = ""
			}
		}
		p.Engine.mu.Unlock()
	}
	ana.link(x)
	x.link(y)
	y.link(beto)
	ana.node.dropUser(beto.me)
	until(t, "apart", func() bool { return !ana.Linked(beto.me) && !beto.Linked(ana.me) })
	ana.say(space, general, "por la malla")
	until(t, "crosses the mesh", func() bool { return beto.has(space, general, "por la malla") })
	beto.say(space, general, "recibido")
	until(t, "comes back", func() bool { return ana.has(space, general, "recibido") })
	until(t, "seen as online through the mesh", func() bool { return ana.User(beto.me).Link == "mesh" })
	for _, p := range []*peer{x, y} {
		if len(p.Snapshot().Spaces) != 0 || len(p.Search(Query{Text: "malla"}).Hits) != 0 {
			t.Fatal("a stranger learned something")
		}
	}
	if ana.Linked(beto.me) {
		t.Fatal("the test did not test the mesh")
	}
	// Lost packets are repaired by comparing notes across the mesh.
	ana.Engine.mu.Lock()
	s := ana.spaces[space]
	ev, _ := s.make(ana.id, "msg", &bMsg{Ch: general, Text: "perdido"})
	_ = s.commit(ev) // stored but never sent
	ana.Engine.mu.Unlock()
	until(t, "repair across the mesh", func() bool { return beto.has(space, general, "perdido") })
}

func TestMailWaitsAtFriends(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	ana.befriend(beto)
	ana.befriend(caro)
	beto.befriend(caro)
	dm, _ := ana.OpenDM(beto.me)
	ana.say(dm, dmChannel, "uno")
	until(t, "first", func() bool { return beto.has(dm, dmChannel, "uno") })
	beto.Close()
	until(t, "gone", func() bool { return !ana.Linked(beto.me) })
	ana.say(dm, dmChannel, "cuando vuelvas")
	until(t, "caro keeps it", func() bool { return caro.Net().Mail == 1 })
	ana.Close() // ana is not there when beto returns
	beto = beto.restart()
	beto.link(caro)
	until(t, "delivered by caro", func() bool { return beto.has(dm, dmChannel, "cuando vuelvas") })
	until(t, "caro forgets it", func() bool { return caro.Net().Mail == 0 })
}

func TestGroups(t *testing.T) {
	t.Parallel()
	ana, beto, caro, dani := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro"), newPeer(t, "Dani")
	ana.befriend(beto)
	ana.befriend(caro)
	beto.befriend(dani)
	g, err := ana.CreateGroup("Viaje", []string{beto.me, caro.me})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "group appears", func() bool { return beto.members(g) == 3 && caro.members(g) == 3 })
	caro.say(g, dmChannel, "¿a dónde?")
	until(t, "group message", func() bool { return ana.has(g, dmChannel, "¿a dónde?") && beto.has(g, dmChannel, "¿a dónde?") })
	if err := beto.AddToGroup(g, []string{dani.me}); err != nil {
		t.Fatal(err)
	}
	until(t, "dani sees the history", func() bool { return dani.has(g, dmChannel, "¿a dónde?") })
	dani.say(g, dmChannel, "playa")
	until(t, "everyone reads dani", func() bool { return ana.has(g, dmChannel, "playa") && caro.has(g, dmChannel, "playa") })
	if err := ana.Leave(g); err != nil {
		t.Fatal(err)
	}
	until(t, "ana left", func() bool { return beto.members(g) == 3 })
	beto.Engine.mu.Lock()
	owner := beto.spaces[g].st.Owner
	beto.Engine.mu.Unlock()
	if owner == ana.me || owner == "" {
		t.Fatal("the group has no owner")
	}
}

func TestPrivateChannelsBetweenNodes(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	space, _ := community(t, ana)
	code := ana.inviteTo(space)
	beto.joinWith(code)
	caro.joinWith(code)
	until(t, "in", func() bool { return ana.members(space) == 3 })
	role, err := ana.PutRole(space, Role{Name: "Equipo", Color: "#ff8800"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ana.SetRoles(space, beto.me, []string{role}); err != nil {
		t.Fatal(err)
	}
	ch, err := ana.PutChannel(space, Channel{Type: ChText, Name: "privado", Ov: map[string]Override{everyone: {Deny: PView}, role: {Allow: PView}}})
	if err != nil {
		t.Fatal(err)
	}
	ana.say(space, ch, "solo equipo")
	until(t, "beto reads", func() bool { return beto.has(space, ch, "solo equipo") })
	if _, err := caro.Messages(space, ch, "", "", 10); err == nil {
		t.Fatal("caro can open the private channel")
	}
	// Caro gets the role later: she receives the key and sees the history.
	if err := ana.SetRoles(space, caro.me, []string{role}); err != nil {
		t.Fatal(err)
	}
	until(t, "caro reads the history", func() bool { return caro.has(space, ch, "solo equipo") })
	// Beto loses it: the key changes and what comes next is unreadable for him.
	if err := ana.SetRoles(space, beto.me, nil); err != nil {
		t.Fatal(err)
	}
	until(t, "caro has the new key", func() bool {
		caro.Engine.mu.Lock()
		defer caro.Engine.mu.Unlock()
		s := caro.spaces[space]
		return s.st.Channels[ch] != nil && len(s.chKeys[ch]) == 2 && s.chKeys[ch][s.st.Channels[ch].kid] != nil
	})
	m := ana.say(space, ch, "ya sin beto")
	until(t, "caro reads", func() bool { return caro.has(space, ch, "ya sin beto") })
	until(t, "beto stores the sealed event", func() bool {
		beto.Engine.mu.Lock()
		defer beto.Engine.mu.Unlock()
		for _, ev := range beto.spaces[space].order {
			if ev.ID == m.ID {
				if bytes.Contains(ev.body, []byte("ya sin beto")) {
					t.Fatal("readable")
				}
				return beto.spaces[space].st.msgs[m.ID] == nil && beto.spaces[space].chKeys[ch][ev.val.(*bMsg).Kid] == nil
			}
		}
		return false
	})
}

func TestFiles(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	space, general := community(t, ana)
	code := ana.inviteTo(space)
	beto.joinWith(code)
	caro.joinWith(code)
	data := make([]byte, 9<<20+123)
	_, _ = rand.Read(data)
	f, err := ana.AddFile(bytes.NewReader(data), `C:\fotos\vacaciones.bin`, "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "vacaciones.bin" || f.Size != int64(len(data)) {
		t.Fatal("metadata", f)
	}
	if _, err := ana.Send(space, general, Draft{Text: "toma", Files: []File{*f}}); err != nil {
		t.Fatal(err)
	}
	fetch := func(p *peer) {
		until(t, p.name+" sees the attachment", func() bool { return p.has(space, general, "toma") })
		page, _ := p.Messages(space, general, "", "", 50)
		file := page.Msgs[len(page.Msgs)-1].Files[0]
		done := make(chan error, 1)
		if err := p.Fetch(space, file, done); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("download did not finish")
		}
		r, size, err := p.OpenFile(file.ID, file.Key)
		if err != nil || size != int64(len(data)) {
			t.Fatal(err)
		}
		defer r.Close()
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatal("file corrupted", err)
		}
		if _, err := r.Seek(5<<20+77, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		part := make([]byte, 100)
		if _, err := io.ReadFull(r, part); err != nil || !bytes.Equal(part, data[5<<20+77:5<<20+177]) {
			t.Fatal("random access broken")
		}
		r2, _, err := p.OpenFile(file.ID, b64.EncodeToString(randBytes(32)))
		if err != nil {
			t.Fatal(err)
		}
		defer r2.Close()
		if _, err := r2.Read(part); err == nil {
			t.Fatal("readable without the key")
		}
	}
	fetch(beto)
	ana.Close() // whoever downloaded it can share it further
	caro.link(beto)
	fetch(caro)
}

func TestIncomingCall(t *testing.T) {
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	ana.befriend(beto)
	dm, err := ana.OpenDM(beto.me)
	if err != nil {
		t.Fatal(err)
	}
	ana.Ring(dm, true, false)
	until(t, "first call creates the DM", func() bool { return beto.members(dm) == 2 && len(beto.got("ring")) == 1 })
	ana.Ring(dm, false, false)
	until(t, "first call ended", func() bool { return len(beto.got("ring")) == 2 })
	if err := ana.JoinVoice(dm, dmChannel, VoiceFlags{Cam: true}); err != nil {
		t.Fatal(err)
	}
	until(t, "caller present", func() bool {
		beto.Engine.mu.Lock()
		defer beto.Engine.mu.Unlock()
		return beto.voice.users[dm][ana.me] != nil
	})
	ana.Ring(dm, true, false)
	until(t, "incoming ring", func() bool { return len(beto.got("ring")) == 3 })
	ring := beto.got("ring")[2].(map[string]any)
	if ring["caller"] != "Ana" || ring["video"] != true || ring["quiet"] != false || ring["space"] != dm {
		t.Fatal(ring)
	}
	beto.Ring(dm, false, true)
	until(t, "declined", func() bool { return len(ana.got("ring")) == 1 })
	if ana.got("ring")[0].(map[string]any)["no"] != true {
		t.Fatal("decline not delivered")
	}
	beto.SetStatus("dnd", "")
	ana.Ring(dm, false, false)
	until(t, "ring stopped", func() bool { return len(beto.got("ring")) == 4 })
	ana.Ring(dm, true, false)
	until(t, "quiet ring", func() bool { return len(beto.got("ring")) == 5 })
	if beto.got("ring")[4].(map[string]any)["quiet"] != true {
		t.Fatal("do not disturb ignored")
	}
}

func TestVoicePresenceAndSignals(t *testing.T) {
	t.Parallel()
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	space, _ := community(t, ana)
	beto.joinWith(ana.inviteTo(space))
	room := ana.channel(space, "Sala")
	if err := ana.JoinVoice(space, room, VoiceFlags{}); err != nil {
		t.Fatal(err)
	}
	if err := beto.JoinVoice(space, room, VoiceFlags{Muted: true}); err != nil {
		t.Fatal(err)
	}
	both := func(p *peer) bool {
		p.Engine.mu.Lock()
		defer p.Engine.mu.Unlock()
		return len(p.voiceView(space)) == 2
	}
	until(t, "see each other", func() bool { return both(ana) && both(beto) })
	if !ana.Signal(beto.me, json.RawMessage(`{"sdp":"x"}`)) {
		t.Fatal("signal not sent")
	}
	until(t, "signal", func() bool { return len(beto.got("voice.signal")) == 1 })
	ana.SendAudio([]string{beto.me}, []byte("opus"))
	until(t, "audio", func() bool { return len(beto.got("voice.audio")) == 1 })
	beto.Close()
	until(t, "leaves", func() bool { return !both(ana) })
}

func TestPublicBoard(t *testing.T) {
	t.Parallel()
	ana, beto, caro := newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	space, _ := community(t, ana)
	if err := ana.SetPublic(space, true); err != nil {
		t.Fatal(err)
	}
	ana.link(beto)
	beto.link(caro)
	until(t, "caro hears about it", func() bool { return len(caro.Snapshot().Boards) == 1 })
	caro.joinWith(caro.Snapshot().Boards[0].Code)
	until(t, "member", func() bool { return ana.members(space) == 2 })
}

func TestStrangersRespectPolicy(t *testing.T) {
	t.Parallel()
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	ana.link(beto)
	dm, _ := beto.OpenDM(ana.me)
	beto.say(dm, dmChannel, "compra esto")
	time.Sleep(400 * time.Millisecond)
	if len(ana.Snapshot().Spaces) != 0 {
		t.Fatal("a stranger could write")
	}
	ana.SetPolicy("all")
	beto.say(dm, dmChannel, "hola?")
	until(t, "message request", func() bool {
		v := ana.Snapshot().Spaces
		return len(v) == 1 && v[0].Request
	})
	if len(ana.got("notify")) != 0 {
		t.Fatal("requests must not make noise")
	}
	ana.Block(beto.me, true)
	until(t, "blocked people are cut off", func() bool { return !ana.Linked(beto.me) })
	time.Sleep(200 * time.Millisecond)
	if err := beto.ConnectTo(ana.me, Endpoint{KindLAN, fmt.Sprintf("127.0.0.1:%d", ana.Port())}, 2*time.Second); err == nil {
		time.Sleep(200 * time.Millisecond)
		if ana.Linked(beto.me) {
			t.Fatal("blocked person linked again")
		}
	}
}

func TestSnapshotHasNoSecrets(t *testing.T) {
	t.Parallel()
	ana := newPeer(t, "Ana")
	space, _ := community(t, ana)
	_ = ana.SetPublic(space, true)
	raw, err := json.Marshal(ana.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	ana.Engine.mu.Lock()
	s := ana.spaces[space]
	door := s.st.Meta.Door
	_, key := s.key()
	ana.Engine.mu.Unlock()
	if strings.Contains(string(raw), door) || strings.Contains(string(raw), b64.EncodeToString(key)) {
		t.Fatal("keys reach the interface")
	}
}

func TestDisappearingMessages(t *testing.T) {
	t.Parallel()
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	ana.befriend(beto)
	dm, _ := ana.OpenDM(beto.me)
	if err := beto.UpdateMeta(dm, json.RawMessage(`{"name":"no"}`)); err == nil {
		t.Fatal("a private conversation has no name to change")
	}
	if err := ana.UpdateMeta(dm, json.RawMessage(`{"ttl":2}`)); err != nil {
		t.Fatal(err)
	}
	ana.say(dm, dmChannel, "esto se borra solo")
	until(t, "arrives", func() bool { return beto.has(dm, dmChannel, "esto se borra solo") })
	until(t, "disappears on both sides", func() bool {
		return !beto.has(dm, dmChannel, "esto se borra solo") && !ana.has(dm, dmChannel, "esto se borra solo")
	})
	page, err := beto.Messages(dm, dmChannel, "", "", 50)
	if err != nil || len(page.Msgs) != 1 || page.Msgs[0].Kind != "ttl" || page.Msgs[0].Text != "2" || page.Msgs[0].From != ana.me {
		t.Fatal("the notice of who changed it stays", err, page)
	}
}
