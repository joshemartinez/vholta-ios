package core

import (
	"bytes"
	"fmt"
	"testing"
	"time"
)

func (p *peer) lending(n int, policy string) {
	p.under(func() {
		p.cfg.Lend = func() int { return n }
		p.cfg.CallRelay = func() string { return policy }
	})
}

// pieces lists what arrived from the middle of the call.
func (p *peer) pieces(from string, stream byte) (out [][]byte) {
	for _, ev := range p.got("voice.media") {
		for _, x := range ev.([]MediaPiece) {
			if x.From == from && x.Stream == stream {
				out = append(out, x.Data)
			}
		}
	}
	return
}

func (p *peer) via() (via string) {
	p.under(func() {
		if p.voice.media.joined {
			via = userOf(p.voice.media.via)
		}
	})
	return
}

func (p *peer) knows(others ...*peer) (ok bool) {
	p.under(func() {
		m := &p.voice.media
		m.mu.Lock()
		defer m.mu.Unlock()
		ok = m.joined
		for _, o := range others {
			ok = ok && m.told[address(o.me, o.Engine.dev)] != ""
		}
	})
	return
}

func state(t *testing.T, all ...*peer) func() {
	return func() {
		if !t.Failed() {
			return
		}
		for _, p := range all {
			p.under(func() {
				m := &p.voice.media
				t.Logf("%s via=%.6s joined=%v bad=%v", p.name, m.via, m.joined, m.bad)
				for _, x := range p.inCall() {
					t.Logf("   %.6s linked=%v via=%.6s offer=%d", x.user, p.node.LinkTo(x.user) != nil, x.flags.Via, x.flags.Offer)
				}
			})
		}
	}
}

func TestCallThroughNode(t *testing.T) {
	t.Parallel()
	node, ana, beto, caro := newKeeper(t), newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	all := []*peer{ana, beto, caro}
	space, _ := community(t, ana)
	room := ana.channel(space, "Sala")
	beto.joinWith(ana.inviteTo(space))
	caro.joinWith(ana.inviteTo(space))
	if err := ana.AddNode(node.NodeInfo().Code); err != nil {
		t.Fatal(err)
	}
	until(t, "claimed", func() bool { return len(ana.Nodes()) == 1 && ana.Nodes()[0].Online })
	if err := ana.UseNode(space, node.me, true); err != nil {
		t.Fatal(err)
	}
	beto.link(node) // here it has no address that they could learn from Ana
	caro.link(node)
	for i, p := range all { // Ana hides her address
		if err := p.JoinVoice(space, room, VoiceFlags{Relay: i == 0}); err != nil {
			t.Fatal(err)
		}
	}
	defer state(t, all...)()
	until(t, "everybody through the node", func() bool { return ana.via() == node.me && beto.via() == node.me && caro.via() == node.me })
	until(t, "everybody has the keys", func() bool { return ana.knows(beto, caro) && beto.knows(ana, caro) && caro.knows(ana, beto) })
	n := 0
	until(t, "the voice of Ana", func() bool {
		n++
		ana.SendMedia(StreamVoice, false, []byte(fmt.Sprint("voz ", n)))
		return len(beto.pieces(ana.me, StreamVoice)) > 0 && len(caro.pieces(ana.me, StreamVoice)) > 0
	})
	// Only Beto looks at the camera of Ana. A picture is larger than one piece.
	beto.Watch(map[string]byte{ana.me: 1})
	until(t, "Ana is asked for a whole picture", func() bool { return len(ana.got("voice.key")) > 0 })
	picture := randBytes(100 << 10)
	ana.SendMedia(StreamCam, false, randBytes(500)) // useless without the one before
	ana.SendMedia(StreamCam, true, picture)
	ana.SendMedia(StreamCam, false, []byte("delta"))
	until(t, "Beto sees it whole", func() bool {
		l := beto.pieces(ana.me, StreamCam)
		return len(l) == 2 && bytes.Equal(l[0], picture) && string(l[1]) == "delta"
	})
	if len(caro.pieces(ana.me, StreamCam)) != 0 {
		t.Fatal("it was sent to someone who does not look")
	}
	until(t, "Ana knows that someone looks", func() bool {
		for _, ev := range ana.got("voice.want") {
			if m := ev.(map[string]any); m["cam"] == true && m["screen"] == false {
				return true
			}
		}
		return false
	})
	if node.CallTraffic() == 0 || len(node.got("voice.media")) != 0 {
		t.Fatal("the node should pass things on and open none")
	}
	// Whoever leaves cannot hear what comes next.
	var old map[uint32]bool
	caro.under(func() {
		old = map[uint32]bool{}
		for k := range caro.voice.media.theirs[address(ana.me, ana.Engine.dev)].seal {
			old[k] = true
		}
	})
	caro.LeaveVoice()
	until(t, "a new key", func() bool {
		ana.SendMedia(StreamVoice, false, []byte("despues"))
		fresh := false
		beto.under(func() {
			m := &beto.voice.media
			m.mu.Lock()
			defer m.mu.Unlock()
			if c := m.theirs[address(ana.me, ana.Engine.dev)]; c != nil {
				fresh = c.kid>>16 > 1
			}
		})
		return fresh
	})
	until(t, "Beto keeps hearing", func() bool {
		ana.SendMedia(StreamVoice, false, []byte("ultima"))
		l := beto.pieces(ana.me, StreamVoice)
		return len(l) > 0 && string(l[len(l)-1]) == "ultima"
	})
	if len(old) == 0 {
		t.Fatal("Caro had no key")
	}
}

