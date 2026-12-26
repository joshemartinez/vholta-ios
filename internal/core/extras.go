package core

import (
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What a community has besides channels and people: threads, stickers and sounds, automatic filters,
// planned events and bots. Like everything else, each one is a signed event and every member checks
// the same rules.

const (
	ChForum = "forum" // each message is a post with its own thread

	AssetSticker = "sticker"
	AssetGIF     = "gif"
	AssetSound   = "sound"

	maxTitle    = 100
	maxPreviews = 3
	maxPlans    = 100
	maxBots     = 30
	maxHidden   = 300
	floodWindow = 10_000 // ms
)

// assetRoom is how many of each kind a community holds, and how large each one can be.
var assetRoom = map[string]struct {
	n    int
	size int64
	mime []string
}{
	AssetSticker: {120, 768 << 10, []string{"image/png", "image/webp", "image/gif", "image/jpeg"}},
	AssetGIF:     {150, 4 << 20, []string{"image/gif", "image/webp"}},
	AssetSound:   {80, 768 << 10, []string{"audio/"}},
}

// Preview is what a link looks like. Whoever sends the link makes it, so that readers do not have to
// visit the site.
type Preview struct {
	URL   string `json:"u"`
	Title string `json:"t,omitempty"`
	Desc  string `json:"d,omitempty"`
	Image string `json:"i,omitempty"` // small picture as a data URL
	W     int    `json:"w,omitempty"`
	H     int    `json:"h,omitempty"`
}

// Thread is a side conversation that hangs from a message.
type Thread struct {
	ID     string // its first message
	Ch     string
	Name   string // given on purpose; otherwise the title or the start of the first message
	Closed bool
	n      int
	last   int64
	who    map[string]int
}

// Asset is a sticker, a GIF or a sound of the community.
type Asset struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Emoji string `json:"emoji,omitempty"`
	File  File   `json:"file"`
	By    string `json:"by,omitempty"`
}

// Automod hides what breaks its rules. Everyone applies it, so there is no server to trust.
type Automod struct {
	Words    []string `json:"words,omitempty"` // "*" at the start or the end matches parts of words
	Links    bool     `json:"links,omitempty"`
	Sites    []string `json:"sites,omitempty"` // fine even when links are not
	Invites  bool     `json:"invites,omitempty"`
	Mentions int      `json:"mentions,omitempty"` // how many fit in a message
	Flood    int      `json:"flood,omitempty"`    // how many messages fit in ten seconds
	Wait     int      `json:"wait,omitempty"`     // minutes before newcomers can write
}

// Plan is something that will happen: a game night, a call, a class.
type Plan struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Desc  string   `json:"desc,omitempty"`
	At    int64    `json:"at"`
	End   int64    `json:"end,omitempty"`
	Ch    string   `json:"ch,omitempty"`
	Place string   `json:"place,omitempty"`
	By    string   `json:"by,omitempty"`
	Going []string `json:"going,omitempty"`
}

// Over tells whether an event already passed.
func (p *Plan) over(now int64) bool {
	if p.End > 0 {
		return now > p.End
	}
	return now > p.At+3*3600*1000
}

// BotCommand is something a bot answers to: "/name".
type BotCommand struct {
	Name string `json:"n"`
	Desc string `json:"d,omitempty"`
}

// Bot is a program of a member that runs on their computer. The others only know its face, what it
// answers to and where it is allowed.
type Bot struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"`
	Icon     string       `json:"icon,omitempty"`
	Desc     string       `json:"desc,omitempty"`
	Channels []string     `json:"chs"`
	Commands []BotCommand `json:"cmds,omitempty"`
	By       string       `json:"by,omitempty"`
}

// Hidden is a message that the filters kept out.
type Hidden struct {
	ID   string
	Who  string
	Ch   string
	Rule string
	At   int64
}

type (
	bThread struct {
		Ch     string  `json:"ch"`
		ID     string  `json:"id"`
		Name   *string `json:"n,omitempty"`
		Closed *bool   `json:"z,omitempty"`
		Kid    string  `json:"kid,omitempty"`
		Enc    []byte  `json:"x,omitempty"` // the name, in private channels
	}
	bGo struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	}
)

// A room is where messages are read: a channel, or a thread of it.

func roomName(ch, thread string) string {
	if thread == "" {
		return ch
	}
	return ch + "/" + thread
}

func splitRoom(room string) (ch, thread string) {
	ch, thread, _ = strings.Cut(room, "/")
	return
}

func (m *Message) room() string { return roomName(m.Ch, m.Thread) }

// ---------------------------------------------------------------------------
// Threads
// ---------------------------------------------------------------------------

func (st *State) thread(ch, id string) *Thread {
	t := st.Threads[id]
	if t == nil {
		t = &Thread{ID: id, Ch: ch, who: map[string]int{}}
		st.Threads[id] = t
	}
	return t
}

