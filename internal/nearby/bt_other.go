//go:build !windows && !android && !ios

package nearby

import (
	"context"
	"errors"
	"net"
)

type noBluetooth struct{ h btHooks }

func newBluetooth(h btHooks) btDriver { return noBluetooth{h} }

func (b noBluetooth) start(context.Context, bool) { b.h.state(btState{}) }
func (noBluetooth) enable(bool)                   {}
func (noBluetooth) refresh()                      {}
func (noBluetooth) stop()                         {}

func DialBluetooth(context.Context, string, int) (net.Conn, error) {
	return nil, errors.New("no bluetooth on this system")
}
