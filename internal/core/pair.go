package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// Adding a device: the one that is in shows a code good for ten minutes, the new one calls it, both
// show the same six digits and the person confirms. Then the account travels over that link.

const devicePrefix = "vholta:d."

type PairCode struct {
	PeerHint
	Secret []byte
}

func (c PairCode) Encode() string {
	return seal4(devicePrefix, append(putHint([]byte{1}, c.PeerHint), c.Secret...))
}

func ParsePairCode(code string) (PairCode, error) {
	_, code = FindCode(code)
	raw, err := open4(devicePrefix, code)
	if err != nil {
		return PairCode{}, err
	}
	r := &reader{b: raw}
	if r.byte() != 1 {
		return PairCode{}, errBadCode
	}
	c := PairCode{PeerHint: r.hint()}
	c.Secret = append([]byte{}, r.take(16)...)
	if r.bad || !ValidUserID(c.User) {
		return PairCode{}, errBadCode
	}
	return c, nil
}

type pairAsk struct {
	Mac      []byte `json:"m"`
	Dev      string `json:"d"`
	Name     string `json:"n"`
	Platform string `json:"p"`
}

// PairGift is what the new device receives.
type PairGift struct {
	Seed  []byte               `json:"seed"`
	Items map[string]*acctItem `json:"items"`
	Cards []*Signed            `json:"cards,omitempty"`
	More  bool                 `json:"more,omitempty"`
}

type pairing struct {
	secret []byte
	until  time.Time
	link   *Link
	ask    pairAsk
}

func pairMac(secret []byte, l *Link, what string) []byte {
	h := hmac.New(sha256.New, secret)
	h.Write([]byte("vh3/pair|" + what + "|"))
	h.Write(l.session[:])
	return h.Sum(nil)
}

// pairDigits are what the person compares on both screens.
func pairDigits(secret []byte, l *Link) string {
	n := binary.BigEndian.Uint64(pairMac(secret, l, "digits")) % 1000000
	return fmt.Sprintf("%03d %03d", n/1000, n%1000)
}

// PairStart gives the code for a new device.
func (e *Engine) PairStart() string {
	h := e.hint()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pairing = &pairing{secret: randBytes(16), until: time.Now().Add(10 * time.Minute)}
	return PairCode{h, e.pairing.secret}.Encode()
}

func (e *Engine) PairStop() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.pairing; p != nil && p.link != nil {
		e.sendJSON(p.link, "pair.no", struct{}{})
	}
	e.pairing = nil
}

func (e *Engine) onPairAsk(l *Link, body json.RawMessage) {
	p := e.pairing
	var a pairAsk
	if l == nil || p == nil || p.link != nil || time.Now().After(p.until) || json.Unmarshal(body, &a) != nil || a.Dev == "" || !okDevice(a.Dev) {
		return
	}
	if !hmac.Equal(a.Mac, pairMac(p.secret, l, "ask")) {
		e.pairing = nil // someone is guessing: the code is burned
		e.emit("pair", map[string]any{"state": "failed"})
		return
	}
	p.link, p.ask = l, a
	e.emit("pair", map[string]any{"state": "ask", "name": clip(oneLine(a.Name), 40), "platform": clip(a.Platform, 20), "digits": pairDigits(p.secret, l)})
}

// PairAnswer hands the account over, or refuses.
func (e *Engine) PairAnswer(yes bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.pairing
	if p == nil || p.link == nil {
		return errors.New("pair_gone")
	}
	e.pairing = nil
	if !yes {
		e.sendJSON(p.link, "pair.no", struct{}{})
		return nil
	}
	if p.link.Closed() {
		return errors.New("pair_gone")
	}
	now := time.Now().UnixMilli()
	if !e.myDevice(e.dev) {
		e.putDevice(Device{ID: e.dev, Name: e.cfg.DeviceName, Platform: e.cfg.Platform, Added: now - 1})
	}
	e.putDevice(Device{ID: p.ask.Dev, Name: p.ask.Name, Platform: p.ask.Platform, Added: now})
	e.accountScan(now)
	e.saveAccount()
	// In pieces that fit in a frame.
	gift := PairGift{Seed: e.id.Seed(), Items: map[string]*acctItem{}, More: true}
	size := 0
	flush := func() {
		e.sendJSON(p.link, "pair.give", gift)
		gift, size = PairGift{Items: map[string]*acctItem{}, More: true}, 0
	}
	for k, it := range e.acct {
		if size+len(it.V) > 400<<10 {
			flush()
		}
		gift.Items[k] = it
		size += len(it.V) + len(k) + 40
	}
	if e.people.card != nil {
		gift.Cards = append(gift.Cards, e.people.card)
	}
	gift.More = false
	flush()
	e.emit("devices", nil)
	e.beaconsStale = true
	for _, n := range e.nodes { // from now on our nodes also keep things between our devices
		if l := e.node.LinkTo(n.User); l != nil {
			e.nodeGreeted(l)
		}
	}
	return nil
}

