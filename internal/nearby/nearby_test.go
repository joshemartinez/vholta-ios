package nearby

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"acr/internal/core"
)

// fakeVoice announces in clear, to test only what the manager does.
type fakeVoice struct{ me, near string }

type clearCard struct {
	At, Near, User, Name string
	Radio                core.Radio
}

func (f fakeVoice) AnnounceLAN(r core.Radio, neighbour, visible bool) []byte {
	c := clearCard{At: f.me, Radio: r}
	if neighbour {
		c.Near = f.near
	}
	if visible {
		c.User, c.Name = core.UserOf(f.me), "Visible"
	}
	raw, _ := json.Marshal(c)
	return raw
}

func (f fakeVoice) ReadLAN(b []byte) (core.Sighting, bool) {
	var c clearCard
	if json.Unmarshal(b, &c) != nil || c.At == f.me {
		return core.Sighting{}, false
	}
	if c.At != "friend/1" {
		c.At = ""
	}
	return core.Sighting{At: c.At, Near: c.Near, User: c.User, Name: c.Name, Radio: c.Radio}, true
}

func (f fakeVoice) AnnounceBT(r core.Radio, _ bool) []byte { return f.AnnounceLAN(r, true, false) }
func (f fakeVoice) ReadBT(b []byte) (core.Sighting, bool)  { return f.ReadLAN(b) }

func runManager(t *testing.T, ctx context.Context, me, near string, o Options, sight func(core.Sighting, string)) *Manager {
	m := NewManager(Hooks{Voice: fakeVoice{me, near}, Port: func() int { return 1000 + len(me) }, IP: func() string { return "" }, OnSight: sight})
	m.Start(ctx, o)
	t.Cleanup(m.Stop)
	return m
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never happened: " + what)
}

func TestPeopleOnTheNetwork(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	me := runManager(t, ctx, "me/1", "n1", Options{LAN: true, LANAuto: true, Relay: true}, func(s core.Sighting, kind string) {
		if s.At == "friend/1" && kind == core.KindLAN && s.Radio.IP != "" && s.Radio.Port == 1008 {
			calls.Add(1)
		}
	})
	runManager(t, ctx, "friend/1", "n2", Options{LAN: true, Relay: true}, nil)
	quiet := runManager(t, ctx, "stranger/22", "n3", Options{LAN: true, Relay: true}, nil)
	until(t, "a friend and a stranger", func() bool {
		s := me.Status()
		return len(s.People) == 1 && s.People[0].ID == "friend" && s.People[0].Known && s.Strangers == 1
	})
	time.Sleep(announceEvery + 500*time.Millisecond)
	if n := calls.Load(); n < 1 || n > 4 { // once per address of the sender
		t.Fatal("calls", n)
	}
	quiet.Configure(Options{LAN: true, Visible: true}) // now they want to be seen
	until(t, "a stranger with a name", func() bool {
		for _, p := range me.Status().People {
			if p.ID == "stranger" && p.Name == "Visible" && !p.Known {
				return true
			}
		}
		return false
	})
	me.Configure(Options{})
	if s := me.Status(); len(s.People) != 0 || s.Strangers != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestBluetoothSightings(t *testing.T) {
	m := NewManager(Hooks{Voice: fakeVoice{"me/1", "n1"}, Port: func() int { return 1 }, IP: func() string { return "" }})
	m.opt = Options{LAN: true, BT: true, Relay: true}
	friend := fakeVoice{"friend/1", "n2"}.AnnounceBT(core.Radio{Port: 7, BTAddr: "AA:BB:CC:DD:EE:01", Channel: 5}, false)
	m.heardThing("11:22:33:44:55:66", -72, "Lamp")
	m.heardThing("11:22:33:44:55:67", -72, "")
	m.heardThing("22:22:33:44:55:66", -50, "Phone")
	m.heardBT("22:22:33:44:55:66", -50, friend, false)
	m.saw(core.Sighting{At: "friend/1", Radio: core.Radio{IP: "10.0.0.2", Port: 7}}, core.KindLAN, 0)
	s := m.Status()
	if len(s.People) != 1 || len(s.People[0].Via) != 2 || s.People[0].Proximity != "near" || len(s.Things) != 1 || s.Things[0].Name != "Lamp" {
		t.Fatalf("%+v", s)
	}
	if p, ok := m.Find("friend"); !ok || p.Radios[core.KindBT].BTAddr != "AA:BB:CC:DD:EE:01" || p.Radios[core.KindLAN].IP != "10.0.0.2" {
		t.Fatalf("%+v", p)
	}
	phone := fakeVoice{"friend/1", "n2"}.AnnounceBT(core.Radio{LE: true, Channel: 130}, false)
	m.heardBT("44:22:33:44:55:66", -50, phone, false)
	if p, _ := m.Find("friend"); p.Radios[core.KindBT].BTAddr != "44:22:33:44:55:66" {
		t.Fatal("a phone is called where it announces itself")
	}
	if a, err := ParseBTAddr("00:E0:4C:00:00:01"); err != nil || FormatBTAddr(a) != "00:E0:4C:00:00:01" {
		t.Fatal(a, err)
	}
}

func TestBluetoothOfThisComputer(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := runManager(t, ctx, "me/1", "n1", Options{BT: true}, nil)
	time.Sleep(500 * time.Millisecond)
	s := m.Status()
	t.Logf("hardware=%v on=%v scanning=%v announced=%v err=%q", s.BTHardware, s.BTOn, s.BTScanning, s.BTAnnounced, s.BTError)
	if bytes.Contains([]byte(s.BTError), []byte("panic")) {
		t.Fatal(s.BTError)
	}
}

// iPhones cannot speak to the whole network: they go from door to door, and those who hear them answer.
func TestFromDoorToDoor(t *testing.T) {
	_, small, _ := net.ParseCIDR("192.168.1.0/24")
	small.IP = net.ParseIP("192.168.1.7")
	if list := doors(small); len(list) != 253 || list[0].String() != "192.168.1.1" || list[252].String() != "192.168.1.254" {
		t.Fatal(len(list))
	}
	_, big, _ := net.ParseCIDR("10.0.0.0/8")
	big.IP = net.ParseIP("10.9.8.7")
	if list := doors(big); len(list) != 253 || list[0].String() != "10.9.8.1" {
		t.Fatal(len(list), list[0])
	}
	_, middle, _ := net.ParseCIDR("172.16.0.0/22")
	middle.IP = net.ParseIP("172.16.1.1")
	if list := doors(middle); len(list) != 1021 {
		t.Fatal(len(list))
	}
	if doors(&net.IPNet{IP: net.IPv4(127, 0, 0, 1), Mask: net.CIDRMask(8, 32)}) != nil {
		t.Fatal("nobody lives here but us")
	}

	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	m := NewManager(Hooks{Voice: fakeVoice{"me/1", "n1"}, Port: func() int { return 9 }, IP: func() string { return "" }})
	m.opt = Options{LAN: true}
	m.answer(pc, net.IPv4(127, 0, 0, 1))
	m.answer(pc, net.IPv4(127, 0, 0, 1)) // too soon
	if len(m.told) != 1 {
		t.Fatal(m.told)
	}
	hushed = true
	defer func() { hushed = false }()
	m.h.Linked = func() []string { return []string{"192.168.1.20", "fe80::1"} }
	m.sights["x"] = &seen{s: core.Sighting{Radio: core.Radio{IP: "192.168.1.30"}}, kind: core.KindLAN}
	if got := m.targets(); len(got) != 3 || !m.radio().Deaf {
		t.Fatal(got)
	}
}
