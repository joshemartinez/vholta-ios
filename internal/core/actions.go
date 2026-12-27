package core

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

var (
	errNoPerm    = errors.New("no_permission")
	errEmpty     = errors.New("empty")
	errGroupFull = errors.New("group_full")
)

func contextTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, d)
}

// act signs, stores and spreads something we did in a space.
func (e *Engine) act(s *Space, typ string, body any) (*Event, error) {
	if e.closed {
		return nil, errClosed
	}
	ev, err := s.make(e.id, typ, body)
	if err != nil {
		return nil, err
	}
	if err := s.commit(ev); err != nil {
		return nil, err
	}
	e.changed(s, []*Event{ev}, false, true)
	if s.Kind == KindDM {
		e.sendDirect(s, ev)
	} else {
		e.floodEvent(s, ev)
	}
	e.leaveInNodes(s)
	return ev, nil
}

func (e *Engine) space(id string) (*Space, error) {
	s := e.spaces[id]
	if s == nil || e.closed {
		return nil, errNoSpace
	}
	return s, nil
}

func (e *Engine) with(id string, need uint32, fn func(s *Space) error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.space(id)
	if err != nil {
		return err
	}
	if need != 0 && s.st.permsAt(e.me, nil, time.Now().UnixMilli())&need == 0 {
		return errNoPerm
	}
	return fn(s)
}

// ---------------------------------------------------------------------------
// Creating, joining and leaving
// ---------------------------------------------------------------------------

func (e *Engine) adoptSpace(s *Space, genesis *Event) error {
	en := &entry{ID: s.ID, Kind: s.Kind, Peer: s.Peer, Secret: s.secret, Keys: s.keys, ChKeys: s.chKeys, Added: time.Now().UnixMilli(),
		Device: s.device, Home: e.cfg.Device}
	if s.Kind == KindDM {
		en.Secret, en.Keys, en.ChKeys = nil, nil, nil
	}
	log, err := e.cfg.Store.OpenLog(s.ID)
	if err != nil {
		return err
	}
	s.log = log
	if s.Kind == KindDM {
		if err := s.load(log); err != nil { // the conversation may have been here before
			return err
		}
	} else if err := log.Rewrite(nil); err != nil {
		return err
	}
	if genesis != nil {
		if genesis.Author == e.me {
			if err := s.commit(genesis); err != nil {
				return err
			}
		} else {
			if s.add(genesis) != addOK {
				return errBadEvent
			}
			s.remember([]*Event{genesis})
			s.settle()
		}
	}
	e.spaces[s.ID], e.entries[s.ID] = s, en
	if s.Kind == KindCommunity && indexOf(e.rail, s.ID) < 0 {
		e.rail = append(e.rail, s.ID)
	}
	e.save()
	e.tagsChanged()
	e.touch(s.ID)
	return nil
}

func (e *Engine) found(kind, name, icon string, members []string) (*Space, error) {
	secret := randBytes(32)
	device := newDevice()
	tmp := newSpace("", kind, e.me, device, secret)
	ev, err := tmp.make(e.id, "genesis", &bGenesis{Kind: kind, Name: name, Icon: icon, Members: members, Nonce: randID(12)})
	if err != nil {
		return nil, err
	}
	s := newSpace(spaceIDFromGenesis(kind, ev.ID), kind, e.me, device, secret)
	if err := e.adoptSpace(s, ev); err != nil {
		return nil, err
	}
	b, key, err := s.sealKeyFor(append([]string{e.me}, members...), "")
	if err != nil {
		return nil, err
	}
	s.learnKey(b.Kid, key)
	e.keepKeys(s)
	_, err = e.act(s, "key", b)
	return s, err
}

// Template describes the channels a new community starts with.
// Template is how a community starts: a simple list, or a copy of how another one is made.
type Template struct {
	Categories []TemplateCategory `json:"categories,omitempty"`

	Name     string    `json:"name,omitempty"` // of the community it was copied from
	Desc     string    `json:"desc,omitempty"`
	Rules    string    `json:"rules,omitempty"`
	Color    string    `json:"color,omitempty"`
	Roles    []Role    `json:"roles,omitempty"`
	Channels []Channel `json:"channels,omitempty"`
	Auto     *Automod  `json:"auto,omitempty"`
}
type TemplateCategory struct {
	Name  string   `json:"name"`
	Text  []string `json:"text"`
	Forum []string `json:"forum,omitempty"`
	Voice []string `json:"voice"`
}

