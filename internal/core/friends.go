package core

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Friends
// ---------------------------------------------------------------------------

type friendReq struct {
	Msg  string    `json:"msg,omitempty"`
	Name string    `json:"name,omitempty"`
	Card []*Signed `json:"card,omitempty"`
}

func (e *Engine) myCards() []*Signed {
	var out []*Signed
	for _, m := range []*Signed{e.people.prof, e.people.card} {
		if m != nil {
			out = append(out, m)
		}
	}
	return out
}

func (e *Engine) hint() PeerHint {
	h := e.cfg.Self()
	h.User = e.me
	h.Onion = strings.TrimSuffix(h.Onion, ".onion")
	return h
}

// MyCode is the code others use to add us.
func (e *Engine) MyCode() string {
	h := e.hint()
	e.mu.Lock()
	defer e.mu.Unlock()
	return FriendCode{h, e.people.me.Name}.Encode()
}

// AddFriend takes a friend code, or the ID of someone we already know from a community.
func (e *Engine) AddFriend(code, msg string) (string, error) {
	code = strings.TrimSpace(code)
	user := code
	var card *FriendCode
	if !ValidUserID(code) {
		_, found := FindCode(code)
		f, err := ParseFriendCode(found)
		if err != nil {
			return "", err
		}
		card, user = &f, f.User
	}
	if user == e.me {
		return "", errors.New("thats_you")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.person(user)
	if card != nil {
		x.Hint = card.PeerHint
		if x.profile.Name == "" {
			x.profile.Name = card.Name
		}
	}
	f := e.people.friends[user]
	if f != nil && f.State == "friend" {
		return user, errors.New("already_friends")
	}
	if f != nil && f.State == "in" {
		e.befriend(user)
		return user, nil
	}
	e.people.friends[user] = &Friend{State: "out", Since: time.Now().UnixMilli()}
	delete(e.people.absent, user)
	e.beaconsStale = true
	e.unpost(user, "fr.del", "fr.req")
	e.post(user, "fr.req", friendReq{Msg: clip(msg, 200), Name: e.people.me.Name, Card: e.myCards()})
	e.savePeople()
	e.emit("friends", e.friendViews())
	e.emit("user", e.userView(user))
	e.node.Retry(user)
	return user, nil
}

func (e *Engine) befriend(user string) {
	f := e.people.friends[user]
	if f == nil {
		f = &Friend{}
		e.people.friends[user] = f
	}
	f.State, f.Since, f.Msg = "friend", time.Now().UnixMilli(), ""
	delete(e.people.requests, dmSpaceID(e.me, user))
	e.unpost(user, "fr.req", "fr.del")
	e.post(user, "fr.ok", friendReq{Name: e.people.me.Name, Card: e.myCards()})
	e.savePeople()
	e.emit("friends", e.friendViews())
	e.touch(dmSpaceID(e.me, user))
	e.newFriend(user)
}

// newFriend tells someone what only friends may know, and prepares to recognise them.
func (e *Engine) newFriend(user string) {
	e.beaconsStale = true
	e.refreshTables(time.Now())
	for _, l := range e.node.LinksTo(user) {
		if e.self.Net != "" {
			e.sendJSON(l, "net", e.self.Net)
		}
		e.updateNews(l)
		e.punchSoon(l)
	}
	e.node.Retry(user)
}

func (e *Engine) AcceptFriend(user string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if f := e.people.friends[user]; f == nil || f.State != "in" {
		return errors.New("no_request")
	}
	e.befriend(user)
	return nil
}

// RemoveFriend ends a friendship, rejects a request or takes one back.
func (e *Engine) RemoveFriend(user string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f := e.people.friends[user]
	if f == nil || f.State == "blocked" {
		return
	}
	delete(e.people.friends, user)
	e.unpost(user, "fr.req", "fr.ok")
	e.post(user, "fr.del", struct{}{})
	e.savePeople()
	e.emit("friends", e.friendViews())
}

func (e *Engine) Block(user string, on bool) {
	if !ValidUserID(user) || user == e.me {
		return
	}
	e.mu.Lock()
	f := e.people.friends[user]
	if on {
		if f != nil && f.State == "friend" {
			e.post(user, "fr.del", struct{}{})
		}
		e.people.friends[user] = &Friend{State: "blocked", Since: time.Now().UnixMilli()}
	} else if f != nil && f.State == "blocked" {
		delete(e.people.friends, user)
	}
	e.savePeople()
	e.emit("friends", e.friendViews())
	e.mu.Unlock()
	if on {
		time.AfterFunc(time.Second, func() { e.node.dropUser(user) })
	}
}

func (e *Engine) SetNote(user, note string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if f := e.people.friends[user]; f != nil {
		f.Note = clip(note, 256)
		e.savePeople()
		e.emit("friends", e.friendViews())
	}
}

func (e *Engine) onFriend(from, typ string, body json.RawMessage) {
	var r friendReq
	_ = json.Unmarshal(body, &r)
	for _, m := range r.Card {
		if m != nil && m.U == from {
			e.takeCard(m)
		}
	}
	x := e.person(from)
	if x.profile.Name == "" {
		x.profile.Name = clip(oneLine(r.Name), 32)
	}
	f := e.people.friends[from]
	switch typ {
	case "fr.req":
		switch {
		case f == nil:
			n := 0
			for _, o := range e.people.friends {
				if o.State == "in" {
					n++
				}
			}
			if n >= 200 {
				return
			}
			e.people.friends[from] = &Friend{State: "in", Since: time.Now().UnixMilli(), Msg: clip(r.Msg, 200)}
			e.emit("friend.request", e.userView(from))
		case f.State == "out" || f.State == "friend":
			e.befriend(from) // both asked, or they lost our answer
			return
		}
	case "fr.ok":
		if f == nil {
			e.post(from, "fr.del", struct{}{}) // we changed our mind meanwhile
			return
		}
		if f.State != "out" {
			return // only an answer to our own request counts
		}
		f.State, f.Since, f.Msg = "friend", time.Now().UnixMilli(), ""
		e.unpost(from, "fr.req")
		e.newFriend(from)
		e.emit("friend.accepted", e.userView(from))
	case "fr.del":
		if f == nil {
			return
		}
		delete(e.people.friends, from)
	}
	e.peopleSoon()
	e.emit("friends", e.friendViews())
	e.emit("user", e.userView(from))
}

func (e *Engine) isFriend(user string) bool {
	f := e.people.friends[user]
	return f != nil && f.State == "friend"
}

// ---------------------------------------------------------------------------
// Checking who is who
// ---------------------------------------------------------------------------

const surePrefix = "vholta:v."

// SafetyNumber is what two friends compare in person or by phone: 60 digits that come from both
// identities. If the numbers match, nobody is pretending to be the other.
func (e *Engine) SafetyNumber(user string) (digits, code string, err error) {
	if !ValidUserID(user) || user == e.me {
		return "", "", errBadKey
	}
	half := func(id string) string {
		raw, _ := hex.DecodeString(id)
		sum := sha512.Sum512(append([]byte("vh3/safety|"), raw...))
		for range 5200 { // makes it slow to look for an identity with similar digits
			sum = sha512.Sum512(append(sum[:], raw...))
		}
		out := ""
		for i := range 6 {
			b := sum[i*5 : i*5+5]
			n := uint64(b[0])<<32 | uint64(b[1])<<24 | uint64(b[2])<<16 | uint64(b[3])<<8 | uint64(b[4])
			out += fmt.Sprintf("%05d", n%100000)
		}
		return out
	}
	a, b := e.me, user
	if a > b {
		a, b = b, a
	}
	mine, _ := hex.DecodeString(e.me)
	theirs, _ := hex.DecodeString(user)
	return half(a) + half(b), seal4(surePrefix, append(append([]byte{1}, mine...), theirs...)), nil
}

// CheckSafety reads the code on the screen of a friend. It must be made of the same two identities.
func (e *Engine) CheckSafety(text string) (string, error) {
	_, code := FindCode(text)
	raw, err := open4(surePrefix, code)
	if err != nil || len(raw) != 65 || raw[0] != 1 {
		return "", errBadCode
	}
	user, other := hex.EncodeToString(raw[1:33]), hex.EncodeToString(raw[33:])
	if other != e.me {
		return user, errors.New("safety_mismatch")
	}
	return user, e.SetSure(user, true)
}

// SetSure notes that we checked someone, or takes it back.
func (e *Engine) SetSure(user string, on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	f := e.people.friends[user]
	if f == nil || f.State != "friend" {
		return errors.New("not_friends")
	}
	f.Sure = 0
	if on {
		f.Sure = time.Now().UnixMilli()
	}
	e.savePeople()
	e.emit("friends", e.friendViews())
	return nil
}
