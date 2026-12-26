package core

import (
	"context"
	"encoding/json"
	"net"
	"time"
)

// Two people behind routers can still connect directly: over the road they already have (Tor, or
// other people) they agree on a moment and both call at once, so each router believes the other's
// call is an answer. It shows both internet addresses, so it only happens between friends who chose
// direct connections.

type punchMsg struct {
	Token []byte   `json:"t"`
	Addrs []string `json:"a"`
}

type punchState struct {
	next  time.Time
	fails int
	busy  bool
	token []byte
}

func (e *Engine) punches() bool {
	return e.cfg.Punch != nil && e.cfg.Direct != nil && e.cfg.Direct()
}

// punchSoon plans an attempt with someone we only reach the slow way.
func (e *Engine) punchSoon(l *Link) {
	if !e.punches() || l.Kind != KindTor || !e.trusted(l.Peer) {
		return
	}
	if e.punch[l.at()] == nil {
		wait := 4 * time.Second
		if e.cfg.Fast {
			wait = 200 * time.Millisecond
		}
		e.punch[l.at()] = &punchState{next: time.Now().Add(wait)}
	}
}

func (e *Engine) punchSecond(now time.Time) {
	if !e.punches() {
		return
	}
	for at, p := range e.punch {
		l := e.node.LinkTo(at)
		if l == nil {
			if !p.busy && now.Sub(p.next) > time.Hour {
				delete(e.punch, at)
			}
			continue
		}
		if p.busy || now.Before(p.next) || kindRank(l.Kind) >= kindRank(KindNet) {
			continue
		}
		if at < address(e.me, e.dev) { // only one of the two asks
			continue
		}
		p.busy, p.token = true, randBytes(16)
		go e.punchAsk(at, p)
	}
}

func (e *Engine) punchAsk(at string, p *punchState) {
	ctx, cancel := context.WithTimeout(e.ctx, 8*time.Second)
	defer cancel()
	addrs := e.cfg.Candidates(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(addrs) == 0 || !e.send(at, "hp.ask", punchMsg{p.token, addrs}) {
		e.punchOver(at, false)
		return
	}
	time.AfterFunc(20*time.Second, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if q := e.punch[at]; q == p && p.busy && p.token != nil {
			e.punchOver(at, false) // no answer: old version, or they do not want to
		}
	})
}

func (e *Engine) punchOver(at string, ok bool) {
	p := e.punch[at]
	if p == nil {
		return
	}
	p.busy, p.token = false, nil
	if ok {
		p.fails = 0
		p.next = time.Now().Add(time.Minute)
		return
	}
	p.fails++
	p.next = time.Now().Add(min(2*time.Minute<<min(p.fails-1, 5), time.Hour))
	if e.cfg.Fast {
		p.next = time.Now().Add(2 * time.Second)
	}
}

func okAddrs(list []string) (out []string) {
	for _, a := range list {
		host, _, err := net.SplitHostPort(a)
		if ip := net.ParseIP(host); err == nil && ip != nil && !ip.IsMulticast() && !ip.IsUnspecified() && len(out) < 12 {
			out = append(out, a)
		}
	}
	return out
}

func (e *Engine) onPunch(at, typ string, body json.RawMessage) {
	var m punchMsg
	if json.Unmarshal(body, &m) != nil || len(m.Token) != 16 || !e.punches() || !e.trusted(userOf(at)) {
		return
	}
	m.Addrs = okAddrs(m.Addrs)
	if len(m.Addrs) == 0 {
		return
	}
	p := e.punch[at]
	if p == nil {
		p = &punchState{}
		e.punch[at] = p
	}
	switch typ {
	case "hp.ask":
		if p.busy || at > address(e.me, e.dev) || !e.once("hp|"+at, time.Second) {
			return
		}
		p.busy = true
		go func() {
			ctx, cancel := context.WithTimeout(e.ctx, 8*time.Second)
			defer cancel()
			addrs := e.cfg.Candidates(ctx)
			e.mu.Lock()
			ok := len(addrs) > 0 && e.send(at, "hp.ans", punchMsg{m.Token, addrs})
			if !ok {
				e.punchOver(at, false)
			}
			e.mu.Unlock()
			if ok {
				e.meet(at, m.Token, m.Addrs, false)
			}
		}()
	case "hp.ans":
		if !p.busy || string(p.token) != string(m.Token) {
			return
		}
		p.token = nil
		go e.meet(at, m.Token, m.Addrs, true)
	}
}

// meet calls at the same time as the other side and turns the result into a normal link.
func (e *Engine) meet(at string, token []byte, addrs []string, caller bool) {
	ctx, cancel := context.WithTimeout(e.ctx, 14*time.Second)
	defer cancel()
	c, err := e.cfg.Punch(ctx, [16]byte(token), addrs, caller)
	trace("punch %s: %v", at[:4], err)
	if err == nil {
		if caller {
			_, err = e.node.Greet(ctx, c, userOf(at), Endpoint{KindNet, c.RemoteAddr().String()})
		} else {
			e.node.Accept(c, KindNet, "")
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.punchOver(at, err == nil)
}
