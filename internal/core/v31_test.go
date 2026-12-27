package core

import (
	"bytes"
	"encoding/base64"
	"strings"
	"sync"
	"testing"
	"time"
)

// two gives an owner and a member of the same community.
func two(t *testing.T) (ana, beto *peer, space, general string) {
	t.Helper()
	ana, beto = newPeer(t, "Ana"), newPeer(t, "Beto")
	space, general = community(t, ana)
	beto.joinWith(ana.inviteTo(space))
	until(t, "both in", func() bool { return ana.members(space) == 2 && beto.members(space) == 2 })
	return
}

func (p *peer) view(space string) (v *SpaceView) {
	p.under(func() { v = p.spaceView(space) })
	return
}

func (p *peer) fails(space, room string, d Draft, code string) {
	p.t.Helper()
	if _, err := p.Send(space, room, d); err == nil || err.Error() != code {
		p.t.Fatalf("%s sent %q in %s: got %v, want %s", p.name, d.Text, room, err, code)
	}
}

func TestThreads(t *testing.T) {
	t.Parallel()
	ana, beto, space, general := two(t)
	root := ana.say(space, general, "¿Quién trae la pizza?")
	room := general + "/" + root.ID
	until(t, "beto sees it", func() bool { return beto.has(space, general, root.Text) })
	beto.say(space, room, "yo")
	until(t, "ana reads the thread", func() bool { return ana.has(space, room, "yo") })
	if ana.has(space, general, "yo") {
		t.Fatal("the answer is in the channel too")
	}
	m, err := ana.MessageByID(space, root.ID)
	if err != nil || m.Side == nil || m.Side.N != 1 || m.Side.Unread != 1 || !m.Side.Follow || m.Side.Name != root.Text {
		t.Fatalf("thread line: %+v %v", m.Side, err)
	}
	threads := ana.view(space)
	found := false
	for _, c := range threads.Channels {
		found = found || c.ID == general && len(c.Threads) == 1 && c.N == 0
	}
	if !found {
		t.Fatal("the thread is not under its channel, or counts as unread there")
	}
	until(t, "a notice for whoever started it", func() bool {
		for _, n := range ana.got("notify") {
			if n.(Notice).Ch == room {
				return true
			}
		}
		return false
	})
	ana.MarkRead(space, room)
	if v, _ := ana.Thread(space, room); v.Unread != 0 {
		t.Fatal("still unread")
	}
	// A name and closing it: only its author or a moderator.
	name, yes, no := "Pizza del viernes", true, false
	if err := beto.SetThread(space, room, &name, nil); err == nil {
		t.Fatal("beto renamed the thread of someone else")
	}
	if err := ana.SetThread(space, room, &name, &yes); err != nil {
		t.Fatal(err)
	}
	until(t, "closed for beto", func() bool {
		v, _ := beto.Thread(space, room)
		return v != nil && v.Closed && v.Name == name
	})
	beto.fails(space, room, Draft{Text: "tarde"}, "thread_closed")
	if err := ana.SetThread(space, room, nil, &no); err != nil {
		t.Fatal(err)
	}
	until(t, "open again", func() bool { v, _ := beto.Thread(space, room); return v != nil && !v.Closed })
	beto.say(space, room, "ahora sí")
	// Threads do not hang from answers.
	until(t, "ana reads", func() bool { return ana.has(space, room, "ahora sí") })
	page, _ := ana.Messages(space, room, "", "", 10)
	ana.fails(space, general+"/"+page.Msgs[0].ID, Draft{Text: "x"}, "no_message")
	// The first message goes; what the others said stays until a moderator deletes the thread.
	if err := ana.Delete(space, []string{root.ID}); err != nil {
		t.Fatal(err)
	}
	if v, err := ana.Thread(space, room); err != nil || v.N != 2 || v.By != "" || v.Name != name {
		t.Fatalf("%+v %v", v, err)
	}
	if err := ana.DeleteThread(space, room); err != nil {
		t.Fatal(err)
	}
	until(t, "gone for beto", func() bool { _, err := beto.Thread(space, room); return err != nil })
	if q, _ := beto.Threads(space, general, ThreadQuery{}); q.Total != 0 {
		t.Fatal("still listed")
	}
}