func (e *Engine) CreateCommunity(name, icon string, tpl Template) (string, error) {
	name = clip(oneLine(name), 60)
	if name == "" {
		return "", errEmpty
	}
	if !okImage(icon, 96<<10) {
		return "", errors.New("bad_image")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.found(KindCommunity, name, icon, nil)
	if err != nil {
		return "", err
	}
	put := func(c *Channel) string {
		c.ID = randID(9)
		if _, err2 := e.act(s, "ch.put", c); err2 != nil {
			err = err2
		}
		return c.ID
	}
	for i, cat := range tpl.Categories {
		parent := ""
		if cat.Name != "" {
			parent = put(&Channel{Type: ChCategory, Name: cat.Name, Pos: i, Ov: map[string]Override{}})
		}
		pos := 0
		for _, n := range cat.Text {
			put(&Channel{Type: ChText, Name: n, Parent: parent, Pos: pos})
			pos++
		}
		for _, n := range cat.Forum {
			put(&Channel{Type: ChForum, Name: n, Parent: parent, Pos: pos})
			pos++
		}
		for _, n := range cat.Voice {
			put(&Channel{Type: ChVoice, Name: n, Parent: parent, Pos: pos})
			pos++
		}
	}
	if err == nil && len(tpl.Channels) > 0 {
		err = e.fill(s, &tpl)
	}
	return s.ID, err
}

// hints lists people who can open the door to a space, us first. An invite may end anywhere, so it
// never carries internet addresses.
func (e *Engine) hints(s *Space, self PeerHint) []PeerHint {
	self.Net = ""
	out := []PeerHint{self}
	var users []string
	for u := range s.st.Members {
		if x := e.people.known[u]; u != e.me && x != nil && x.onion() != "" {
			users = append(users, u)
		}
	}
	sort.Slice(users, func(i, j int) bool { return e.people.known[users[i]].Seen > e.people.known[users[j]].Seen })
	for _, u := range users {
		if len(out) < 3 {
			out = append(out, PeerHint{User: u, Onion: e.people.known[u].onion()})
		}
	}
	return out
}

// onion is where a person answered most recently.
func (x *person) onion() string {
	best, at := "", int64(-1)
	for _, d := range x.devs {
		if d.signed != nil && !d.card.Gone && d.card.Onion != "" && d.signed.TS > at {
			best, at = d.card.Onion, d.signed.TS
		}
	}
	if best == "" {
		for _, p := range x.oldPoints() {
			if p.Kind == KindTor {
				return strings.TrimSuffix(p.Addr, ".onion:80")
			}
		}
	}
	return best
}

// CreateInvite makes a new invite code. hours and uses of 0 mean no limit.
func (e *Engine) CreateInvite(space string, hours, uses int) (string, error) {
	self := e.hint()
	var code string
	err := e.with(space, PInvite|PManageSpace, func(s *Space) error {
		if s.Kind != KindCommunity {
			return errNoPerm
		}
		pub, seed := newInviteKey()
		b := &bInvite{Key: pub, Max: max(0, uses)}
		if hours > 0 {
			b.Exp = time.Now().Add(time.Duration(hours) * time.Hour).UnixMilli()
		}
		if _, err := e.act(s, "inv.put", b); err != nil {
			return err
		}
		code = InviteCode{Space: s.ID, Name: s.st.Meta.Name, Seed: seed, Peers: e.hints(s, self)}.Encode()
		return nil
	})
	return code, err
}

func (e *Engine) RevokeInvite(space, key string) error {
	return e.with(space, 0, func(s *Space) error {
		inv := s.st.Invites[key]
		if inv == nil || inv.By != e.me && s.st.base(e.me)&PManageSpace == 0 {
			return errNoPerm
		}
		_, err := e.act(s, "inv.del", &bID{ID: key})
		return err
	})
}

// Join starts joining a community. It completes as soon as any member is reachable.
func (e *Engine) Join(code string) (string, error) {
	_, found := FindCode(code)
	c, err := ParseInviteCode(found)
	if err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if s := e.spaces[c.Space]; s != nil && s.st.Members[e.me] != nil {
		return c.Space, errors.New("already_in")
	}
	en := e.entries[c.Space]
	if en == nil {
		en = &entry{ID: c.Space, Kind: KindCommunity, Added: time.Now().UnixMilli()}
		e.entries[c.Space] = en
		e.rail = append(e.rail, c.Space)
	}
	en.Joining = &joining{Code: found, Name: c.Name}
	for _, p := range c.Peers {
		if ValidUserID(p.User) && p.User != e.me {
			e.person(p.User).Hint = p
			e.node.Retry(p.User)
		}
	}
	e.save()
	e.knock(en)
	e.touch(c.Space)
	e.node.poke()
	return c.Space, nil
}

// knock asks everyone who may open the door, linked or reachable through others.
func (e *Engine) knock(en *entry) {
	c, err := ParseInviteCode(en.Joining.Code)
	if err != nil {
		return
	}
	for _, p := range c.Peers {
		e.tryJoin(en, p.User)
	}
	for _, l := range e.node.Links() {
		if e.isFriend(l.Peer) {
			e.tryJoin(en, l.Peer)
		}
	}
}

type joinReq struct {
	S    string    `json:"s"`
	Inv  string    `json:"inv"`
	Sig  string    `json:"sig"`
	Card []*Signed `json:"card,omitempty"`
}

type joinOK struct {
	S       string            `json:"s"`
	Secret  []byte            `json:"secret"`
	Keys    map[string][]byte `json:"keys"`
	Genesis []byte            `json:"genesis"`
}

type joinNo struct {
	S   string `json:"s"`
	Why string `json:"why"`
}

// tryJoin knocks on the door of someone who may be a member.
func (e *Engine) tryJoin(en *entry, user string) {
	if en.Joining == nil || en.Secret != nil {
		return
	}
	c, err := ParseInviteCode(en.Joining.Code)
	if err != nil {
		return
	}
	listed := e.isFriend(user)
	for _, p := range c.Peers {
		listed = listed || p.User == user
	}
	inv, err := inviteFromSeed(c.Seed)
	if err != nil || !listed {
		return
	}
	sig := inv.Sign("join", joinProof(c.Space, e.me))
	e.send(user, "join.req", joinReq{c.Space, inv.ID, b64.EncodeToString(sig), e.myCards()})
}

func (e *Engine) onJoin(at, typ string, body json.RawMessage, l *Link) {
	from := userOf(at)
	switch typ {
	case "join.req":
		var r joinReq
		if json.Unmarshal(body, &r) != nil {
			return
		}
		s := e.spaces[r.S]
		if s == nil || s.Kind != KindCommunity || s.st.Members[e.me] == nil {
			return
		}
		sig, err := b64.DecodeString(r.Sig)
		if err != nil || !Verify(r.Inv, "join", joinProof(s.ID, from), sig) {
			return
		}
		inv := s.st.Invites[r.Inv]
		why := ""
		switch {
		case s.st.Bans[from] != nil:
			why = "banned"
		case s.st.Members[from] != nil: // lost their copy: let them in again
		case inv == nil:
			why = "unknown_invite"
		case inv.Revoked:
			why = "revoked"
		case inv.Exp > 0 && time.Now().UnixMilli() > inv.Exp:
			why = "expired"
		case inv.Max > 0 && inv.Uses >= inv.Max:
			why = "used_up"
		}
		if why != "" {
			e.send(at, "join.no", joinNo{s.ID, why})
			return
		}
		for _, m := range r.Card {
			if m != nil && m.U == from {
				e.takeCard(m)
			}
		}
		e.guests[s.ID+"|"+from] = time.Now().Add(15 * time.Minute)
		keys := map[string][]byte{}
		if kid, k := s.key(); k != nil {
			keys[kid] = k
		}
		var genesis []byte
		for _, ev := range s.order {
			if ev.Type == "genesis" {
				genesis = appendEvent(nil, ev)
				break
			}
		}
		e.send(at, "join.ok", joinOK{s.ID, s.secret, keys, genesis})
	case "join.no":
		var r joinNo
		if json.Unmarshal(body, &r) != nil {
			return
		}
		en := e.entries[r.S]
		if en == nil || en.Joining == nil || en.Secret != nil {
			return
		}
		if r.Why == "unknown_invite" { // they may just be behind; others can still open
			en.Joining.Error = r.Why
			e.touch(r.S)
			return
		}
		name := en.Joining.Name
		e.forget(r.S)
		e.emit("join.failed", map[string]string{"space": r.S, "name": name, "why": r.Why})
	case "join.ok":
		var r joinOK
		if json.Unmarshal(body, &r) != nil || len(r.Secret) != 32 {
			return
		}
		en := e.entries[r.S]
		if en == nil || en.Joining == nil || e.spaces[r.S] != nil {
			return
		}
		genesis, _, err := readEvent(r.Genesis)
		if err != nil {
			return
		}
		genesis.rx = time.Now().UnixMilli()
		join := en.Joining
		s := newSpace(r.S, KindCommunity, e.me, newDevice(), r.Secret)
		for kid, k := range r.Keys {
			s.learnKey(kid, k)
		}
		if e.adoptSpace(s, genesis) != nil {
			return
		}
		join.Error = ""
		e.entries[r.S].Joining = join
		e.save()
		e.pull(s, at)
	}
}

// afterSync runs when we have everything the other person had.
func (e *Engine) afterSync(s *Space, from string) {
	en := e.entries[s.ID]
	if en == nil {
		return
	}
	if en.Joining != nil && en.Secret != nil {
		if s.st.Members[e.me] == nil {
			c, err := ParseInviteCode(en.Joining.Code)
			if err != nil {
				return
			}
			inv, err := inviteFromSeed(c.Seed)
			if err != nil {
				return
			}
			known := s.st.Invites[inv.ID]
			if known == nil {
				return // their copy is incomplete; keep trying with others
			}
			sig := inv.Sign("join", joinProof(s.ID, e.me))
			now := time.Now().UnixMilli()
			for id := range s.st.Channels { // what was said before us is not "unread"
				r := mark{At: now}
				if list := s.st.lists[id]; len(list) > 0 && list[len(list)-1].At >= now {
					r = mark{list[len(list)-1].At, list[len(list)-1].ID}
				}
				e.reads[s.ID+"|"+id] = r
			}
			if _, err := e.act(s, "join", &bJoin{Inv: inv.ID, Sig: b64.EncodeToString(sig)}); err != nil || s.st.Members[e.me] == nil {
				name := en.Joining.Name
				e.forget(s.ID)
				e.emit("join.failed", map[string]string{"space": s.ID, "name": name, "why": "revoked"})
				return
			}
		}
		en.Joining = nil
		e.peopleWithin(150 * time.Millisecond) // whoever let us in, before anything can happen to us
		e.save()
		e.emit("joined", s.ID)
		e.sendPresence(false)
		for _, l := range e.node.Links() {
			if l.shared[s.ID] {
				e.shareCards(l, s)
			}
		}
	}
	e.touch(s.ID)
	e.askKeys(s)
}

// forget removes every trace of a space from this device.
func (e *Engine) forget(id string) {
	if !e.acctBusy && e.acct["s|"+id] != nil {
		e.dropped[id] = true // our other devices must forget it too
	}
	if s := e.spaces[id]; s != nil {
		if e.voice.space == id {
			e.leaveVoiceLocked()
		}
		if s.log != nil {
			_ = s.log.Remove()
			_ = s.log.Close()
		}
	}
	delete(e.spaces, id)
	delete(e.entries, id)
	delete(e.pulls, id)
	delete(e.acked, id)
	if i := indexOf(e.rail, id); i >= 0 {
		e.rail = append(e.rail[:i:i], e.rail[i+1:]...)
	}
	for k := range e.reads {
		if strings.HasPrefix(k, id+"|") {
			delete(e.reads, k)
		}
	}
	e.save()
	e.tagsChanged()
	e.touch(id)
}

// Leave exits a community or group, or cancels a pending join.
func (e *Engine) Leave(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	en := e.entries[id]
	if en == nil {
		return errNoSpace
	}
	s := e.spaces[id]
	if s != nil && s.Kind == KindCommunity && s.st.Owner == e.me && !s.st.Closed && len(s.st.Members) > 1 {
		return errors.New("owner_cannot_leave")
	}
	if s != nil && s.st.Members[e.me] != nil && s.Kind != KindDM {
		_, _ = e.act(s, "leave", struct{}{})
		e.announce(s, "")
	}
	e.forget(id)
	return nil
}

// CloseCommunity deletes it for everyone. Only its owner can.
func (e *Engine) CloseCommunity(id string) error {
	return e.with(id, 0, func(s *Space) error {
		if s.Kind != KindCommunity || s.st.Owner != e.me {
			return errNoPerm
		}
		if _, err := e.act(s, "close", struct{}{}); err != nil {
			return err
		}
		return nil // it stays a while so others learn about it; the view hides it
	})
}

// ---------------------------------------------------------------------------
// Administration
// ---------------------------------------------------------------------------

func (e *Engine) UpdateMeta(id string, patch json.RawMessage) error {
	var b bMeta
	if json.Unmarshal(patch, &b) != nil {
		return errBadEvent
	}
	if b.Icon != nil && !okImage(*b.Icon, 96<<10) || b.Banner != nil && !okImage(*b.Banner, 160<<10) {
		return errors.New("bad_image")
	}
	need := PManageSpace
	return e.with(id, 0, func(s *Space) error {
		if s.Kind == KindDM && b != (bMeta{TTL: b.TTL}) || s.Kind == KindCommunity && s.st.base(e.me)&need == 0 {
			return errNoPerm
		}
		_, err := e.act(s, "meta", &b)
		return err
	})
}

func (e *Engine) PutChannel(id string, c Channel) (string, error) {
	c.Name = clip(oneLine(c.Name), 60)
	if c.Name == "" {
		return "", errEmpty
	}
	err := e.with(id, PManageChannels, func(s *Space) error {
		if c.ID == "" {
			c.ID = randID(9)
			for _, o := range s.st.Channels {
				if o.Parent == c.Parent && o.Pos >= c.Pos {
					c.Pos = o.Pos + 1
				}
			}
		}
		if _, err := e.act(s, "ch.put", &c); err != nil {
			return err
		}
		if s.st.Channels[c.ID] == nil {
			return errNoPerm
		}
		return e.fixChannelKeys(s)
	})
	return c.ID, err
}

func (e *Engine) DeleteChannel(id, ch string) error {
	return e.with(id, PManageChannels, func(s *Space) error {
		_, err := e.act(s, "ch.del", &bID{ID: ch})
		return err
	})
}

func (e *Engine) OrderChannels(id string, order json.RawMessage) error {
	var b bOrder
	if json.Unmarshal(order, &b) != nil || len(b) > maxChannels {
		return errBadEvent
	}
	return e.with(id, PManageChannels, func(s *Space) error {
		if _, err := e.act(s, "ch.order", &b); err != nil {
			return err
		}
		return e.fixChannelKeys(s) // moving into a private category changes who can read
	})
}

func (e *Engine) PutRole(id string, r Role) (string, error) {
	err := e.with(id, PManageRoles, func(s *Space) error {
		if r.ID == "" {
			r.ID, r.Pos = randID(9), 1
			top := s.st.top(e.me)
			for _, o := range s.st.Roles { // right below our own rank
				if o.Pos < top && o.Pos >= r.Pos {
					r.Pos = o.Pos + 1
				}
			}
		}
		if _, err := e.act(s, "role.put", &r); err != nil {
			return err
		}
		if s.st.Roles[r.ID] == nil {
			return errNoPerm
		}
		return e.fixChannelKeys(s)
	})
	return r.ID, err
}

func (e *Engine) DeleteRole(id, role string) error {
	return e.with(id, PManageRoles, func(s *Space) error {
		if _, err := e.act(s, "role.del", &bID{ID: role}); err != nil {
			return err
		}
		return e.fixChannelKeys(s)
	})
}

func (e *Engine) OrderRoles(id string, order json.RawMessage) error {
	var b bOrder
	if json.Unmarshal(order, &b) != nil || len(b) > maxRoles {
		return errBadEvent
	}
	return e.with(id, PManageRoles, func(s *Space) error {
		_, err := e.act(s, "role.order", &b)
		return err
	})
}

func (e *Engine) SetRoles(id, user string, roles []string) error {
	return e.with(id, PManageRoles, func(s *Space) error {
		if _, err := e.act(s, "roles", &bUser{User: user, Roles: roles}); err != nil {
			return err
		}
		return e.fixChannelKeys(s)
	})
}

func (e *Engine) SetNick(id, user, nick string) error {
	return e.with(id, 0, func(s *Space) error {
		if user == "" {
			user = e.me
		}
		need := PManageNicks
		if user == e.me {
			need |= PNick
		}
		if s.st.permsAt(e.me, nil, time.Now().UnixMilli())&need == 0 {
			return errNoPerm
		}
		_, err := e.act(s, "nick", &bUser{User: user, Nick: nick})
		return err
	})
}

func (e *Engine) Timeout(id, user string, minutes int) error {
	return e.with(id, PTimeout, func(s *Space) error {
		if !s.st.outranks(e.me, user) {
			return errNoPerm
		}
		until := int64(0)
		if minutes > 0 {
			until = time.Now().Add(time.Duration(minutes) * time.Minute).UnixMilli()
		}
		_, err := e.act(s, "timeout", &bUser{User: user, Until: until})
		return err
	})
}

// Hush stops everyone from hearing someone in the calls of a community.
func (e *Engine) Hush(id, user string, on bool) error {
	return e.with(id, PMuteMembers, func(s *Space) error {
		m := s.st.Members[user]
		if m == nil || !s.st.outranks(e.me, user) {
			return errNoPerm
		}
		if m.Hush == on {
			return nil
		}
		b := &bUser{User: user}
		if on {
			b.Until = 1
		}
		_, err := e.act(s, "hush", b)
		return err
	})
}

// Remove kicks or bans someone. Their later events stop counting and the keys change.
func (e *Engine) Remove(id, user, reason string, ban bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.space(id)
	if err != nil {
		return err
	}
	typ, need := "kick", PKick
	if ban {
		typ, need = "ban", PBan
	}
	if s.Kind == KindGroup {
		if s.st.Owner != e.me || ban {
			return errNoPerm
		}
	} else if s.Kind == KindDM || s.st.permsAt(e.me, nil, time.Now().UnixMilli())&need == 0 || s.st.Members[user] != nil && !s.st.outranks(e.me, user) {
		return errNoPerm
	}
	if !ban && s.st.Members[user] == nil {
		return errors.New("not_a_member")
	}
	last := map[string]uint64{}
	for key, log := range s.logs {
		if a, d := splitLogKey(key); a == user {
			last[d] = uint64(len(log))
		}
	}
	ev, err := e.act(s, typ, &bUser{User: user, Reason: clip(reason, 300), Last: last})
	if err != nil {
		return err
	}
	e.tellRemoved(s, user, ev)
	return e.rotateKeys(s)
}

func (e *Engine) Unban(id, user string) error {
	return e.with(id, PBan, func(s *Space) error {
		_, err := e.act(s, "unban", &bUser{User: user})
		return err
	})
}

func (e *Engine) TransferOwner(id, user string) error {
	return e.with(id, 0, func(s *Space) error {
		if s.st.Owner != e.me || s.st.Members[user] == nil {
			return errNoPerm
		}
		_, err := e.act(s, "owner", &bUser{User: user})
		return err
	})
}

func (e *Engine) PutEmoji(id, name, data string) error {
	if !okImage(data, 160<<10) || data == "" {
		return errors.New("bad_image")
	}
	return e.with(id, PManageEmoji, func(s *Space) error {
		if len(s.st.Emojis) >= maxEmojis {
			return errors.New("too_many")
		}
		eid := randID(9)
		if _, err := e.act(s, "emoji.put", &Emoji{ID: eid, Name: name, Data: data}); err != nil {
			return err
		}
		if s.st.Emojis[eid] == nil {
			return errors.New("bad_name")
		}
		return nil
	})
}

func (e *Engine) DeleteEmoji(id, emoji string) error {
	return e.with(id, 0, func(s *Space) error {
		_, err := e.act(s, "emoji.del", &bID{ID: emoji})
		return err
	})
}

// SetPublic lists the community on the boards of everyone in the mesh, or takes it off.
func (e *Engine) SetPublic(id string, on bool) error {
	return e.with(id, PManageSpace, func(s *Space) error {
		if s.Kind != KindCommunity {
			return errNoPerm
		}
		if !on {
			if seed, _ := hex.DecodeString(s.st.Meta.Door); len(seed) == 32 {
				if inv, err := inviteFromSeed(seed); err == nil {
					_, _ = e.act(s, "inv.del", &bID{ID: inv.ID})
				}
			}
			no, door := false, ""
			_, err := e.act(s, "meta", &bMeta{Public: &no, Door: &door})
			return err
		}
		if s.st.Meta.Public {
			return nil
		}
		pub, seed := newInviteKey()
		if _, err := e.act(s, "inv.put", &bInvite{Key: pub}); err != nil {
			return err
		}
		yes, door := true, hex.EncodeToString(seed)
		_, err := e.act(s, "meta", &bMeta{Public: &yes, Door: &door})
		return err
	})
}

// ---------------------------------------------------------------------------
// Keys
// ---------------------------------------------------------------------------

func (e *Engine) rotateKeys(s *Space) error {
	users := make([]string, 0, len(s.st.Members))
	for u := range s.st.Members {
		users = append(users, u)
	}
	b, key, err := s.sealKeyFor(users, "")
	if err != nil {
		return err
	}
	s.learnKey(b.Kid, key)
	// Members still need the old key to open this event if it comes through the mesh, so it is sent
	// before the new key takes over.
	old, oldKey := s.key()
	ev, err := s.make(e.id, "key", b)
	if err != nil {
		return err
	}
	if err := s.commit(ev); err != nil {
		return err
	}
	if oldKey != nil {
		now := s.st.Kid
		s.st.Kid = old
		e.flood(s, 'E', appendEvent(nil, ev))
		s.st.Kid = now
	}
	e.keepKeys(s)
	e.changed(s, []*Event{ev}, false, true)
	e.news(s)
	e.leaveInNodes(s)
	return e.fixChannelKeys(s)
}

// freshenKey makes a new key when someone who has the current one left, and every week in spaces with
// movement. Everyone entitled waits for a different time, so normally only one does it.
func (e *Engine) freshenKey(s *Space, now time.Time) {
	en := e.entries[s.ID]
	st := s.st
	if s.Kind == KindDM || en == nil || en.Joining != nil || en.Fresh || st.Closed || st.Members[e.me] == nil {
		return
	}
	weekly := st.KeyAt > 0 && st.since > 0 && now.UnixMilli()-st.KeyAt > 7*86400*1000
	if !st.Stale && !weekly || st.Kid != "" && s.keys[st.Kid] == nil {
		delete(e.staleAt, s.ID)
		return
	}
	entitled := func(u string) bool {
		return s.Kind == KindGroup || st.base(u)&(PKick|PBan|PManageSpace) != 0
	}
	if !entitled(e.me) {
		return
	}
	before := 0
	me := st.Members[e.me]
	for u, m := range st.Members {
		if u == e.me || !entitled(u) || u != st.Owner && (e.me == st.Owner || m.order > me.order) {
			continue
		}
		if x := e.people.known[u]; x != nil && x.status != "" {
			before++
		}
	}
	if x := e.people.known[e.me]; x != nil {
		for dev, d := range x.devs {
			if d.status != "" && dev < e.dev {
				before++
			}
		}
	}
	first, step := 3*time.Second, 20*time.Second
	if e.cfg.Fast {
		first, step = 300*time.Millisecond, time.Second
	}
	at, ok := e.staleAt[s.ID]
	if !ok {
		e.staleAt[s.ID] = now
		return
	}
	if now.Sub(at) >= first+time.Duration(min(before, 30))*step {
		delete(e.staleAt, s.ID)
		_ = e.rotateKeys(s)
	}
}

// fixChannelKeys gives every private channel a key and replaces it when someone lost access.
func (e *Engine) fixChannelKeys(s *Space) error {
	if s.Kind != KindCommunity || s.st.permsAt(e.me, nil, time.Now().UnixMilli())&(PManageChannels|PManageRoles|PKick|PBan) == 0 {
		return nil
	}
	ids := make([]string, 0, len(s.st.Channels))
	for id := range s.st.Channels {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		c := s.st.Channels[id]
		if c.Type == ChCategory || !s.st.private(c) {
			continue
		}
		who := s.st.viewers(c)
		if c.kid != "" && !e.leaked(s, c, who) {
			continue
		}
		b, key, err := s.sealKeyFor(who, id)
		if err != nil {
			return err
		}
		if indexOf(who, e.me) >= 0 {
			s.learnChannelKey(id, b.Kid, key)
			e.keepKeys(s)
		}
		if _, err := e.act(s, "ch.key", b); err != nil {
			return err
		}
	}
	return nil
}

// leaked tells whether the current key of a channel is in the hands of someone who may not read it.
func (e *Engine) leaked(s *Space, c *Channel, who []string) bool {
	allowed := map[string]bool{}
	for _, u := range who {
		allowed[u] = true
	}
	for i := len(s.order) - 1; i >= 0; i-- {
		if b, ok := s.order[i].val.(*bKey); ok && s.order[i].Type == "ch.key" && b.Ch == c.ID && b.Kid == c.kid {
			for u := range b.Boxes {
				if !allowed[u] {
					return true
				}
			}
			return false
		}
	}
	return true
}

type keyAsk struct {
	S  string `json:"s"`
	Ch string `json:"ch,omitempty"`
}

type keyGive struct {
	S    string            `json:"s"`
	Ch   string            `json:"ch,omitempty"`
	Keys map[string][]byte `json:"k"`
}

// askKeys requests the keys we are entitled to but did not get, for example after receiving a role.
func (e *Engine) askKeys(s *Space) {
	if s.Kind == KindDM || s.st.Members[e.me] == nil {
		return
	}
	ask := func(ch string) {
		if !e.once("key|"+s.ID+"|"+ch, 15*time.Second) {
			return
		}
		asked := false
		for _, l := range e.node.Links() {
			if l.shared[s.ID] && s.st.Members[l.Peer] != nil && (ch == "" || s.st.permsAt(l.Peer, s.st.Channels[ch], 0)&PView != 0) {
				asked = e.sendJSON(l, "key.ask", keyAsk{s.ID, ch}) || asked
			}
		}
		if at := e.farMember(s); !asked && at != "" {
			e.send(at, "key.ask", keyAsk{s.ID, ch})
		}
	}
	if s.st.Kid != "" && s.keys[s.st.Kid] == nil {
		ask("")
	}
	for id, c := range s.st.Channels {
		if c.kid != "" && s.chKeys[id][c.kid] == nil && s.st.private(c) && s.st.permsAt(e.me, c, 0)&PView != 0 {
			ask(id)
		}
	}
}

func (e *Engine) onKeys(at, typ string, body json.RawMessage) {
	from := userOf(at)
	if typ == "key.ask" {
		var a keyAsk
		if json.Unmarshal(body, &a) != nil {
			return
		}
		s := e.spaces[a.S]
		if s == nil || s.Kind == KindDM || s.st.Members[from] == nil {
			return
		}
		if a.Ch == "" {
			if kid, k := s.key(); k != nil {
				e.send(at, "key.give", keyGive{a.S, "", map[string][]byte{kid: k}})
			}
			return
		}
		c := s.st.Channels[a.Ch]
		if c == nil || s.st.permsAt(from, c, 0)&PView == 0 || len(s.chKeys[a.Ch]) == 0 {
			return
		}
		e.send(at, "key.give", keyGive{a.S, a.Ch, s.chKeys[a.Ch]})
		return
	}
	var g keyGive
	if json.Unmarshal(body, &g) != nil || len(g.Keys) > 500 {
		return
	}
	s := e.spaces[g.S]
	if s == nil || s.Kind == KindDM || s.st.Members[from] == nil {
		return
	}
	learned := false
	for kid, k := range g.Keys {
		if g.Ch == "" && kid == s.st.Kid && s.learnKey(kid, k) || g.Ch != "" && s.st.Channels[g.Ch] != nil && s.learnChannelKey(g.Ch, kid, k) {
			learned = true
		}
	}
	if learned {
		e.keepKeys(s)
		s.dirty = true
		s.settle()
		e.emit("reload", s.ID)
		e.touch(s.ID)
	}
}

// ---------------------------------------------------------------------------
// Being removed
// ---------------------------------------------------------------------------

type removed struct {
	S string `json:"s"`
	E []byte `json:"e"`
}

func (e *Engine) tellRemoved(s *Space, user string, ev *Event) {
	e.send(user, "sy.out", removed{s.ID, appendEvent(nil, ev)})
}

func (e *Engine) onRemoved(from string, body json.RawMessage) {
	var r removed
	if json.Unmarshal(body, &r) != nil {
		return
	}
	s := e.spaces[r.S]
	if s == nil {
		return
	}
	ev, _, err := readEvent(r.E)
	if err != nil || ev.Space != s.ID {
		return
	}
	e.checkRemoval(s, ev)
}

// checkRemoval drops a space when a valid event says we are out of it.
func (e *Engine) checkRemoval(s *Space, ev *Event) bool {
	kind := ev.Type
	reason := ""
	switch kind {
	case "kick", "ban":
		b, _ := ev.val.(*bUser)
		if b == nil || b.User != e.me {
			return false
		}
		need := PKick
		if kind == "ban" {
			need = PBan
		}
		if ev.Author != s.st.Owner && s.st.base(ev.Author)&need == 0 {
			return false
		}
		reason = b.Reason
	case "close":
		if ev.Author != s.st.Owner || ev.Author == e.me {
			return false
		}
	default:
		return false
	}
	name := s.st.Meta.Name
	by := ev.Author
	e.forget(s.ID)
	e.emit("removed", map[string]string{"space": s.ID, "name": name, "by": by, "kind": kind, "reason": clip(reason, 300)})
	return true
}

// ---------------------------------------------------------------------------
// Direct messages and groups
// ---------------------------------------------------------------------------

type directEvents struct {
	E []byte `json:"e"`
}

type groupOffer struct {
	S       string            `json:"s"`
	Secret  []byte            `json:"secret"`
	Keys    map[string][]byte `json:"keys"`
	Genesis []byte            `json:"genesis"`
}

// OpenDM returns the conversation with someone, creating it if needed.
func (e *Engine) OpenDM(user string) (string, error) {
	if !ValidUserID(user) || user == e.me {
		return "", errBadKey
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s, err := e.dm(user)
	if err != nil {
		return "", err
	}
	if en := e.entries[s.ID]; en.Hidden {
		en.Hidden = false
		e.saveSoon()
	}
	e.touch(s.ID)
	return s.ID, nil
}

func (e *Engine) dm(user string) (*Space, error) {
	if s := e.spaces[dmSpaceID(e.me, user)]; s != nil {
		return s, nil
	}
	s, err := newDMSpace(e.id, user, newDevice())
	if err != nil {
		return nil, err
	}
	return s, e.adoptSpace(s, nil)
}

// HideDM closes a conversation without deleting it. It comes back with the next message.
func (e *Engine) HideDM(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if en := e.entries[id]; en != nil && en.Kind == KindDM {
		en.Hidden = true
		e.saveSoon()
		e.touch(id)
	}
}

// sendDirect takes an event of a conversation to the devices of the other person and to ours.
func (e *Engine) sendDirect(s *Space, ev *Event) {
	wire := appendEvent(nil, ev)
	linked := map[string]bool{address(e.me, e.dev): true}
	theirs := false
	for _, l := range e.node.Links() {
		if l.shared[s.ID] && (l.Peer == s.Peer || l.Peer == e.me) {
			linked[l.at()] = true
			theirs = theirs || l.Peer == s.Peer
			e.sendEvents(l.at(), s, []*Event{ev}, false)
		}
	}
	for _, u := range []string{s.Peer, e.me} {
		if x := e.people.known[u]; x != nil {
			for dev, d := range x.devs {
				if at := address(u, dev); !linked[at] && d.status != "" && e.node.knowsRoute(d.rid) {
					theirs = e.directTo(at, s, wire) && u == s.Peer || theirs
				}
			}
		}
	}
	if !theirs {
		e.directTo(s.Peer, s, wire)
	}
	if len(wire) < maxMailSize-2000 {
		// If they do not confirm soon, whoever is online keeps a sealed copy for them.
		space, seq := s.ID, ev.Seq
		wait := 6 * time.Second
		if e.cfg.Fast {
			wait = 700 * time.Millisecond
		}
		time.AfterFunc(wait, func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.closed || e.acked[space][s.device] >= seq || e.node.LinkTo(s.Peer) != nil {
				return
			}
			if box := e.mailFor(s.Peer, "dm.ev", directEvents{wire}); box != nil {
				e.handOver(s.Peer, ev.ID, box)
			}
		})
	}
}

// directTo sends an event through others. Our own devices, and big events without a known way, get a
// small notice instead: they ask for the rest.
func (e *Engine) directTo(at string, s *Space, wire []byte) bool {
	if userOf(at) == e.me || len(wire) > 24<<10 && deviceOf(at) == "" {
		return e.send(at, "sy.hi", syncHello{s.ID, s.digest()})
	}
	return e.send(at, "dm.ev", directEvents{wire})
}

func (e *Engine) onDirect(at, typ string, body json.RawMessage) {
	from := userOf(at)
	switch typ {
	case "dm.ev":
		var m directEvents
		if json.Unmarshal(body, &m) != nil {
			return
		}
		id := dmSpaceID(e.me, from)
		s := e.spaces[id]
		if s == nil {
			friend := e.isFriend(from)
			if !friend && (e.people.policy == "friends" || e.people.policy == "members" && !e.common(e.me, from)) {
				return
			}
			var err error
			if s, err = e.dm(from); err != nil {
				return
			}
			if !friend {
				e.people.requests[id] = true
				e.peopleSoon()
			}
		}
		var list []*Event
		for data := m.E; len(data) > 0; {
			ev, rest, err := readEvent(data)
			if err != nil {
				break
			}
			ev.rx = time.Now().UnixMilli()
			list, data = append(list, ev), rest
		}
		e.take(s, list, at)
		e.send(at, "sy.hi", syncHello{s.ID, s.digest()})
	case "gr.offer":
		var o groupOffer
		if json.Unmarshal(body, &o) != nil || len(o.Secret) != 32 || !strings.HasPrefix(o.S, "g") || e.spaces[o.S] != nil {
			return
		}
		if !e.isFriend(from) && !e.common(e.me, from) {
			return
		}
		genesis, _, err := readEvent(o.Genesis)
		if err != nil {
			return
		}
		genesis.rx = time.Now().UnixMilli()
		s := newSpace(o.S, KindGroup, e.me, newDevice(), o.Secret)
		for kid, k := range o.Keys {
			s.learnKey(kid, k)
		}
		if e.adoptSpace(s, genesis) != nil {
			return
		}
		e.pull(s, at)
		e.emit("group.added", map[string]string{"space": s.ID, "by": from})
	}
}

// CreateGroup starts a group conversation with friends.
func (e *Engine) CreateGroup(name string, users []string) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var list []string
	for _, u := range users {
		if e.isFriend(u) && indexOf(list, u) < 0 {
			list = append(list, u)
		}
	}
	if len(list) == 0 {
		return "", errEmpty
	}
	if len(list) >= maxGroup {
		return "", errGroupFull
	}
	sort.Strings(list)
	s, err := e.found(KindGroup, clip(oneLine(name), 60), "", list)
	if err != nil {
		return "", err
	}
	for _, u := range list {
		e.offerGroup(s, u)
	}
	return s.ID, nil
}

