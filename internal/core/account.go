package core

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// The same account can live in several devices. Each one has its own logs, addresses and keys; what
// they share (friends, communities, what was read...) is a set of items where the last change wins.
// Items only travel between devices of the same person.

type acctItem struct {
	V json.RawMessage `json:"v,omitempty"` // nothing: it was removed
	T int64           `json:"t"`
}

type accountDoc struct {
	Items map[string]*acctItem `json:"items"`
}

// Device is one of the devices of this account.
type Device struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"`
	Added    int64  `json:"added"`
	This     bool   `json:"this,omitempty"`
	Online   bool   `json:"online,omitempty"`
	Seen     int64  `json:"seen,omitempty"`
}

type acctFriend struct {
	Friend
	Hint PeerHint `json:"hint"`
}

type acctSpace struct {
	Kind   string            `json:"kind"`
	Peer   string            `json:"peer,omitempty"`
	Secret []byte            `json:"secret,omitempty"`
	Added  int64             `json:"added"`
	Hidden bool              `json:"hidden,omitempty"`
	Mute   int64             `json:"mute,omitempty"`
	Notify string            `json:"notify,omitempty"`
	ChMute map[string]string `json:"chMute,omitempty"`
}

type acctKeys struct {
	Keys   map[string][]byte            `json:"k,omitempty"`
	ChKeys map[string]map[string][]byte `json:"c,omitempty"`
}

type acctStatus struct {
	Status string `json:"s"`
	Text   string `json:"t,omitempty"`
	Policy string `json:"p"`
}

func (e *Engine) loadAccount() error {
	var doc accountDoc
	if _, err := e.cfg.Store.LoadDoc("account", &doc); err != nil {
		return err
	}
	e.acct = doc.Items
	if e.acct == nil {
		e.acct = map[string]*acctItem{}
	}
	return nil
}

func (e *Engine) saveAccount() {
	if err := e.cfg.Store.SaveDoc("account", &accountDoc{e.acct}); err != nil {
		e.emit("error", map[string]string{"code": "save_failed", "detail": err.Error()})
	}
}

// shared tells whether there is more than one device.
func (e *Engine) sharedAccount() bool {
	n := 0
	for k, it := range e.acct {
		if strings.HasPrefix(k, "dv|") && it.V != nil {
			n++
		}
	}
	return n > 1
}

func (e *Engine) myDevice(dev string) bool {
	it := e.acct["dv|"+dev]
	return it != nil && it.V != nil
}

// accountNow describes the whole account as items.
func (e *Engine) accountNow() map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	put := func(key string, v any) {
		if raw, err := json.Marshal(v); err == nil {
			out[key] = raw
		}
	}
	p := &e.people
	if p.prof != nil {
		put("prof", p.prof)
	}
	put("status", acctStatus{p.status, p.text, p.policy})
	for u, f := range p.friends {
		h := PeerHint{}
		if x := p.known[u]; x != nil {
			h = x.Hint
		}
		put("f|"+u, acctFriend{*f, h})
	}
	for id := range p.requests {
		put("q|"+id, true)
	}
	for id, en := range e.entries {
		if en.Joining != nil || en.Closed > 0 {
			continue
		}
		put("s|"+id, acctSpace{en.Kind, en.Peer, en.Secret, en.Added, en.Hidden, en.Mute, en.Notify, en.ChMute})
		if en.Kind != KindDM {
			put("k|"+id, acctKeys{en.Keys, en.ChKeys})
		}
	}
	for k, m := range e.reads {
		put("r|"+k, m)
	}
	put("rail", e.rail)
	put("folders", e.folders)
	put("nodes", e.nodes)
	for k, it := range e.acct {
		if strings.HasPrefix(k, "dv|") && it.V != nil {
			out[k] = it.V
		}
	}
	return out
}

// accountChanged compares the account with what we last told the other devices.
func (e *Engine) accountChanged() {
	if !e.sharedAccount() {
		return
	}
	if e.acctBusy {
		return
	}
	news := e.accountScan(time.Now().UnixMilli())
	if len(news) > 0 && e.myDevice(e.dev) {
		e.saveAccount()
		e.sendItems(e.me, news)
		e.nodeAccount(news)
	}
}

func (e *Engine) accountScan(now int64) map[string]*acctItem {
	cur := e.accountNow()
	news := map[string]*acctItem{}
	for k, v := range cur {
		old := e.acct[k]
		if old != nil && string(old.V) == string(v) {
			continue
		}
		t := now
		if old != nil {
			t = max(t, old.T+1)
		}
		e.acct[k] = &acctItem{v, t}
		news[k] = e.acct[k]
	}
	for k, old := range e.acct {
		if _, ok := cur[k]; !ok && old.V != nil {
			if strings.HasPrefix(k, "k|") || strings.HasPrefix(k, "s|") && !e.dropped[k[2:]] {
				continue // a space only goes away when someone asks for it
			}
			e.acct[k] = &acctItem{nil, max(now, old.T+1)}
			news[k] = e.acct[k]
		}
	}
	clear(e.dropped)
	return news
}