func TestForum(t *testing.T) {
	t.Parallel()
	ana, beto, space, _ := two(t)
	forum, err := ana.PutChannel(space, Channel{Type: ChForum, Name: "ideas"})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "forum arrives", func() bool { return beto.channel(space, "ideas") == forum })
	beto.fails(space, forum, Draft{Text: "sin título"}, "no_title")
	post, err := beto.Send(space, forum, Draft{Title: "Cambiar el logo", Text: "Que sea un gato"})
	if err != nil || post.Title != "Cambiar el logo" {
		t.Fatal(err, post)
	}
	if _, err := beto.Send(space, forum, Draft{Title: "Otra cosa", Text: "nada que ver"}); err != nil {
		t.Fatal(err)
	}
	until(t, "ana sees two posts", func() bool { q, _ := ana.Threads(space, forum, ThreadQuery{}); return q != nil && q.Total == 2 })
	ana.say(space, forum+"/"+post.ID, "me gusta")
	q, _ := ana.Threads(space, forum, ThreadQuery{})
	if q.List[0].ID != post.ID || q.List[0].N != 1 || q.List[0].Root == nil || q.List[0].Root.Title != post.Title {
		t.Fatalf("%+v", q.List[0])
	}
	if q, _ := ana.Threads(space, forum, ThreadQuery{Text: "GATÓ logo"}); q.Total != 1 {
		t.Fatal("search in posts", q.Total)
	}
	if err := ana.Pin(space, post.ID, true); err != nil {
		t.Fatal(err)
	}
	if q, _ := ana.Threads(space, forum, ThreadQuery{}); q.Total != 2 {
		t.Fatal("pinning made a post")
	}
	r := ana.Search(Query{Space: space, Text: "gusta"})
	if r.Total != 1 || r.Hits[0].Msg.Thread != post.ID {
		t.Fatalf("%+v", r)
	}
}

func TestThreadsOfPrivateChannels(t *testing.T) {
	t.Parallel()
	ana, beto, space, _ := two(t)
	ch, err := ana.PutChannel(space, Channel{Type: ChText, Name: "secreto", Ov: map[string]Override{everyone: {Deny: PView}}})
	if err != nil {
		t.Fatal(err)
	}
	root := ana.say(space, ch, "raíz oculta")
	ana.say(space, ch+"/"+root.ID, "respuesta oculta")
	name := "nombre oculto"
	if err := ana.SetThread(space, ch+"/"+root.ID, &name, nil); err != nil {
		t.Fatal(err)
	}
	if v, _ := ana.Thread(space, ch+"/"+root.ID); v.Name != name || v.N != 1 {
		t.Fatalf("%+v", v)
	}
	until(t, "beto has the events", func() bool {
		var same bool
		beto.under(func() { b := beto.spaces[space].digest(); ana.under(func() { same = b == ana.spaces[space].digest() }) })
		return same
	})
	beto.under(func() {
		for _, ev := range beto.spaces[space].order {
			if bytes.Contains(ev.body, []byte("ocult")) || bytes.Contains(ev.body, []byte(root.ID)) && ev.Type == "msg" {
				t.Errorf("%s is readable: %s", ev.Type, ev.body)
			}
		}
	})
	if _, err := beto.Threads(space, ch, ThreadQuery{}); err == nil {
		t.Fatal("beto lists the threads of a private channel")
	}
}

func TestAutomaticFilters(t *testing.T) {
	t.Parallel()
	ana, beto, space, general := two(t)
	if err := beto.SetAutomod(space, Automod{Links: true}); err == nil {
		t.Fatal("beto changed the filters")
	}
	set := func(a Automod) {
		t.Helper()
		if err := ana.SetAutomod(space, a); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
		until(t, "filters arrive", func() (same bool) {
			ana.under(func() {
				a := ana.spaces[space].digest()
				beto.under(func() { same = a == beto.spaces[space].digest() })
			})
			return
		})
	}
	set(Automod{Words: []string{"Tonto", "*estafa*", "圣诞"}, Links: true, Sites: []string{"https://www.wikipedia.org/x"}, Invites: true, Mentions: 2})
	for text, rule := range map[string]string{
		"eres TÓNTO.":                              "mod_words",
		"t-o-n-t-o no cuenta, pero tonto sí":       "mod_words",
		"una megaestafas":                          "mod_words",
		"今天圣诞快乐":                                   "mod_words",
		"mira https://malo.example/a":              "mod_links",
		"mira www.malo.example":                    "mod_links",
		"entra vholta:j.AAAA":                      "mod_invites",
		"<@a> <@b> <@&c>":                          "mod_mentions",
		"https://wikipedia.org.malo.example/tonta": "mod_links",
	} {
		beto.fails(space, general, Draft{Text: text}, rule)
	}
	beto.fails(space, general, Draft{Poll: &Poll{Q: "¿es tonto?", Opts: []string{"a", "b"}}}, "mod_words")
	ok := beto.say(space, general, "tontería en https://es.wikipedia.org/wiki/Gato")
	if err := beto.Edit(space, ok.ID, "tonto"); err == nil || err.Error() != "mod_words" {
		t.Fatal("editing goes around the filter", err)
	}
	ana.say(space, general, "yo modero: tonto https://malo.example")

	// Someone with a changed app sends it anyway: nobody shows it, and the log says so.
	var forged *Event
	beto.under(func() {
		s := beto.spaces[space]
		var err error
		if forged, err = beto.act(s, "msg", &bMsg{Ch: general, Text: "compra en https://malo.example"}); err != nil {
			t.Error(err)
		}
	})
	until(t, "it is in the log of the filters", func() bool {
		a, err := ana.Admin(space)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range a.Audit {
			if x.Type == "filter" && x.ID == forged.ID && x.By == beto.me && strings.Contains(string(x.Body), `"links"`) {
				return true
			}
		}
		return false
	})
	if _, err := ana.MessageByID(space, forged.ID); err == nil {
		t.Fatal("the forged message is shown")
	}

	set(Automod{Flood: 3})
	for i := 0; i < 3; i++ {
		if i == 0 {
			beto.say(space, general, "uno")
		} else {
			beto.say(space, general, "más")
		}
	}
	beto.fails(space, general, Draft{Text: "cuatro"}, "mod_flood")
	set(Automod{Wait: 10})
	beto.fails(space, general, Draft{Text: "recién llegado"}, "mod_wait")
	set(Automod{})
	beto.say(space, general, "libre")
	if ana.view(space).Auto != nil {
		t.Fatal("empty filters stay")
	}
}