// PairConfig is what a device without an account needs to ask for one.
type PairConfig struct {
	Code     string
	Device   string
	Name     string
	Platform string
	DialTor  func(ctx context.Context, addr string) (net.Conn, error)
	Digits   func(digits string) // both screens must show the same
}

// PairJoin calls the device that shows the code and waits for the person to confirm there.
func PairJoin(ctx context.Context, cfg PairConfig) (*PairGift, error) {
	code, err := ParsePairCode(cfg.Code)
	if err != nil {
		return nil, err
	}
	tmp, err := NewIdentity()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	l, err := pairCall(ctx, tmp, code, cfg)
	if err != nil {
		return nil, err
	}
	defer l.Close()
	go func() { <-ctx.Done(); l.Close() }()
	say := func(typ string, body any) error {
		raw, _ := json.Marshal(body)
		data, _ := json.Marshal(wireMsg{typ, raw})
		return l.writeFrame(frMsg, data)
	}
	if err := say("pair.ask", pairAsk{pairMac(code.Secret, l, "ask"), cfg.Device, cfg.Name, cfg.Platform}); err != nil {
		return nil, err
	}
	if cfg.Digits != nil {
		cfg.Digits(pairDigits(code.Secret, l))
	}
	out := &PairGift{Items: map[string]*acctItem{}}
	for {
		typ, data, err := l.readFrame()
		if err != nil {
			if ctx.Err() != nil {
				return nil, errors.New("pair_timeout")
			}
			return nil, errors.New("pair_gone")
		}
		if typ == frPing {
			_ = l.writeFrame(frPong, nil)
			continue
		}
		var m wireMsg
		if typ != frMsg || json.Unmarshal(data, &m) != nil {
			continue
		}
		switch m.T {
		case "pair.no":
			return nil, errors.New("pair_refused")
		case "pair.give":
			var g PairGift
			if json.Unmarshal(m.B, &g) != nil {
				return nil, errBadEvent
			}
			if len(g.Seed) > 0 {
				out.Seed = g.Seed
			}
			for k, it := range g.Items {
				out.Items[k] = it
			}
			out.Cards = append(out.Cards, g.Cards...)
			if g.More {
				continue
			}
			id, err := IdentityFromSeed(out.Seed)
			if err != nil || id.ID != code.User {
				return nil, errBadKey
			}
			return out, nil
		}
	}
}

// pairCall tries every address at once and keeps the first that answers.
func pairCall(ctx context.Context, tmp *Identity, code PairCode, cfg PairConfig) (*Link, error) {
	type result struct {
		l   *Link
		err error
	}
	points := code.points()
	if len(points) == 0 {
		return nil, errors.New("unreachable")
	}
	ch := make(chan result, len(points))
	var once sync.Mutex
	won := false
	for _, ep := range points {
		go func(ep Endpoint) {
			var last error = errors.New("unreachable")
			for ctx.Err() == nil {
				once.Lock()
				done := won
				once.Unlock()
				if done {
					return
				}
				dctx, cancel := context.WithTimeout(ctx, 45*time.Second)
				var c net.Conn
				var err error
				if ep.Kind == KindTor {
					if cfg.DialTor == nil {
						cancel()
						break
					}
					c, err = cfg.DialTor(dctx, ep.Addr)
				} else {
					c, err = (&net.Dialer{Timeout: 5 * time.Second}).DialContext(dctx, "tcp", ep.Addr)
				}
				if err == nil {
					l, herr := handshake(dctx, c, handshakeConfig{id: tmp, device: "new", kind: ep.Kind, initiator: true, expect: code.User})
					if herr == nil {
						cancel()
						once.Lock()
						first := !won
						won = true
						once.Unlock()
						if first {
							ch <- result{l, nil}
						} else {
							l.Close()
						}
						return
					}
					_ = c.Close()
					err = herr
				}
				cancel()
				last = err
				if ep.Kind != KindTor { // the address is wrong or closed: trying for long is useless
					break
				}
				select {
				case <-time.After(3 * time.Second):
				case <-ctx.Done():
				}
			}
			ch <- result{nil, last}
		}(ep)
	}
	var err error
	for range points {
		select {
		case r := <-ch:
			if r.l != nil {
				return r.l, nil
			}
			err = r.err
		case <-ctx.Done():
			return nil, errors.New("pair_timeout")
		}
	}
	return nil, err
}

// Adopt loads into the storage of a new device what the other one gave. Call it before New.
func (g *PairGift) Adopt(store Storage, dev string) error {
	doc := peopleDoc{Known: map[string]*person{}, Friends: map[string]*Friend{}}
	if id, err := IdentityFromSeed(g.Seed); err == nil {
		x := &person{Devs: map[string]*Signed{}}
		for _, m := range g.Cards {
			if m != nil && m.U == id.ID && m.T == "dev" && m.D != dev && m.ok() {
				x.Devs[m.D] = m
			}
		}
		doc.Known[id.ID] = x
	}
	if err := store.SaveDoc("people", &doc); err != nil {
		return err
	}
	return store.SaveDoc("account.new", &accountDoc{g.Items})
}