func (e *Engine) sendItems(to string, items map[string]*acctItem) {
	part, size := map[string]*acctItem{}, 0
	limit := 400 << 10
	if e.node.LinkTo(to) == nil {
		limit = 80 << 10
	}
	for k, it := range items {
		if size+len(it.V) > limit && size > 0 {
			e.sendOwn(to, "me.items", part)
			part, size = map[string]*acctItem{}, 0
		}
		part[k] = it
		size += len(it.V) + len(k) + 40
	}
	if len(part) > 0 {
		e.sendOwn(to, "me.items", part)
	}
}

// sendOwn writes to our other devices that are around. It never floods.
func (e *Engine) sendOwn(to, typ string, body any) {
	if deviceOf(to) != "" {
		e.send(to, typ, body)
		return
	}
	linked := map[string]bool{e.dev: true}
	for _, l := range e.node.LinksTo(e.me) {
		linked[l.Device] = true
		if e.myDevice(l.Device) {
			e.sendJSON(l, typ, body)
		}
	}
	if x := e.people.known[e.me]; x != nil {
		for dev, d := range x.devs {
			if !linked[dev] && e.myDevice(dev) && d.status != "" && e.node.knowsRoute(d.rid) {
				e.send(address(e.me, dev), typ, body)
			}
		}
	}
}

// unlinkedDevice shows a device that was taken off the account that it is out.
func (e *Engine) unlinkedDevice(l *Link) bool {
	it := e.acct["dv|"+l.Device]
	if it == nil || it.V != nil {
		return false
	}
	e.sendJSON(l, "me.items", map[string]*acctItem{"dv|" + l.Device: it})
	go l.flushClose(2 * time.Second)
	return true
}

// burnCard replaces the card of a device that is out, so that nobody writes to it any more.
func (e *Engine) burnCard(dev string) {
	x := e.person(e.me)
	d := x.device(dev)
	if d.card.Gone {
		return
	}
	m := &Signed{U: e.me, D: dev, T: "dev", TS: time.Now().UnixMilli()}
	m.B, _ = json.Marshal(deviceCard{Dev: dev, Gone: true})
	m.S = e.id.Sign("msg", m.input())
	if x.Devs == nil {
		x.Devs = map[string]*Signed{}
	}
	x.Devs[dev] = m
	d.signed, d.card, d.status = m, deviceCard{Dev: dev, Gone: true}, ""
	for _, l := range e.node.Links() {
		e.sendJSON(l, "cards", []*Signed{m})
	}
	e.beaconsStale = true
}

func (e *Engine) acctVersions() map[string]int64 {
	out := map[string]int64{}
	for k, it := range e.acct {
		out[k] = it.T
	}
	return out
}

func (e *Engine) onAccount(at, typ string, body json.RawMessage) {
	if it := e.acct["dv|"+e.dev]; typ == "me.items" && it != nil {
		var items map[string]*acctItem
		if json.Unmarshal(body, &items) == nil && items["dv|"+e.dev] != nil && items["dv|"+e.dev].V == nil {
			e.applyItems(map[string]*acctItem{"dv|" + e.dev: items["dv|"+e.dev]})
			return
		}
	}
	if !e.myDevice(deviceOf(at)) {
		return // the same identity from an old backup: it must not undo what happened since
	}
	switch typ {
	case "me.have":
		var have map[string]int64
		if json.Unmarshal(body, &have) != nil {
			return
		}
		news := map[string]*acctItem{}
		for k, it := range e.acct {
			if it.T > have[k] {
				news[k] = it
			}
		}
		if len(news) > 0 {
			e.sendItems(at, news)
		}
		for k, t := range have {
			if it := e.acct[k]; (it == nil || it.T < t) && e.once("me.have|"+at, 5*time.Second) {
				e.send(at, "me.have", e.acctVersions())
				break
			}
		}
	case "me.items":
		var items map[string]*acctItem
		if json.Unmarshal(body, &items) == nil {
			e.applyItems(items)
		}
	}
}

