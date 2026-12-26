package core

import (
	"encoding/hex"
	"encoding/json"
	"math/rand"
	"sort"
	"strings"
	"time"
)

// Board is a public community announced across the mesh, so people nearby can find it without any
// directory server.
type Board struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Desc    string `json:"desc,omitempty"`
	Icon    string `json:"icon,omitempty"`
	Members int    `json:"members"`
	Code    string `json:"code"`
	By      string `json:"by"`
	Joined  bool   `json:"joined,omitempty"`
	at      time.Time
}

const boardFor = 12 * time.Minute

func (e *Engine) boardViews() []*Board {
	out := []*Board{}
	for _, b := range e.boards {
		c := *b
		if c.Icon != "" {
			c.Icon = "/x/board/" + b.ID + "?v=" + stamp(b.Icon)
		}
		c.Joined = e.entries[b.ID] != nil
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Members != out[j].Members {
			return out[i].Members > out[j].Members
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (e *Engine) onBoard(body []byte) {
	var m Signed
	if json.Unmarshal(body, &m) != nil || m.T != "board" || len(m.B) > 60<<10 || !m.ok() {
		return
	}
	var b Board
	if json.Unmarshal(m.B, &b) != nil || !okImage(b.Icon, 40<<10) {
		return
	}
	c, err := ParseInviteCode(b.Code)
	if err != nil || c.Space != b.ID {
		return
	}
	if d := time.Now().UnixMilli() - m.TS; d > 15*60*1000 || d < -15*60*1000 {
		return
	}
	b.Name, b.Desc, b.By, b.Members, b.at = clip(oneLine(b.Name), 60), clip(b.Desc, 300), m.U, max(1, min(b.Members, 1000000)), time.Now()
	if b.Name == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.boards) >= 300 && e.boards[b.ID] == nil {
		return
	}
	old := e.boards[b.ID]
	e.boards[b.ID] = &b
	if old == nil || old.Name != b.Name || old.Members != b.Members || old.Desc != b.Desc {
		e.emit("boards", e.boardViews())
	}
}

func (e *Engine) boardSecond(now time.Time) {
	gone := false
	for id, b := range e.boards {
		if now.Sub(b.at) > boardFor {
			delete(e.boards, id)
			gone = true
		}
	}
	if gone {
		e.emit("boards", e.boardViews())
	}
	quiet, chance := 2*time.Minute, 12
	if e.cfg.Fast {
		quiet, chance = 2*time.Second, 1
	}
	for id, s := range e.spaces {
		if s.Kind != KindCommunity || !s.st.Meta.Public || s.st.Members[e.me] == nil {
			continue
		}
		if b := e.boards[id]; b != nil && now.Sub(b.at) < quiet || rand.Intn(chance) != 0 || len(e.node.Links()) == 0 {
			continue
		}
		seed, err := hex.DecodeString(s.st.Meta.Door)
		if err != nil || len(seed) != 32 {
			continue
		}
		b := &Board{ID: id, Name: s.st.Meta.Name, Desc: s.st.Meta.Desc, Members: len(s.st.Members)}
		if len(s.st.Meta.Icon) < 40<<10 {
			b.Icon = s.st.Meta.Icon
		}
		b.Code = InviteCode{Space: id, Name: b.Name, Seed: seed, Peers: e.hints(s, PeerHint{User: e.me, Onion: strings.TrimSuffix(e.self.Onion, ".onion")})}.Encode()
		m := e.sign("board", "", b)
		raw, err := json.Marshal(m)
		if err != nil {
			continue
		}
		b.By, b.at = e.me, now
		e.boards[id] = b
		e.node.launch(pkBoard, routeID{}, routeID{}, raw)
	}
}
