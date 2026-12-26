package core

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
)

// actor is one person with their own copy of a space, without any network.
type actor struct {
	t  *testing.T
	id *Identity
	s  *Space
}

func founder(t *testing.T, name string) *actor {
	id := mustID(t)
	dev := "dev0"
	tmp := newSpace("", KindCommunity, id.ID, dev, randBytes(32))
	ev, err := tmp.make(id, "genesis", &bGenesis{Kind: KindCommunity, Name: name, Nonce: randID(8)})
	if err != nil {
		t.Fatal(err)
	}
	s := newSpace(spaceIDFromGenesis(KindCommunity, ev.ID), KindCommunity, id.ID, dev, tmp.secret)
	a := &actor{t, id, s}
	if err := s.commit(ev); err != nil {
		t.Fatal(err)
	}
	return a
}

func (a *actor) do(typ string, body any) *Event {
	a.t.Helper()
	ev, err := a.s.make(a.id, typ, body)
	if err != nil {
		a.t.Fatal(err)
	}
	if err := a.s.commit(ev); err != nil {
		a.t.Fatal(err)
	}
	return ev
}

func (a *actor) pull(from *actor) {
	a.t.Helper()
	for {
		list, more := from.s.missing(a.s.vec())
		for _, ev := range list {
			wire := appendEvent(nil, ev)
			got, rest, err := readEvent(wire)
			if err != nil || len(rest) != 0 {
				a.t.Fatal("event did not survive the wire", err)
			}
			got.rx = time.Now().UnixMilli()
			a.s.add(got)
		}
		a.s.retryEarly()
		a.s.settle()
		a.s.harvest(a.id, list)
		if !more {
			return
		}
	}
}

func meet(actors ...*actor) {
	for i := 0; i < 2; i++ {
		for _, a := range actors {
			for _, b := range actors {
				if a != b {
					a.pull(b)
				}
			}
		}
	}
}

func (a *actor) invite() (string, []byte) {
	pub, seed := newInviteKey()
	a.do("inv.put", &bInvite{Key: pub})
	return pub, seed
}

func (a *actor) guest(pub string, seed []byte) *actor {
	a.t.Helper()
	id := mustID(a.t)
	g := &actor{a.t, id, newSpace(a.s.ID, KindCommunity, id.ID, "dev0", a.s.secret)}
	g.pull(a)
	g.join(pub, seed)
	return g
}

func (a *actor) join(pub string, seed []byte) {
	inv, _ := inviteFromSeed(seed)
	a.do("join", &bJoin{Inv: pub, Sig: b64.EncodeToString(inv.Sign("join", joinProof(a.s.ID, a.id.ID)))})
}

func (a *actor) say(ch, text string) *Event { return a.do("msg", &bMsg{Ch: ch, Text: text}) }

func (a *actor) texts(ch string) []string {
	var out []string
	for _, m := range a.s.st.lists[ch] {
		if m.Kind == "" {
			out = append(out, m.Text)
		}
	}
	return out
}

func (a *actor) image() string {
	st := a.s.st
	msgs := map[string]any{}
	for ch, list := range st.lists {
		var l []string
		for _, m := range list {
			c := *m
			c.At = 0
			raw, _ := json.Marshal(c)
			l = append(l, string(raw))
		}
		msgs[ch] = l
	}
	threads := map[string]string{}
	for id, t := range st.Threads {
		threads[id] = fmt.Sprint(t.Name, t.Closed, t.n, len(t.who))
	}
	raw, _ := json.Marshal([]any{st.Meta, st.Owner, st.Roles, st.Channels, st.Members, st.Bans, st.Invites, st.Kid, msgs, threads, st.Plans, st.Bots, st.Auto})
	return string(raw)
}

func TestCommunityBasics(t *testing.T) {
	t.Parallel()
	ana := founder(t, "Prueba")
	ana.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: "general"})
	pub, seed := ana.invite()
	beto := ana.guest(pub, seed)
	meet(ana, beto)
	if len(ana.s.st.Members) != 2 || beto.s.st.Meta.Name != "Prueba" {
		t.Fatal("the guest did not get in")
	}
	m := beto.say("gen", "hola")
	ana.pull(beto)
	ana.do("react", &bReact{ID: m.ID, Emoji: "👍", On: true})
	beto.pull(ana)
	if got := beto.s.st.msgs[m.ID].React; len(got) != 1 || got[0].E != "👍" || got[0].U[0] != ana.id.ID {
		t.Fatal("reaction lost", got)
	}
	beto.do("edit", &bEdit{ID: m.ID, Text: "hola!"})
	ana.do("edit", &bEdit{ID: m.ID, Text: "hackeado"}) // not hers
	meet(ana, beto)
	if ana.image() != beto.image() || ana.texts("gen")[0] != "hola!" {
		t.Fatal("edit went wrong", ana.texts("gen"))
	}
}