const dot = "R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"

func TestStickersAndPreviews(t *testing.T) {
	t.Parallel()
	ana, beto, space, general := two(t)
	raw, _ := base64.StdEncoding.DecodeString(dot)
	f, err := ana.AddFile(bytes.NewReader(raw), "gato.gif", "image/gif")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := beto.PutAsset(space, Asset{Kind: AssetSticker, Name: "x", File: *f}); err == nil {
		t.Fatal("beto added a sticker")
	}
	if _, err := ana.PutAsset(space, Asset{Kind: AssetSound, Name: "x", File: *f}); err == nil {
		t.Fatal("a picture is not a sound")
	}
	id, err := ana.PutAsset(space, Asset{Kind: AssetSticker, Name: "Gato", Emoji: "🐱", File: *f})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "beto has the sticker", func() bool { v := beto.view(space); return len(v.Assets) == 1 && v.Assets[0].ID == id })
	file, _ := beto.Asset(space, id)
	done := make(chan error, 1)
	if err := beto.Fetch(space, file, done); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	m, err := beto.Send(space, general, Draft{Kind: AssetSticker, Files: []File{file}})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "ana sees the sticker", func() bool {
		v, err := ana.MessageByID(space, m.ID)
		return err == nil && v.Kind == AssetSticker && v.Have[0]
	})
	if err := ana.DeleteAsset(space, id); err != nil {
		t.Fatal(err)
	}
	until(t, "taken away", func() bool { return len(beto.view(space).Assets) == 0 })

	link := "https://ejemplo.example/nota?a=1"
	pv := Preview{URL: link, Title: "Una  nota", Image: "data:image/gif;base64," + dot}
	m, err = beto.Send(space, general, Draft{Text: "lee " + link, Previews: []Preview{pv, {URL: "https://otro.example", Title: "no está"}, {URL: "javascript:alert(1)", Title: "x"}}})
	if err != nil || len(m.Previews) != 1 || m.Previews[0].Title != "Una nota" {
		t.Fatal(err, m)
	}
	until(t, "ana sees the preview", func() bool { v, err := ana.MessageByID(space, m.ID); return err == nil && len(v.Previews) == 1 })
	if err := ana.DropPreviews(space, m.ID); err == nil {
		t.Fatal("ana took away the preview of someone else")
	}
	if err := beto.DropPreviews(space, m.ID); err != nil {
		t.Fatal(err)
	}
	until(t, "without preview", func() bool {
		v, _ := ana.MessageByID(space, m.ID)
		return len(v.Previews) == 0 && v.Edited == 0 && v.Text == m.Text
	})
}

