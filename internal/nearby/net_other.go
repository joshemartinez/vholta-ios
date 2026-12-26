//go:build !android && !ios

package nearby

import "net"

// OnPhone tells that some of the networks of this device belong to a phone company.
const OnPhone = false

// Nets are the networks this device is in.
func Nets() (out []*net.IPNet) {
	list, _ := net.InterfaceAddrs()
	for _, a := range list {
		if n, ok := a.(*net.IPNet); ok {
			out = append(out, n)
		}
	}
	return out
}