func TestPermissionsAreCheckedByEveryNode(t *testing.T) {
	t.Parallel()
	ana := founder(t, "C")
	ana.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: "general"})
	pub, seed := ana.invite()
	beto, caro := ana.guest(pub, seed), ana.guest(pub, seed)
	meet(ana, beto, caro)

	// A member without rights tries everything a modified client could try.
	beto.do("ch.put", &Channel{ID: "x", Type: ChText, Name: "x"})
	beto.do("role.put", &Role{ID: "r", Name: "jefe", Perms: PAll, Pos: 9})
	beto.do("roles", &bUser{User: beto.id.ID, Roles: []string{"r"}})
	beto.do("ban", &bUser{User: ana.id.ID})
	beto.do("kick", &bUser{User: caro.id.ID})
	beto.do("owner", &bUser{User: beto.id.ID})
	beto.do("close", struct{}{})
	name := "robado"
	beto.do("meta", &bMeta{Name: &name})
	meet(ana, beto, caro)
	st := ana.s.st
	if len(st.Channels) != 1 || len(st.Roles) != 1 || len(st.Members) != 3 || st.Owner != ana.id.ID || st.Closed || st.Meta.Name != "C" {
		t.Fatal("someone without rights changed the community")
	}

	// A moderator can act on people below, never above, and cannot grant what they lack.
	ana.do("role.put", &Role{ID: "mod", Name: "mod", Perms: PKick | PBan | PManageRoles, Pos: 10})
	ana.do("roles", &bUser{User: beto.id.ID, Roles: []string{"mod"}})
	meet(ana, beto, caro)
	beto.do("role.put", &Role{ID: "boss", Name: "boss", Perms: PAdmin, Pos: 5})
	beto.do("role.put", &Role{ID: "vip", Name: "vip", Perms: PKick, Pos: 50})
	beto.do("kick", &bUser{User: ana.id.ID})
	beto.do("roles", &bUser{User: caro.id.ID, Roles: []string{"vip", "mod"}})
	meet(ana, beto, caro)
	st = caro.s.st
	if st.Roles["boss"] != nil || st.Roles["vip"] == nil || st.Roles["vip"].Pos != 9 || st.Members[ana.id.ID] == nil {
		t.Fatal("role hierarchy broken", st.Roles)
	}
	if !reflect.DeepEqual(st.Members[caro.id.ID].Roles, []string{"vip"}) {
		t.Fatal("a moderator handed out their own rank", st.Members[caro.id.ID].Roles)
	}
	if ana.image() != caro.image() || ana.image() != beto.image() {
		t.Fatal("nodes disagree")
	}
}

func TestBanCutsBackdatedEvents(t *testing.T) {
	t.Parallel()
	ana := founder(t, "C")
	ana.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: "general"})
	pub, seed := ana.invite()
	malo, caro := ana.guest(pub, seed), ana.guest(pub, seed)
	meet(ana, malo, caro)
	malo.say("gen", "antes")
	meet(ana, malo, caro)
	lastSeen := uint64(len(ana.s.logs[malo.id.ID+"/dev0"]))

	// malo keeps writing offline with old clocks, ana bans without having seen it.
	malo.say("gen", "spam 1")
	malo.say("gen", "spam 2")
	for i := 0; i < 5; i++ {
		ana.say("gen", fmt.Sprint("charla ", i))
	}
	ana.do("ban", &bUser{User: malo.id.ID, Last: map[string]uint64{"dev0": lastSeen}})
	caro.pull(malo) // caro sees the spam first, then learns about the ban
	if len(caro.texts("gen")) != 3 {
		t.Fatal("setup", caro.texts("gen"))
	}
	caro.pull(ana)
	ana.pull(caro)
	for _, a := range []*actor{ana, caro} {
		for _, x := range a.texts("gen") {
			if strings.HasPrefix(x, "spam") {
				t.Fatal("events after the ban survived")
			}
		}
		if a.texts("gen")[0] != "antes" {
			t.Fatal("events before the ban must stay")
		}
	}
	if ana.image() != caro.image() {
		t.Fatal("nodes disagree")
	}
	// Banned people cannot come back, even with a valid invite. After an unban they can.
	malo.pull(ana)
	malo.join(pub, seed)
	ana.pull(malo)
	if ana.s.st.Members[malo.id.ID] != nil {
		t.Fatal("banned person came back")
	}
	ana.do("unban", &bUser{User: malo.id.ID})
	malo.pull(ana)
	malo.join(pub, seed)
	malo.say("gen", "perdón")
	meet(ana, malo, caro)
	texts := caro.texts("gen")
	if caro.s.st.Members[malo.id.ID] == nil || texts[len(texts)-1] != "perdón" {
		t.Fatal("unbanned person could not return", texts)
	}
	if ana.image() != caro.image() || ana.image() != malo.image() {
		t.Fatal("nodes disagree after the return")
	}
}