func (st *State) forum(ch string) bool {
	c := st.Channels[ch]
	return c != nil && c.Type == ChForum
}

// counted keeps the numbers of a thread when a message enters or leaves.
func (st *State) counted(m *Message, by int) {
	if m.Thread == "" {
		if st.forum(m.Ch) {
			if t := st.thread(m.Ch, m.ID); by < 0 && t.n == 0 {
				delete(st.Threads, m.ID)
			}
		}
		return
	}
	t := st.thread(m.Ch, m.Thread)
	t.n += by
	if t.who[m.From] += by; t.who[m.From] <= 0 {
		delete(t.who, m.From)
	}
	t.last = 0
	if list := st.lists[m.room()]; len(list) > 0 {
		t.last = list[len(list)-1].At
	}
	if t.n == 0 && st.msgs[t.ID] == nil {
		delete(st.Threads, t.ID)
	}
}

func (st *State) applyThread(s *Space, ev *Event, b *bThread) bool {
	c := st.Channels[b.Ch]
	if c == nil || st.Kind != KindCommunity || c.Type != ChText && c.Type != ChForum || b.ID == "" || len(b.ID) > 32 {
		return false
	}
	root, t := st.msgs[b.ID], st.Threads[b.ID]
	if root == nil && t == nil || root != nil && (root.Ch != b.Ch || root.Thread != "" || root.ev.Type != "msg") || t != nil && t.Ch != b.Ch {
		return false
	}
	mod := st.can(ev.Author, c, ev.TS, PView|PManageMessages)
	if !mod && !(root != nil && root.From == ev.Author && st.can(ev.Author, c, ev.TS, PView|PSend)) {
		return false
	}
	name := b.Name
	if b.Enc != nil {
		plain := s.openChannel(b.Ch, b.Kid, b.Enc)
		if plain == nil {
			return false
		}
		name = &plain.Title
	} else if name != nil && st.private(c) {
		return false
	}
	n := Thread{ID: b.ID, Ch: b.Ch, who: map[string]int{}}
	if t != nil {
		n = *t
	}
	if name != nil {
		n.Name = clip(oneLine(*name), maxTitle)
	}
	if b.Closed != nil {
		n.Closed = *b.Closed
	}
	st.Threads[b.ID] = &n
	return true
}

// ---------------------------------------------------------------------------
// Links
// ---------------------------------------------------------------------------