// applyItems takes what is newer. Afterwards the state must describe itself exactly like the items,
// or the devices would keep correcting each other.
func (e *Engine) applyItems(items map[string]*acctItem) {
	keys := make([]string, 0, len(items))
	for k, it := range items {
		if old := e.acct[k]; it != nil && len(k) < 300 && (old == nil || it.T > old.T || it.T == old.T && string(it.V) > string(old.V)) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return
	}
	sort.Slice(keys, func(i, j int) bool { return itemRank(keys[i]) < itemRank(keys[j]) })
	e.acctBusy = true
	for _, k := range keys {
		e.acct[k] = items[k]
		e.applyItem(k, items[k])
	}
	e.acctBusy = false
	if !e.myDevice(e.dev) && e.acct["dv|"+e.dev] != nil {
		e.emit("unlinked", nil) // another device took this one off the account
		return
	}
	now := e.accountNow()
	for _, k := range keys {
		// What is a mixture of both sides must reach the others again; the rest only has to look the same.
		mixed := k == "rail" || k == "prof" || strings.HasPrefix(k, "k|")
		if v, ok := now[k]; ok && e.acct[k].V != nil && !mixed {
			e.acct[k] = &acctItem{v, e.acct[k].T}
		}
	}
	e.saveAccount()
	e.save()
	e.savePeople()
	e.tagsChanged()
	for _, id := range e.arrived { // what we wrote elsewhere may be waiting in our nodes
		for _, n := range e.nodes {
			if s, l := e.spaces[id], e.node.LinkTo(n.User); s != nil && l != nil {
				e.syncTopic(s, l)
			}
		}
	}
	e.arrived = nil
	e.emit("friends", e.friendViews())
	e.emit("account", nil)
}

// itemRank applies friends and spaces before what depends on them.
func itemRank(k string) int {
	switch {
	case strings.HasPrefix(k, "dv|"):
		return 0
	case strings.HasPrefix(k, "f|"):
		return 1
	case strings.HasPrefix(k, "s|"):
		return 2
	case strings.HasPrefix(k, "k|"):
		return 3
	}
	return 4
}

func (e *Engine) applyItem(k string, it *acctItem) {
	kind, id, _ := strings.Cut(k, "|")
	gone := it.V == nil
	p := &e.people
	switch kind {
	case "prof":
		var m Signed
		var pr Profile
		if !gone && json.Unmarshal(it.V, &m) == nil && m.U == e.me && m.T == "prof" && m.ok() && json.Unmarshal(m.B, &pr) == nil {
			if p.prof == nil || m.TS > p.prof.TS {
				p.prof, p.me = &m, cleanProfile(pr)
				e.emit("user", e.userView(e.me))
				e.emit("profile", p.me)
			}
		}
	case "status":
		var s acctStatus
		if !gone && json.Unmarshal(it.V, &s) == nil {
			p.policy = s.Policy
			e.setStatus(s.Status, s.Text)
			e.emit("policy", p.policy)
		}
	case "f":
		if !ValidUserID(id) {
			return
		}
		if gone {
			delete(p.friends, id)
		} else {
			var f acctFriend
			if json.Unmarshal(it.V, &f) != nil {
				return
			}
			fr := f.Friend
			p.friends[id] = &fr
			if x := e.person(id); f.Hint.User != "" && x.Hint != f.Hint {
				x.Hint = f.Hint
			}
			e.node.Retry(id)
		}
		e.emit("user", e.userView(id))
	case "q":
		if gone {
			delete(p.requests, id)
		} else {
			p.requests[id] = true
		}
		e.touch(id)
	case "s":
		if gone {
			if e.entries[id] != nil {
				e.forget(id)
			}
			return
		}
		var a acctSpace
		if json.Unmarshal(it.V, &a) != nil || a.Kind != KindDM && len(a.Secret) != 32 {
			return
		}
		en := e.entries[id]
		if en != nil && en.Joining != nil && en.Secret == nil { // the other device got in first
			delete(e.entries, id)
			en = nil
		}
		if en == nil {
			en = &entry{ID: id, Kind: a.Kind, Peer: a.Peer, Secret: a.Secret, Device: newDevice(), Home: e.cfg.Device, Fresh: true, Keys: map[string][]byte{}}
			if a.Kind == KindDM && dmSpaceID(e.me, a.Peer) != id {
				return
			}
			if a.Kind == KindDM {
				en.Fresh = false
			}
			e.entries[id] = en
			if e.openSpace(en) != nil {
				delete(e.entries, id)
				return
			}
			if en.Kind == KindCommunity && indexOf(e.rail, id) < 0 {
				e.rail = append(e.rail, id)
			}
			e.arrived = append(e.arrived, id)
		}
		en.Added, en.Hidden, en.Mute, en.Notify, en.ChMute = a.Added, a.Hidden, a.Mute, a.Notify, a.ChMute
		e.touch(id)
	case "k":
		s := e.spaces[id]
		var a acctKeys
		if gone || s == nil || json.Unmarshal(it.V, &a) != nil {
			return
		}
		learned := false
		for kid, key := range a.Keys {
			learned = s.learnKey(kid, key) || learned
		}
		for ch, list := range a.ChKeys {
			for kid, key := range list {
				learned = s.learnChannelKey(ch, kid, key) || learned
			}
		}
		if learned {
			e.keepKeys(s)
			s.dirty = true
			s.settle()
			e.emit("reload", id)
			e.touch(id)
		}
	case "r":
		var m mark
		if gone || json.Unmarshal(it.V, &m) != nil {
			return
		}
		e.reads[id] = m
		space, ch, _ := strings.Cut(id, "|")
		if s := e.spaces[space]; s != nil {
			e.unreadChanged(s, ch)
			e.emit("read", map[string]string{"space": space, "ch": ch})
		}
	case "rail":
		var list, out []string
		if gone || json.Unmarshal(it.V, &list) != nil {
			return
		}
		for _, id := range append(list, e.rail...) {
			if e.entries[id] != nil && indexOf(out, id) < 0 {
				out = append(out, id)
			}
		}
		e.rail = out
		e.emit("rail", map[string]any{"rail": e.rail, "folders": e.folders})
	case "folders":
		var list []json.RawMessage
		if !gone && json.Unmarshal(it.V, &list) == nil && len(list) <= 100 {
			e.folders = list
			e.emit("rail", map[string]any{"rail": e.rail, "folders": e.folders})
		}
	case "nodes":
		var list []*ownNode
		if !gone && json.Unmarshal(it.V, &list) == nil && len(list) <= 8 {
			e.nodes = list
			e.renewCard()
			e.emit("nodes", e.nodeViews())
		}
	case "dv":
		if gone && id != e.dev {
			e.burnCard(id)
			if l := e.node.LinkTo(address(e.me, id)); l != nil {
				go l.flushClose(300 * time.Millisecond)
			}
		}
		e.emit("devices", nil)
	}
}