func TestInviteLimits(t *testing.T) {
	t.Parallel()
	ana := founder(t, "C")
	ana.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: "general"})
	pub, seed := newInviteKey()
	ana.do("inv.put", &bInvite{Key: pub, Max: 1})
	b := ana.guest(pub, seed)
	ana.pull(b)
	c := ana.guest(pub, seed)
	ana.pull(c)
	if len(ana.s.st.Members) != 2 {
		t.Fatal("one-use invite was used twice")
	}
	pub2, seed2 := newInviteKey()
	ana.do("inv.put", &bInvite{Key: pub2})
	ana.do("inv.del", &bID{ID: pub2})
	d := ana.guest(pub2, seed2)
	ana.pull(d)
	pub3, seed3 := newInviteKey()
	ana.do("inv.put", &bInvite{Key: pub3, Exp: time.Now().Add(-time.Hour).UnixMilli()})
	e := ana.guest(pub3, seed3)
	ana.pull(e)
	// Someone who only knows the public half cannot get in.
	fake, _ := inviteFromSeed(randBytes(32))
	mallory := &actor{t, mustID(t), newSpace(ana.s.ID, KindCommunity, "", "dev0", ana.s.secret)}
	mallory.pull(ana)
	ev, err := mallory.s.make(mallory.id, "join", &bJoin{Inv: pub, Sig: b64.EncodeToString(fake.Sign("join", joinProof(ana.s.ID, mallory.id.ID)))})
	if err != nil {
		t.Fatal(err)
	}
	if r := ana.s.add(ev); r == addOK {
		t.Fatal("forged invite was stored")
	}
	if len(ana.s.st.Members) != 2 {
		t.Fatal("revoked, expired or forged invite worked")
	}
}

func TestPrivateChannelIsEncrypted(t *testing.T) {
	t.Parallel()
	ana := founder(t, "C")
	ana.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: "general"})
	pub, seed := ana.invite()
	beto, caro := ana.guest(pub, seed), ana.guest(pub, seed)
	meet(ana, beto, caro)
	ana.do("role.put", &Role{ID: "vip", Name: "vip", Pos: 1})
	ana.do("roles", &bUser{User: beto.id.ID, Roles: []string{"vip"}})
	ana.do("ch.put", &Channel{ID: "sec", Type: ChText, Name: "secreto", Ov: map[string]Override{
		everyone: {Deny: PView}, "vip": {Allow: PView}}})
	c := ana.s.st.Channels["sec"]
	if !ana.s.st.private(c) {
		t.Fatal("channel should be private")
	}
	who := ana.s.st.viewers(c)
	if len(who) != 2 {
		t.Fatal("viewers", who)
	}
	body, key, err := ana.s.sealKeyFor(who, "sec")
	if err != nil {
		t.Fatal(err)
	}
	ana.do("ch.key", body)
	ana.s.learnChannelKey("sec", body.Kid, key)
	enc, err := ana.s.sealChannel("sec", body.Kid, &bMsg{Text: "clave: 1234"})
	if err != nil {
		t.Fatal(err)
	}
	ana.do("msg", &bMsg{Ch: "sec", Kid: body.Kid, Enc: enc})
	ana.do("msg", &bMsg{Ch: "sec", Text: "sin cifrar"}) // must be refused everywhere
	for _, a := range []*actor{beto, caro} {
		a.pull(ana)
		a.s.dirty = true
		a.s.settle()
	}
	if got := beto.texts("sec"); len(got) != 1 || got[0] != "clave: 1234" {
		t.Fatal("allowed member cannot read", got)
	}
	if got := caro.texts("sec"); len(got) != 0 {
		t.Fatal("outsider can read a private channel", got)
	}
	for _, ev := range caro.s.order {
		if strings.Contains(string(ev.body), "1234") {
			t.Fatal("private text travels in the clear")
		}
	}
}