// Beto is not among those the node of Ana serves, but he is in a call with her.
func TestDirectCallThroughOwnNode(t *testing.T) {
	t.Parallel()
	node, ana, beto := newKeeper(t), newPeer(t, "Ana"), newPeer(t, "Beto")
	ana.link(beto)
	friends(t, ana, beto)
	dm, err := ana.OpenDM(beto.me)
	if err != nil {
		t.Fatal(err)
	}
	ana.say(dm, dmChannel, "te llamo")
	until(t, "the conversation", func() bool { return len(beto.Snapshot().Spaces) == 1 })
	if err := ana.AddNode(node.NodeInfo().Code); err != nil {
		t.Fatal(err)
	}
	until(t, "claimed", func() bool { return len(ana.Nodes()) == 1 && ana.Nodes()[0].Online })
	beto.link(node)
	for _, p := range []*peer{ana, beto} {
		if err := p.JoinVoice(dm, dmChannel, VoiceFlags{Relay: true}); err != nil {
			t.Fatal(err)
		}
	}
	defer state(t, ana, beto)()
	until(t, "both through the node", func() bool { return ana.via() == node.me && beto.via() == node.me })
	until(t, "both have the keys", func() bool { return ana.knows(beto) && beto.knows(ana) })
}

// Caro cannot get to the node that the others chose: they all end up in the same place.
func TestCallDoesNotSplit(t *testing.T) {
	t.Parallel()
	node, ana, beto, caro := newKeeper(t), newPeer(t, "Ana"), newPeer(t, "Beto"), newPeer(t, "Caro")
	space, _ := community(t, ana)
	room := ana.channel(space, "Sala")
	beto.joinWith(ana.inviteTo(space))
	caro.joinWith(ana.inviteTo(space))
	if err := ana.AddNode(node.NodeInfo().Code); err != nil {
		t.Fatal(err)
	}
	until(t, "claimed", func() bool { return len(ana.Nodes()) == 1 && ana.Nodes()[0].Online })
	if err := ana.UseNode(space, node.me, true); err != nil {
		t.Fatal(err)
	}
	beto.link(node)
	caro.link(beto)
	caro.lending(1, "always")
	for _, p := range []*peer{ana, beto, caro} {
		if err := p.JoinVoice(space, room, VoiceFlags{Relay: true}); err != nil {
			t.Fatal(err)
		}
	}
	defer state(t, ana, beto, caro)()
	until(t, "the same for everybody", func() bool { return ana.via() != "" && ana.via() == beto.via() && beto.via() == caro.via() })
	until(t, "everybody has the keys", func() bool {
		return ana.knows(beto, caro) && beto.knows(ana, caro) && caro.knows(ana, beto)
	})
}

