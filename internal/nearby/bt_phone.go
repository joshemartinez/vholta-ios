//go:build android || ios

package nearby

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"time"
)

// Phone is the Bluetooth of the phone, which only the program around can reach.
type Phone interface {
	BTState() (hardware, on, allowed bool)
	BTListen() (psm int, err error) // where other phones can call; it can be asked again
	BTAnnounce(payloads [][]byte) error
	BTScan() error
	BTOff()
	BTDial(addr string, channel int) (fd int, err error)
}

// phone is the only Bluetooth there is, and the program around knows nothing about who uses it.
var phone struct {
	sync.Mutex
	p  Phone
	on *phoneBT
}

func UsePhone(p Phone) {
	phone.Lock()
	defer phone.Unlock()
	phone.p = p
}

func radioOfPhone() (Phone, *phoneBT) {
	phone.Lock()
	defer phone.Unlock()
	return phone.p, phone.on
}

type phoneBT struct {
	h      btHooks
	mu     sync.Mutex
	want   bool
	cancel context.CancelFunc
	pokes  chan struct{}
}

func newBluetooth(h btHooks) btDriver {
	b := &phoneBT{h: h, pokes: make(chan struct{}, 2)}
	return b
}

func (b *phoneBT) start(parent context.Context, enabled bool) {
	ctx, cancel := context.WithCancel(parent)
	b.mu.Lock()
	b.want, b.cancel = enabled, cancel
	b.mu.Unlock()
	phone.Lock()
	phone.on = b
	phone.Unlock()
	go b.loop(ctx)
}

func (b *phoneBT) enable(on bool) {
	b.mu.Lock()
	b.want = on
	b.mu.Unlock()
	b.refresh()
}

func (b *phoneBT) refresh() {
	select {
	case b.pokes <- struct{}{}:
	default:
	}
}

func (b *phoneBT) stop() {
	b.mu.Lock()
	cancel := b.cancel
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (b *phoneBT) loop(ctx context.Context) {
	p, _ := radioOfPhone()
	if p == nil {
		b.h.state(btState{})
		return
	}
	defer p.BTOff()
	tick := time.NewTicker(30 * time.Second) // what we announce changes every few minutes
	defer tick.Stop()
	for {
		b.mu.Lock()
		want := b.want
		b.mu.Unlock()
		b.h.state(b.turn(p, want))
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-b.pokes:
		}
	}
}

// turn puts everything as it should be right now.
func (b *phoneBT) turn(p Phone, want bool) (st btState) {
	allowed := false
	st.hardware, st.on, allowed = p.BTState()
	if !want || !st.on || !allowed {
		p.BTOff()
		if want && st.on {
			st.err = "bt_permission"
		}
		return st
	}
	st.le = true
	var err error
	if st.channel, err = p.BTListen(); err != nil {
		st.err = err.Error() // others will not call us, but we can call them
	}
	if err := p.BTAnnounce(b.h.payloads(st.channel, true, "")); err != nil {
		st.err = err.Error()
	} else {
		st.announced = true
	}
	if err := p.BTScan(); err != nil {
		st.err = err.Error()
	} else {
		st.scanning = true
	}
	return st
}

// PhoneHeard passes an announcement on. deaf is for those who cannot hear ours.
func PhoneHeard(addr string, rssi int, data []byte, deaf bool) {
	if _, b := radioOfPhone(); b != nil {
		b.h.heard(addr, rssi, data, deaf)
	}
}

// PhoneConn passes on a connection that arrived by Bluetooth.
func PhoneConn(addr string, fd int) {
	c, err := connOf(fd)
	if err != nil {
		return
	}
	if _, b := radioOfPhone(); b != nil {
		b.h.conn(addr, c)
		return
	}
	_ = c.Close()
}

// PhoneChanged is for when Bluetooth is turned on or off, or allowed.
func PhoneChanged() {
	if _, b := radioOfPhone(); b != nil {
		b.refresh()
	}
}

func connOf(fd int) (net.Conn, error) {
	f := os.NewFile(uintptr(fd), "bluetooth")
	if f == nil {
		return nil, errors.New("bad descriptor")
	}
	defer f.Close()
	return net.FileConn(f)
}

// DialBluetooth calls another device. It cannot be interrupted, so a late answer is discarded.
func DialBluetooth(ctx context.Context, addr string, channel int) (net.Conn, error) {
	p, _ := radioOfPhone()
	if p == nil {
		return nil, errors.New("no bluetooth on this system")
	}
	type answer struct {
		c   net.Conn
		err error
	}
	done := make(chan answer, 1)
	go func() {
		fd, err := p.BTDial(addr, channel)
		if err != nil {
			done <- answer{nil, err}
			return
		}
		c, err := connOf(fd)
		done <- answer{c, err}
	}()
	select {
	case a := <-done:
		return a.c, a.err
	case <-ctx.Done():
		go func() {
			if a := <-done; a.c != nil {
				_ = a.c.Close()
			}
		}()
		return nil, ctx.Err()
	}
}