func TestDeletedContentIsErased(t *testing.T) {
	t.Parallel()
	ana := founder(t, "C")
	ana.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: "general"})
	store := NewMemStorage(t.TempDir())
	log, _ := store.OpenLog("x")
	pub, seed := ana.invite()
	beto := ana.guest(pub, seed)
	beto.s.log = log
	m := beto.say("gen", "borrame-por-favor")
	beto.do("edit", &bEdit{ID: m.ID, Text: "borrame-tambien"})
	ana.pull(beto)
	ana.do("del", &bDel{IDs: []string{m.ID}}) // the owner may delete
	beto.pull(ana)
	if len(beto.texts("gen")) != 0 {
		t.Fatal("message still visible")
	}
	beto.s.expire(time.Now().Add(eraseAfter + time.Hour).UnixMilli()) // what others delete waits a day
	if err := beto.s.compact(); err != nil {
		t.Fatal(err)
	}
	total := 0
	_ = log.Replay(func(r []byte) error {
		total++
		if strings.Contains(string(r), "borrame") {
			t.Fatal("deleted text is still on disk")
		}
		return nil
	})
	if total != len(beto.s.order) {
		t.Fatal("log lost events", total, len(beto.s.order))
	}
	// The erased log still loads and can still be served to a newcomer.
	again := &actor{t, beto.id, newSpace(beto.s.ID, KindCommunity, beto.id.ID, "dev0", beto.s.secret)}
	if err := again.s.load(log); err != nil {
		t.Fatal(err)
	}
	fresh := ana.guest(pub, seed)
	fresh.pull(again)
	if again.image() != beto.image() || len(fresh.texts("gen")) != 0 {
		t.Fatal("erased log does not replay the same")
	}
}

// A moderator who was already out deletes something: whoever saw it first must get the message back.
func TestDeletionByRemovedModeratorIsUndone(t *testing.T) {
	t.Parallel()
	ana := founder(t, "C")
	ana.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: "general"})
	ana.do("role.put", &Role{ID: "mod", Name: "mod", Perms: PManageMessages, Pos: 5})
	pub, seed := ana.invite()
	beto, caro := ana.guest(pub, seed), ana.guest(pub, seed)
	meet(ana, beto, caro)
	ana.do("roles", &bUser{User: beto.id.ID, Roles: []string{"mod"}})
	m := ana.say("gen", "importante")
	other := ana.say("gen", "sobra")
	meet(ana, beto, caro)
	last := map[string]uint64{"dev0": uint64(len(ana.s.logs[beto.id.ID+"/dev0"]))}
	received := func(a *actor) {
		for _, ev := range a.s.order {
			ev.rx = time.Now().UnixMilli()
		}
	}
	received(caro)
	del := beto.do("del", &bDel{IDs: []string{m.ID}})
	del.rx = time.Now().UnixMilli()
	c := *del
	caro.s.add(&c)
	caro.s.settle()
	if len(caro.texts("gen")) != 1 {
		t.Fatal("the deletion did not show")
	}
	ana.do("kick", &bUser{User: beto.id.ID, Last: last})
	meet(ana, caro)
	if len(ana.texts("gen")) != 2 || caro.image() != ana.image() {
		t.Fatal("the message did not come back", caro.texts("gen"), ana.texts("gen"))
	}
	// A valid one ends up erased for good.
	ok := ana.do("del", &bDel{IDs: []string{other.ID}})
	ok.rx = time.Now().UnixMilli()
	meet(ana, caro)
	caro.s.expire(time.Now().Add(eraseAfter + time.Hour).UnixMilli())
	for _, ev := range caro.s.order {
		if ev.ID == other.ID && ev.body != nil {
			t.Fatal("the content is still there")
		}
	}
}

