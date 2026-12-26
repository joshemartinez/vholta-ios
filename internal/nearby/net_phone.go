//go:build android || ios

package nearby

import "net"

const OnPhone = true

// PhoneNets is given by the app: Android does not let programs list the networks by themselves. It
// leaves out those of the phone company, where nobody we know can be.
var PhoneNets = func() []string { return nil }

func Nets() (out []*net.IPNet) {
	for _, s := range PhoneNets() {
		if ip, n, err := net.ParseCIDR(s); err == nil {
			n.IP = ip
			out = append(out, n)
		}
	}
	return out
}