var linkText = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"'` + "`" + `]+`)

func okPreviews(list []Preview, text string) (out []Preview) {
	for _, p := range list {
		if len(out) == maxPreviews {
			break
		}
		u, err := url.Parse(p.URL)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || len(p.URL) > 2000 || !strings.Contains(text, p.URL) || !okImage(p.Image, 64<<10) {
			continue
		}
		p.Title, p.Desc = clip(oneLine(p.Title), 200), clip(oneLine(p.Desc), 400)
		p.W, p.H = max(0, min(p.W, 4000)), max(0, min(p.H, 4000))
		if p.Title != "" || p.Image != "" {
			out = append(out, p)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Automatic filters
// ---------------------------------------------------------------------------

func (a *Automod) clean() *Automod {
	n := Automod{Links: a.Links, Invites: a.Invites, Mentions: max(0, min(a.Mentions, 50)), Flood: max(0, min(a.Flood, 30)), Wait: max(0, min(a.Wait, 7*24*60))}
	for _, w := range a.Words {
		w = clip(oneLine(fold(w)), 60)
		if strings.Trim(w, "* ") != "" && len(n.Words) < 300 && indexOf(n.Words, w) < 0 {
			n.Words = append(n.Words, w)
		}
	}
	for _, d := range a.Sites {
		d = strings.ToLower(clip(oneLine(d), 100))
		if i := strings.Index(d, "://"); i >= 0 {
			d = d[i+3:]
		}
		d, _, _ = strings.Cut(strings.TrimPrefix(d, "www."), "/")
		if d != "" && len(n.Sites) < 100 && indexOf(n.Sites, d) < 0 {
			n.Sites = append(n.Sites, d)
		}
	}
	if len(n.Words) == 0 && !n.Links && !n.Invites && n.Mentions == 0 && n.Flood == 0 && n.Wait == 0 {
		return nil
	}
	return &n
}

// plainWords leaves words separated by one space, so that "t.o.n.t.o" and "TÓNTO" are easy to compare.
func plainWords(s string) string {
	var b strings.Builder
	b.WriteByte(' ')
	space := true
	for _, r := range fold(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}

func hasWord(text, word string) bool {
	core := strings.TrimSpace(plainWords(strings.Trim(word, "*")))
	if core == "" {
		return false
	}
	joined := strings.IndexFunc(core, func(r rune) bool { return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) }) >= 0
	if !joined && !strings.HasPrefix(word, "*") {
		core = " " + core
	}
	if !joined && !strings.HasSuffix(word, "*") {
		core += " "
	}
	return strings.Contains(text, core)
}

var inviteText = regexp.MustCompile(`(?i)vholta:j\.|discord\.gg/|discord(?:app)?\.com/invite/|t\.me/(?:joinchat/|\+)|chat\.whatsapp\.com/`)

// reads tells which rule the words of a message break.
func (a *Automod) reads(text string) string {
	if a.Invites && inviteText.MatchString(text) {
		return "invites"
	}
	if a.Links {
	links:
		for _, l := range linkText.FindAllString(text, 30) {
			if !strings.Contains(l, "://") {
				l = "http://" + l
			}
			u, err := url.Parse(l)
			if err != nil {
				return "links"
			}
			host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
			for _, d := range a.Sites {
				if host == d || strings.HasSuffix(host, "."+d) {
					continue links
				}
			}
			return "links"
		}
	}
	if a.Mentions > 0 {
		if n := strings.Count(text, "<@") + strings.Count(text, "@everyone") + strings.Count(text, "@here"); n > a.Mentions {
			return "mentions"
		}
	}
	if len(a.Words) > 0 {
		plain := plainWords(text)
		for _, w := range a.Words {
			if hasWord(plain, w) {
				return "words"
			}
		}
	}
	return ""
}

func (b *bMsg) allText() string {
	parts := []string{b.Text, b.Title}
	if b.Poll != nil {
		parts = append(append(parts, b.Poll.Q), b.Poll.Opts...)
	}
	for _, f := range b.Files {
		parts = append(parts, f.Name)
	}
	return strings.Join(parts, "\n")
}

// filter tells which rule keeps a message out, or nothing when it is fine.
func (st *State) filter(who string, c *Channel, ts int64, b *bMsg) string {
	a := st.Auto
	if a == nil || st.can(who, c, ts, PManageMessages) {
		return ""
	}
	if m := st.Members[who]; a.Wait > 0 && m != nil && ts < m.Joined+int64(a.Wait)*60_000 {
		return "wait"
	}
	if a.Flood > 0 {
		n := 0
		for _, t := range st.recent[who] {
			if t <= ts && ts-t < floodWindow {
				n++
			}
		}
		if n >= a.Flood {
			return "flood"
		}
	}
	return a.reads(b.allText())
}

func (st *State) wrote(who string, ts int64) {
	if st.Auto == nil || st.Auto.Flood == 0 {
		return
	}
	keep := st.recent[who][:0]
	for _, t := range st.recent[who] {
		if ts-t < 2*floodWindow {
			keep = append(keep, t)
		}
	}
	st.recent[who] = append(keep, ts)
}

func (st *State) hide(ev *Event, ch, rule string) {
	if len(st.hidden) >= maxHidden {
		st.hidden = append(st.hidden[:0:0], st.hidden[maxHidden/3:]...)
	}
	st.hidden = append(st.hidden, Hidden{ev.ID, ev.Author, ch, rule, ev.when()})
}

// ---------------------------------------------------------------------------
// Stickers and sounds, events and bots
// ---------------------------------------------------------------------------

func okFile(f *File, size int64, kinds []string) bool {
	key, err := b64.DecodeString(f.Key)
	if err != nil || len(key) != 32 || !validBlobID(f.ID) || f.Size <= 0 || f.Size > size || len(f.Name) > 200 || len(f.Wave) > 400 || !okImage(f.Thumb, 8<<10) {
		return false
	}
	for _, k := range kinds {
		if f.Mime == k || strings.HasSuffix(k, "/") && strings.HasPrefix(f.Mime, k) {
			return true
		}
	}
	return false
}

func (st *State) applyExtra(s *Space, ev *Event, has func(uint32) bool) bool {
	who, at := ev.Author, ev.TS
	if st.Kind != KindCommunity || st.Members[who] == nil {
		return false
	}
	switch b := ev.val.(type) {
	case *bThread:
		return st.applyThread(s, ev, b)

	case *Asset:
		room, ok := assetRoom[b.Kind]
		if !ok || !has(PManageEmoji) || b.ID == "" || len(b.ID) > 24 || st.Assets[b.ID] != nil || !okFile(&b.File, room.size, room.mime) || len(b.Emoji) > 64 {
			return false
		}
		n := 0
		for _, a := range st.Assets {
			if a.Kind == b.Kind {
				n++
			}
		}
		name := clip(oneLine(b.Name), 32)
		if n >= room.n || name == "" {
			return false
		}
		a := *b
		a.Name, a.By = name, who
		st.Assets[b.ID] = &a
		return true

	case *Automod:
		if !has(PManageSpace) {
			return false
		}
		st.Auto = b.clean()
		return true

	case *Plan:
		old := st.Plans[b.ID]
		if b.ID == "" || len(b.ID) > 24 || !has(PEvents) && !(old != nil && old.By == who) {
			return false
		}
		p := &Plan{ID: b.ID, Title: clip(oneLine(b.Title), maxTitle), Desc: clip(b.Desc, 1000), At: b.At, End: b.End, Place: clip(oneLine(b.Place), 200), By: who}
		if p.Title == "" || p.At <= 0 || p.End != 0 && (p.End <= p.At || p.End > p.At+30*86400*1000) || p.At > at+3*366*86400*1000 {
			return false
		}
		if b.Ch != "" { // everyone reads this, so it does not name private channels
			c := st.Channels[b.Ch]
			if c == nil || c.Type == ChCategory || st.private(c) {
				return false
			}
			p.Ch, p.Place = b.Ch, ""
		}
		if old == nil {
			if len(st.Plans) >= maxPlans && !st.forgetPlan(at) {
				return false
			}
			p.Going = []string{who}
			st.Plans[p.ID] = p
			st.notice(s, ev, "plan", p.ID)
			return true
		}
		p.By, p.Going = old.By, old.Going
		st.Plans[p.ID] = p
		return true

	case *Bot:
		old := st.Bots[b.ID]
		if b.ID == "" || len(b.ID) > 24 || old != nil && old.By != who || !has(PManageSpace) || old == nil && len(st.Bots) >= maxBots {
			return false
		}
		n := &Bot{ID: b.ID, Name: clip(oneLine(b.Name), 32), Icon: b.Icon, Desc: clip(oneLine(b.Desc), 200), By: who, Channels: []string{}}
		if n.Name == "" || !okImage(n.Icon, 64<<10) {
			return false
		}
		for _, ch := range b.Channels {
			if len(ch) <= 24 && len(n.Channels) < maxChannels && indexOf(n.Channels, ch) < 0 {
				n.Channels = append(n.Channels, ch)
			}
		}
		for _, c := range b.Commands {
			if name := commandName(c.Name); name != "" && len(n.Commands) < 40 {
				n.Commands = append(n.Commands, BotCommand{name, clip(oneLine(c.Desc), 100)})
			}
		}
		st.Bots[n.ID] = n
		return true

	case *bID:
		switch ev.Type {
		case "asset.del":
			a := st.Assets[b.ID]
			if a == nil || !has(PManageEmoji) && a.By != who {
				return false
			}
			delete(st.Assets, b.ID)
			return true
		case "plan.del":
			p := st.Plans[b.ID]
			if p == nil || !has(PEvents|PManageSpace) && p.By != who {
				return false
			}
			delete(st.Plans, b.ID)
			return true
		case "bot.del":
			x := st.Bots[b.ID]
			if x == nil || !has(PManageSpace) && x.By != who {
				return false
			}
			delete(st.Bots, b.ID)
			return true
		}
	}
	return false
}

func (st *State) forgetPlan(now int64) bool {
	var oldest *Plan
	for _, p := range st.Plans {
		if p.over(now) && (oldest == nil || p.At < oldest.At || p.At == oldest.At && p.ID < oldest.ID) {
			oldest = p
		}
	}
	if oldest != nil {
		delete(st.Plans, oldest.ID)
	}
	return oldest != nil
}

func (st *State) goes(ev *Event, b *bGo) bool {
	p := st.Plans[b.ID]
	if p == nil || st.Members[ev.Author] == nil {
		return false
	}
	i := indexOf(p.Going, ev.Author)
	if b.On == (i >= 0) || b.On && len(p.Going) >= 2000 {
		return false
	}
	n := *p
	if b.On {
		n.Going = append(append([]string{}, p.Going...), ev.Author)
	} else {
		n.Going = append(append([]string{}, p.Going[:i]...), p.Going[i+1:]...)
	}
	st.Plans[b.ID] = &n
	return true
}

func commandName(s string) string {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "/"))
	if s == "" || utf8.RuneCountInString(s) > 24 {
		return ""
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
			return ""
		}
	}
	return s
}

// bot gives a bot that may write in a channel: registered by who signs, still a member, and allowed there.
func (st *State) bot(id, who, ch string) *Bot {
	b := st.Bots[id]
	if b == nil || b.By != who || st.Members[who] == nil || indexOf(b.Channels, ch) < 0 {
		return nil
	}
	return b
}

func (st *State) sortedPlans(now int64) []*Plan {
	out := []*Plan{}
	for _, p := range st.Plans {
		if !p.over(now) {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At < out[j].At
		}
		return out[i].ID < out[j].ID
	})
	return out
}