// TestConvergence shuffles a long history with conflicting edits and checks every order gives the
// same result.
func TestConvergence(t *testing.T) {
	t.Parallel()
	ana := founder(t, "C")
	ana.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: "general"})
	ana.do("role.put", &Role{ID: "mod", Name: "mod", Perms: PKick | PManageChannels | PManageMessages | PManageRoles, Pos: 5})
	pub, seed := ana.invite()
	people := []*actor{ana, ana.guest(pub, seed), ana.guest(pub, seed), ana.guest(pub, seed)}
	meet(people...)
	ana.do("roles", &bUser{User: people[1].id.ID, Roles: []string{"mod"}})
	meet(people...)
	rng := rand.New(rand.NewSource(7))
	for step := 0; step < 400; step++ {
		a := people[rng.Intn(len(people))]
		if a.s.st.Members[a.id.ID] == nil {
			a.join(pub, seed)
		}
		var some string
		if l := a.s.st.lists["gen"]; len(l) > 0 {
			some = l[rng.Intn(len(l))].ID
		}
		switch rng.Intn(19) {
		case 12, 13:
			a.do("msg", &bMsg{Ch: "gen", Text: fmt.Sprint("hilo ", step), Thread: some})
		case 14:
			name, closed := fmt.Sprint("hilo ", step), rng.Intn(3) == 0
			a.do("thread", &bThread{Ch: "gen", ID: some, Name: &name, Closed: &closed})
		case 15:
			ana.do("automod", &Automod{Words: []string{fmt.Sprint("*", rng.Intn(10))}, Flood: rng.Intn(2) * 20})
		case 16:
			ana.do("plan.put", &Plan{ID: fmt.Sprint("p", rng.Intn(3)), Title: fmt.Sprint("plan ", step), At: time.Now().UnixMilli() + 1e6})
		case 17:
			a.do("plan.go", &bGo{fmt.Sprint("p", rng.Intn(3)), rng.Intn(3) > 0})
		case 18:
			ana.do("bot.put", &Bot{ID: "b", Name: fmt.Sprint("bot ", step), Channels: []string{"gen"}})
			ana.do("msg", &bMsg{Ch: "gen", Text: "soy un bot", Bot: "b"})
		case 0:
			a.do("edit", &bEdit{ID: some, Text: fmt.Sprint("edit ", step)})
		case 1:
			a.do("react", &bReact{ID: some, Emoji: []string{"👍", "🔥"}[rng.Intn(2)], On: rng.Intn(3) > 0})
		case 2:
			a.do("pin", &bPin{ID: some, On: rng.Intn(2) == 0})
		case 3:
			a.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: fmt.Sprint("nombre", step)})
		case 4:
			if some != "" && rng.Intn(3) == 0 {
				a.do("del", &bDel{IDs: []string{some}})
			}
		case 5:
			v := people[1+rng.Intn(3)]
			last := map[string]uint64{"dev0": uint64(len(a.s.logs[v.id.ID+"/dev0"]))}
			if rng.Intn(4) == 0 {
				a.do("kick", &bUser{User: v.id.ID, Last: last})
			}
		case 6:
			a.do("role.put", &Role{ID: "mod", Name: "mod", Perms: PKick | PManageChannels | PManageMessages | PManageRoles, Pos: 5, Color: fmt.Sprintf("#%06x", step)})
		case 7:
			b := people[rng.Intn(len(people))]
			if b != a {
				a.pull(b)
			}
		default:
			a.say("gen", fmt.Sprint(step))
		}
	}
	meet(people...)
	want := ana.image()
	for i, p := range people {
		if p.image() != want {
			t.Fatalf("person %d ended up with a different community", i)
		}
	}
	// Any arrival order works, as long as each log is in order.
	for round := 0; round < 6; round++ {
		x := &actor{t, mustID(t), newSpace(ana.s.ID, KindCommunity, "", "dev0", ana.s.secret)}
		evs := append([]*Event{}, ana.s.order...)
		rng.Shuffle(len(evs), func(i, j int) { evs[i], evs[j] = evs[j], evs[i] })
		for _, ev := range evs {
			c := *ev
			x.s.add(&c)
		}
		x.s.retryEarly()
		x.s.settle()
		if len(x.s.order) != len(ana.s.order) {
			t.Fatal("events lost", len(x.s.order), len(ana.s.order), len(x.s.early))
		}
		if x.image() != want {
			t.Fatal("arrival order changed the result")
		}
	}
	t.Logf("%d events, %d messages", len(ana.s.order), len(ana.s.st.lists["gen"]))
}

func BenchmarkReplay(b *testing.B) {
	t := &testing.T{}
	ana := founder(t, "C")
	ana.do("ch.put", &Channel{ID: "gen", Type: ChText, Name: "general"})
	for i := 0; i < 20000; i++ {
		ana.say("gen", "un mensaje cualquiera de longitud normal")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ana.s.dirty = true
		ana.s.settle()
	}
}