func TestPlans(t *testing.T) {
	t.Parallel()
	ana, beto, space, general := two(t)
	soon := time.Now().Add(5 * time.Minute).UnixMilli()
	if _, err := beto.PutPlan(space, Plan{Title: "Fiesta", At: soon}); err == nil {
		t.Fatal("beto planned something")
	}
	if _, err := ana.PutPlan(space, Plan{Title: "Ayer", At: soon - 86400_000}); err == nil {
		t.Fatal("in the past")
	}
	hidden, _ := ana.PutChannel(space, Channel{Type: ChText, Name: "oculto", Ov: map[string]Override{everyone: {Deny: PView}}})
	if _, err := ana.PutPlan(space, Plan{Title: "Oculto", At: soon, Ch: hidden}); err == nil || err.Error() != "private_channel" {
		t.Fatal("the name of a private channel would be public", err)
	}
	id, err := ana.PutPlan(space, Plan{Title: "Noche de juegos", At: soon, Ch: general})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "beto knows", func() bool { v := beto.view(space); return len(v.Plans) == 1 && len(v.Plans[0].Going) == 1 })
	until(t, "a line in the channel", func() bool {
		page, _ := beto.Messages(space, general, "", "", 10)
		for _, m := range page.Msgs {
			if m.Kind == "plan" && m.Text == id {
				return true
			}
		}
		return false
	})
	if len(beto.got("plan")) > 0 {
		t.Fatal("reminded without asking")
	}
	if err := beto.GoToPlan(space, id, true); err != nil {
		t.Fatal(err)
	}
	until(t, "beto is reminded", func() bool {
		l := beto.got("plan")
		return len(l) == 1 && l[0].(map[string]any)["stage"] == "soon"
	})
	until(t, "ana counts two", func() bool { v := ana.view(space); return len(v.Plans) == 1 && len(v.Plans[0].Going) == 2 })
	if err := ana.DeletePlan(space, id); err != nil {
		t.Fatal(err)
	}
	until(t, "cancelled", func() bool { return len(beto.view(space).Plans) == 0 })
}

func TestBots(t *testing.T) {
	t.Parallel()
	ana, beto, space, general := two(t)
	avisos := ana.channel(space, "avisos")
	var mu sync.Mutex
	var heard []Heard
	ana.cfg.Heard = func(h Heard) { mu.Lock(); heard = append(heard, h); mu.Unlock() }
	if _, err := beto.PutBot(space, Bot{Name: "Espía", Channels: []string{general}}); err == nil {
		t.Fatal("beto added a bot")
	}
	id, err := ana.PutBot(space, Bot{Name: "Dados", Channels: []string{general}, Commands: []BotCommand{{"/Dado", "tira un dado"}, {"no vale", ""}}})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "beto sees the bot", func() bool {
		v := beto.view(space)
		return len(v.Bots) == 1 && len(v.Bots[0].Commands) == 1 && v.Bots[0].Commands[0].Name == "dado"
	})
	beto.say(space, avisos, "esto no lo oye")
	ask := beto.say(space, general, "/dado")
	until(t, "the bot hears", func() bool { mu.Lock(); defer mu.Unlock(); return len(heard) > 0 })
	if err := ana.BotSay(space, id, general, "salió 4", ask.ID); err != nil {
		t.Fatal(err)
	}
	if err := ana.BotSay(space, id, avisos, "aquí no", ""); err == nil {
		t.Fatal("the bot wrote where it is not allowed")
	}
	var said *MessageView
	until(t, "beto reads the bot", func() bool {
		page, _ := beto.Messages(space, general, "", "", 10)
		said = page.Msgs[len(page.Msgs)-1]
		return said.Text == "salió 4"
	})
	if said.Bot != id || said.BotName != "Dados" || said.From != ana.me {
		t.Fatalf("%+v", said.Message)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if len(heard) != 1 || heard[0].Text != "/dado" || heard[0].Name != "Beto" || heard[0].ChN != "general" {
		t.Fatalf("heard %+v", heard)
	}
	mu.Unlock()
	// Nobody else can speak with its face.
	beto.under(func() {
		s := beto.spaces[space]
		ev, err := beto.act(s, "msg", &bMsg{Ch: general, Text: "soy el bot", Bot: id})
		if err != nil || s.st.msgs[ev.ID] != nil {
			t.Error("a forged bot message counts", err)
		}
	})
	if err := ana.DeleteBot(space, id); err != nil {
		t.Fatal(err)
	}
	until(t, "no bot", func() bool { return len(beto.view(space).Bots) == 0 })
	if err := ana.BotSay(space, id, general, "sigo", ""); err == nil {
		t.Fatal("a bot that was taken away still writes")
	}
}

