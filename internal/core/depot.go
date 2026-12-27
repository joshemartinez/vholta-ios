package core

import (
	"encoding/json"
	"errors"
	"time"
)

// Files for people who are away. The sender asks someone who is online to keep the sealed file; the
// key travels inside the message, so whoever keeps it cannot open it.

const (
	keepFile  = 100 << 20
	keepTotal = 1 << 30
	keepAll   = 20 << 30 // on a node of our own
)

type keptFile struct {
	ID   string   `json:"id"`
	Size int64    `json:"size"`
	From string   `json:"from"`
	To   []string `json:"to"`
	Exp  int64    `json:"exp"`
	Done bool     `json:"done"`
}

type depotDoc struct {
	Files []*keptFile `json:"files"`
}

type keepAsk struct {
	ID   string   `json:"id"`
	Size int64    `json:"n"`
	To   []string `json:"to,omitempty"`
}

func (e *Engine) loadDepot() error {
	var doc depotDoc
	if _, err := e.cfg.Store.LoadDoc("depot", &doc); err != nil {
		return err
	}
	e.depot, e.offers, e.held = map[string]*keptFile{}, map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, k := range doc.Files {
		e.depot[k.ID] = k
	}
	return nil
}

func (e *Engine) saveDepot() {
	var doc depotDoc
	for _, k := range e.depot {
		doc.Files = append(doc.Files, k)
	}
	if err := e.cfg.Store.SaveDoc("depot", &doc); err != nil {
		e.emit("error", map[string]string{"code": "save_failed", "detail": err.Error()})
	}
}

// keepElsewhere finds someone to keep the files of a message for the people who cannot take them now.
func (e *Engine) keepElsewhere(s *Space, files []File) {
	var away []string
	here := 0
	limit := 25
	if s.Kind == KindGroup {
		limit = maxGroup - 1
	}
	for u := range s.st.Members {
		if u == e.me {
			continue
		}
		if e.node.LinkTo(u) != nil {
			here++
		} else if len(away) < limit {
			away = append(away, u)
		}
	}
	if len(away) == 0 {
		return
	}
	to := ""
	if len(away) == 1 {
		to = away[0]
	}
	for _, f := range files {
		n := 0
		for _, l := range e.helpers(to) {
			node := e.ownNode(l.Peer) != nil || e.spaceNode(s, l.Peer)
			if n >= 2 && !node || s.Kind == KindCommunity && !node && here >= 3 && n >= 1 {
				continue
			}
			if e.sendJSON(l, "bk.ask", keepAsk{f.ID, f.Size, away}) {
				n++
			}
		}
	}
}

func (e *Engine) depotUsed() (total int64) {
	for _, k := range e.depot {
		total += k.Size
	}
	return total
}

func (e *Engine) onDepot(at, typ string, body json.RawMessage, l *Link) {
	from := userOf(at)
	var m keepAsk
	if json.Unmarshal(body, &m) != nil || !validBlobID(m.ID) || m.Size <= 0 || m.Size > MaxFileSize || len(m.To) > maxGroup-1 {
		return
	}
	switch typ {
	case "bk.ask":
		if l == nil || !e.trusted(from) && len(l.shared) == 0 && !e.keeper.keepsAny(m.To) {
			return
		}
		one, all := int64(keepFile), int64(keepTotal)
		if e.keeper.on {
			one, all = MaxFileSize, keepAll
		} else if e.cfg.Keep != nil && !e.cfg.Keep() {
			return
		}
		if m.Size > one || e.depotUsed()+m.Size > all {
			return
		}
		k := e.depot[m.ID]
		if k == nil {
			k = &keptFile{ID: m.ID, Size: m.Size, From: from}
			e.depot[m.ID] = k
		}
		for _, u := range m.To {
			if ValidUserID(u) && indexOf(k.To, u) < 0 && len(k.To) < 200 {
				k.To = append(k.To, u)
			}
		}
		k.Exp = time.Now().Add(mailDays * 24 * time.Hour).UnixMilli()
		e.saveDepot()
		if k.Done || e.HasFile(m.ID) {
			k.Done = true
			e.send(at, "bk.ok", keepAsk{ID: m.ID, Size: m.Size})
			return
		}
		done := make(chan error, 1)
		if e.files.fetch(m.ID, m.Size, map[string]bool{from: true}, blobKept, done) != nil {
			return
		}
		go func() {
			var err error
			select {
			case err = <-done:
			case <-e.ctx.Done():
				return
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			if err != nil {
				delete(e.depot, m.ID)
			} else {
				k.Done = true
				e.send(at, "bk.ok", keepAsk{ID: m.ID, Size: m.Size})
				for _, u := range k.To {
					if x := e.people.known[u]; x != nil && x.status != "" {
						e.send(u, "bk.have", keepAsk{ID: m.ID, Size: m.Size})
					}
				}
			}
			e.saveDepot()
		}()
	case "bk.ok":
		if e.held[m.ID] == nil {
			e.held[m.ID] = map[string]bool{}
		}
		if !e.held[m.ID][from] {
			e.held[m.ID][from] = true
			e.emit("held", map[string]any{"id": m.ID, "n": len(e.held[m.ID])})
		}
	case "bk.have":
		if e.HasFile(m.ID) {
			e.send(at, "bk.got", keepAsk{ID: m.ID, Size: m.Size})
			return
		}
		if len(e.offers) > 2000 {
			e.offers = map[string]map[string]bool{}
		}
		if e.offers[m.ID] == nil {
			e.offers[m.ID] = map[string]bool{}
		}
		e.offers[m.ID][from] = true
		e.files.moreUsers(m.ID, from)
	case "bk.got":
		k := e.depot[m.ID]
		if k == nil {
			return
		}
		if i := indexOf(k.To, from); i >= 0 {
			k.To = append(k.To[:i:i], k.To[i+1:]...)
		}
		if len(k.To) == 0 {
			e.dropKept(k.ID)
		}
		e.saveDepot()
	}
}

func (e *Engine) dropKept(id string) {
	delete(e.depot, id)
	if e.files.kind(id) == blobKept {
		e.DropFile(id)
	}
}

// tellKept lets someone who just appeared know which files wait here for them.
func (e *Engine) tellKept(at string) {
	user := userOf(at)
	n := 0
	for _, k := range e.depot {
		if k.Done && indexOf(k.To, user) >= 0 && n < 200 {
			n++
			e.send(at, "bk.have", keepAsk{ID: k.ID, Size: k.Size})
		}
	}
}

// gotFile runs when a download ends: whoever was keeping it for us can forget it.
func (e *Engine) gotFile(id string, size int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for u := range e.offers[id] {
		e.send(u, "bk.got", keepAsk{ID: id, Size: size})
	}
	delete(e.offers, id)
}

func (e *Engine) depotSecond(now time.Time) {
	if now.Unix()%60 != 0 && !e.cfg.Fast {
		return
	}
	changed := false
	for id, k := range e.depot {
		if now.UnixMilli() > k.Exp {
			e.dropKept(id)
			changed = true
		}
	}
	if changed {
		e.saveDepot()
	}
}

// Kept tells how much this device keeps for others.
func (e *Engine) Kept() (files int, bytes int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.depot), e.depotUsed()
}

var errNoNode = errors.New("no_node")