func TestCallThroughMember(t *testing.T) {
	t.Parallel()
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	space, _ := community(t, ana)
	room := ana.channel(space, "Sala")
	invite := ana.inviteTo(space)
	beto.joinWith(invite)
	all := []*peer{ana, beto}
	for _, name := range []string{"Caro", "Dani", "Eva"} {
		p := newPeer(t, name)
		p.joinWith(invite)
		all = append(all, p)
	}
	for _, p := range all {
		if p != beto {
			p.link(beto)
		}
	}
	beto.lending(2, "auto")
	for _, p := range all[:4] {
		if err := p.JoinVoice(space, room, VoiceFlags{}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(1500 * time.Millisecond)
	if ana.via() != "" {
		t.Fatal("four people do not need anybody in the middle")
	}
	if err := all[4].JoinVoice(space, room, VoiceFlags{}); err != nil {
		t.Fatal(err)
	}
	defer state(t, all...)()
	until(t, "all through Beto", func() bool {
		for _, p := range all {
			if p.via() != beto.me {
				return false
			}
		}
		return true
	})
	for _, p := range all {
		until(t, "voice of "+p.name, func() bool {
			p.SendMedia(StreamVoice, false, []byte("soy "+p.name))
			for _, o := range all {
				if o != p && len(o.pieces(p.me, StreamVoice)) == 0 {
					return false
				}
			}
			return true
		})
	}
	// The one in the middle leaves: the rest go back to calling one by one.
	beto.LeaveVoice()
	until(t, "without Beto", func() bool { return ana.via() == "" && all[2].via() == "" })
}

func TestCallOff(t *testing.T) {
	t.Parallel()
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	space, _ := community(t, ana)
	room := ana.channel(space, "Sala")
	beto.joinWith(ana.inviteTo(space))
	ana.lending(1, "off")
	beto.lending(1, "always")
	for _, p := range []*peer{ana, beto} {
		if err := p.JoinVoice(space, room, VoiceFlags{}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(2 * time.Second)
	if ana.via() != "" {
		t.Fatal("Ana did not want anybody in the middle")
	}
	ana.lending(1, "auto")
	until(t, "both", func() bool { return ana.via() != "" && ana.via() == beto.via() })
	// A stranger who knows nothing about the community gets no place.
	stranger := newPeer(t, "Nadie")
	stranger.link(ana)
	var l *Link
	until(t, "linked", func() bool { l = stranger.node.LinkTo(ana.me); return l != nil })
	var r roomKey
	ana.under(func() { r = ana.callRoom() })
	if ana.lends(r, stranger.me, "") || beto.lends(roomKey{}, ana.me, "") {
		t.Fatal("anybody gets in")
	}
}

// What the one in the middle changes or repeats is thrown away.
func TestCallPiecesAreSealed(t *testing.T) {
	t.Parallel()
	ana, beto := newPeer(t, "Ana"), newPeer(t, "Beto")
	space, _ := community(t, ana)
	room := ana.channel(space, "Sala")
	beto.joinWith(ana.inviteTo(space))
	ana.lending(1, "auto")
	for _, p := range []*peer{ana, beto} {
		if err := p.JoinVoice(space, room, VoiceFlags{Need: true}); err != nil {
			t.Fatal(err)
		}
	}
	until(t, "Beto hears Ana", func() bool {
		ana.SendMedia(StreamVoice, false, []byte("hola"))
		return len(beto.pieces(ana.me, StreamVoice)) > 0
	})
	time.Sleep(100 * time.Millisecond)
	was := len(beto.pieces(ana.me, StreamVoice))
	var r roomKey
	var via string
	var n uint64
	ana.under(func() {
		r, via, n = ana.voice.media.room, address(ana.me, ana.Engine.dev), ana.voice.media.n[StreamVoice]
	})
	seal := func(count uint64) []byte {
		var out []byte
		ana.under(func() {
			m := &ana.voice.media
			nonce := callNonce(m.kid, uint64(StreamVoice)<<56|count)
			body := m.seal.Seal(append([]byte{}, nonce...), nonce, []byte("copia"), callExtra(r, via, StreamVoice, 6))
			out = append(append([]byte{byte(len(via))}, via...), StreamVoice, 6)
			out = append(out, body...)
		})
		return out
	}
	beto.onPiece(via, r, seal(n)) // seen before
	bad := seal(n + 5)
	bad[len(bad)-1] ^= 1
	beto.onPiece(via, r, bad)
	other := seal(n + 6)
	other[len(via)+1] = StreamSound // moved to another stream
	beto.onPiece(via, r, other)
	time.Sleep(100 * time.Millisecond)
	if now := len(beto.pieces(ana.me, StreamVoice)) + len(beto.pieces(ana.me, StreamSound)); now != was {
		t.Fatal("it took something changed", now, was)
	}
	beto.onPiece(via, r, seal(n+7))
	until(t, "a good one", func() bool { return len(beto.pieces(ana.me, StreamVoice)) == was+1 })
}