func (e *Engine) offerGroup(s *Space, user string) {
	keys := map[string][]byte{}
	if kid, k := s.key(); k != nil {
		keys[kid] = k
	}
	for _, ev := range s.order {
		if ev.Type == "genesis" {
			e.post(user, "gr.offer", groupOffer{s.ID, s.secret, keys, appendEvent(nil, ev)})
			return
		}
	}
}

func (e *Engine) AddToGroup(id string, users []string) error {
	return e.with(id, 0, func(s *Space) error {
		if s.Kind != KindGroup {
			return errNoPerm
		}
		var additions []string
		for _, u := range users {
			if e.isFriend(u) && s.st.Members[u] == nil && indexOf(additions, u) < 0 {
				additions = append(additions, u)
			}
		}
		if len(s.st.Members)+len(additions) > maxGroup {
			return errGroupFull
		}
		for _, u := range additions {
			if _, err := e.act(s, "add", &bUser{User: u}); err != nil {
				return err
			}
			if s.st.Members[u] != nil {
				e.offerGroup(s, u)
			}
		}
		return nil
	})
}

// AcceptRequest moves a stranger's conversation to the normal list; declining deletes it.
func (e *Engine) AcceptRequest(id string, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.people.requests[id] {
		return
	}
	delete(e.people.requests, id)
	e.savePeople()
	if ok {
		e.touch(id)
	} else {
		e.forget(id)
	}
}