func TestTemplates(t *testing.T) {
	t.Parallel()
	ana, beto, space, general := two(t)
	role, _ := ana.PutRole(space, Role{Name: "Equipo", Color: "#ff8800", Perms: PKick, Hoist: true})
	cat, _ := ana.PutChannel(space, Channel{Type: ChCategory, Name: "Interno", Ov: map[string]Override{everyone: {Deny: PView}, role: {Allow: PView}, "u:" + beto.me: {Allow: PView}}})
	_, _ = ana.PutChannel(space, Channel{Type: ChForum, Name: "planes", Parent: cat})
	if err := ana.SetAutomod(space, Automod{Words: []string{"tonto"}}); err != nil {
		t.Fatal(err)
	}
	ana.say(space, general, "esto no se copia")
	if _, err := beto.TemplateOf(space); err == nil {
		t.Fatal("beto copied it")
	}
	tpl, err := ana.TemplateOf(space)
	if err != nil {
		t.Fatal(err)
	}
	code, err := tpl.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseTemplate("mira: \n" + code)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"", "vholta:t.", "vholta:t.AAAA", code[:len(code)/2]} {
		if _, err := ParseTemplate(c); err == nil {
			t.Fatal("bad code accepted", c[:min(len(c), 20)])
		}
	}
	id, err := beto.CreateCommunity("La copia", "", *back)
	if err != nil {
		t.Fatal(err)
	}
	v := beto.view(id)
	if len(v.Members) != 1 || len(v.Roles) != 2 || v.Roles[0].Name != "Equipo" || v.Roles[0].ID == role || v.Auto == nil || len(v.Channels) != 7 {
		t.Fatalf("%d members, %d roles, %d channels, %v", len(v.Members), len(v.Roles), len(v.Channels), v.Auto)
	}
	for _, c := range v.Channels {
		if c.Name == "planes" && (!c.Private || c.Type != ChForum || c.Parent == "" || c.Parent == cat) {
			t.Fatalf("%+v", c)
		}
		for k := range c.Ov {
			if strings.HasPrefix(k, "u:") && k != "u:"+beto.me {
				t.Fatal("someone was copied")
			}
		}
	}
	if _, err := beto.Send(id, beto.channel(id, "planes"), Draft{Title: "Hola", Text: "funciona"}); err != nil {
		t.Fatal(err)
	}
}

// Whoever moderates decides who is heard, and the permissions of a voice channel count.
func TestHushAndVoiceRules(t *testing.T) {
	t.Parallel()
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	space, _ := community(t, ana)
	ana.link(beto)
	code, err := ana.CreateInvite(space, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	beto.joinWith(code)
	until(t, "member", func() bool { return ana.members(space) == 2 && beto.members(space) == 2 })
	room, err := ana.PutChannel(space, Channel{Name: "Sala", Type: ChVoice})
	if err != nil {
		t.Fatal(err)
	}
	until(t, "channel", func() bool { return beto.JoinVoice(space, room, VoiceFlags{}) == nil })
	if err := ana.JoinVoice(space, room, VoiceFlags{}); err != nil {
		t.Fatal(err)
	}
	seen := func(p *peer, user string) (v VoiceUser, ok bool) {
		p.Engine.mu.Lock()
		defer p.Engine.mu.Unlock()
		for _, v := range p.voiceView(space) {
			if v.User == user {
				return v, true
			}
		}
		return
	}
	until(t, "both inside", func() bool { _, a := seen(ana, beto.me); _, b := seen(beto, ana.me); return a && b })
	if beto.Hush(space, ana.me, true) == nil {
		t.Fatal("someone without the permission silenced the owner")
	}
	if err := ana.Hush(space, beto.me, true); err != nil {
		t.Fatal(err)
	}
	until(t, "both know", func() bool { a, _ := seen(ana, beto.me); b, _ := seen(beto, beto.me); return a.Hush && b.Hush })
	if err := ana.Hush(space, beto.me, false); err != nil {
		t.Fatal(err)
	}
	until(t, "heard again", func() bool { b, ok := seen(beto, beto.me); return ok && !b.Hush && !b.Blind })
	if _, err := ana.PutChannel(space, Channel{ID: room, Name: "Sala", Type: ChVoice, Ov: map[string]Override{everyone: {Deny: PSpeak | PVideo}}}); err != nil {
		t.Fatal(err)
	}
	until(t, "only listens", func() bool {
		b, _ := seen(beto, beto.me)
		a, _ := seen(beto, ana.me)
		return b.Hush && b.Blind && !a.Hush
	})
	if _, err := ana.PutChannel(space, Channel{ID: room, Name: "Sala", Type: ChVoice, Ov: map[string]Override{everyone: {Deny: PConnect}}}); err != nil {
		t.Fatal(err)
	}
	until(t, "out of the call", func() bool { _, in := seen(ana, beto.me); return !in && len(beto.got("voice.out")) == 1 })
}