// ---------------------------------------------------------------------------
// Devices
// ---------------------------------------------------------------------------

func (e *Engine) Devices() []Device {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []Device{}
	for k, it := range e.acct {
		dev, ok := strings.CutPrefix(k, "dv|")
		if !ok || it.V == nil {
			continue
		}
		d := Device{}
		if json.Unmarshal(it.V, &d) != nil {
			continue
		}
		d.ID, d.This = dev, dev == e.dev
		d.Online = d.This || e.node.LinkTo(address(e.me, dev)) != nil
		if x := e.people.known[e.me]; x != nil && x.devs[dev] != nil {
			d.Online = d.Online || x.devs[dev].status != ""
			if f := x.devs[dev].fresh; !f.IsZero() {
				d.Seen = f.UnixMilli()
			}
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		out = append(out, Device{ID: e.dev, Name: e.cfg.DeviceName, Platform: e.cfg.Platform, This: true, Online: true})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].This != out[j].This {
			return out[i].This
		}
		return out[i].Added < out[j].Added
	})
	return out
}

func (e *Engine) putDevice(d Device) {
	id := d.ID
	d.ID, d.This, d.Online, d.Seen = "", false, false, 0
	d.Name = clip(oneLine(d.Name), 40)
	raw, _ := json.Marshal(d)
	now := time.Now().UnixMilli()
	if old := e.acct["dv|"+id]; old != nil {
		now = max(now, old.T+1)
	}
	e.acct["dv|"+id] = &acctItem{raw, now}
}

func (e *Engine) RenameDevice(id, name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	it := e.acct["dv|"+id]
	if it == nil || it.V == nil {
		return errors.New("no_device")
	}
	var d Device
	if json.Unmarshal(it.V, &d) != nil || oneLine(name) == "" {
		return errEmpty
	}
	d.ID, d.Name = id, name
	e.putDevice(d)
	news := map[string]*acctItem{"dv|" + id: e.acct["dv|"+id]}
	e.saveAccount()
	e.sendItems(e.me, news)
	e.nodeAccount(news)
	e.emit("devices", nil)
	return nil
}

// RemoveDevice takes a device off the account: it erases itself the next time it meets any of ours.
// It had the keys of the account, so this is for a device we still trust or have at hand.
func (e *Engine) RemoveDevice(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	it := e.acct["dv|"+id]
	if it == nil || it.V == nil || id == e.dev {
		return errors.New("no_device")
	}
	news := map[string]*acctItem{"dv|" + id: {nil, max(time.Now().UnixMilli(), it.T+1)}}
	e.sendItems(e.me, news)
	e.nodeAccount(news)
	e.applyItems(news)
	return nil
}

// greeted runs after someone said hello.
func (e *Engine) greeted(at string, h hello, l *Link) {
	user := userOf(at)
	if user == e.me && l != nil {
		if e.sharedAccount() && e.myDevice(l.Device) {
			e.send(at, "me.have", e.acctVersions())
		}
		users := e.relevant()
		e.send(at, "cards.have", e.versions(users))
	}
	if l != nil {
		e.updateNews(l)
		e.nodeGreeted(l)
		e.punchSoon(l)
	}
}
