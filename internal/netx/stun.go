package netx

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"time"
)

// PublicServers tell a computer how it is seen from the internet. They are only asked by those who
// chose direct connections, after our own nodes.
var PublicServers = []string{
	"stun.cloudflare.com:3478",
	"stun.l.google.com:19302",
}

const stunMagicCookie = 0x2112A442

// DiscoverPublicIP asks several STUN servers at once and gives the first IPv4 address.
func DiscoverPublicIP(ctx context.Context, servers []string) (net.IP, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	type result struct {
		ip  net.IP
		err error
	}
	results := make(chan result, len(servers))
	for _, srv := range servers {
		go func(server string) {
			ip, err := stunQuery(ctx, server)
			results <- result{ip, err}
		}(srv)
	}
	var lastErr error = errors.New("no STUN server answered")
	for range servers {
		select {
		case r := <-results:
			if r.err == nil && r.ip != nil {
				return r.ip, nil
			}
			if r.err != nil {
				lastErr = r.err
			}
		case <-ctx.Done():
			return nil, lastErr
		}
	}
	return nil, lastErr
}

func stunQuery(ctx context.Context, server string) (net.IP, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "udp4", server)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}

	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:2], 0x0001) // Binding Request
	binary.BigEndian.PutUint16(req[2:4], 0)
	binary.BigEndian.PutUint32(req[4:8], stunMagicCookie)
	txID := req[8:20]
	if _, err := rand.Read(txID); err != nil {
		return nil, err
	}

	buf := make([]byte, 1024)
	for attempt := 0; attempt < 3; attempt++ {
		if _, err := conn.Write(req); err != nil {
			return nil, err
		}
		_ = conn.SetReadDeadline(time.Now().Add(1200 * time.Millisecond))
		n, err := conn.Read(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		if ip := parseStunResponse(buf[:n], txID); ip != nil {
			return ip, nil
		}
	}
	return nil, errors.New("stun: no valid response from " + server)
}

func parseStunResponse(b []byte, txID []byte) net.IP {
	if len(b) < 20 || binary.BigEndian.Uint16(b[0:2]) != 0x0101 {
		return nil
	}
	if binary.BigEndian.Uint32(b[4:8]) != stunMagicCookie || string(b[8:20]) != string(txID) {
		return nil
	}
	msgLen := int(binary.BigEndian.Uint16(b[2:4]))
	if 20+msgLen > len(b) {
		return nil
	}
	attrs := b[20 : 20+msgLen]
	var mapped net.IP
	for len(attrs) >= 4 {
		typ := binary.BigEndian.Uint16(attrs[0:2])
		l := int(binary.BigEndian.Uint16(attrs[2:4]))
		if 4+l > len(attrs) {
			break
		}
		val := attrs[4 : 4+l]
		switch typ {
		case 0x0020: // XOR-MAPPED-ADDRESS
			if l >= 8 && val[1] == 0x01 {
				x := binary.BigEndian.Uint32(val[4:8]) ^ stunMagicCookie
				ip := make(net.IP, 4)
				binary.BigEndian.PutUint32(ip, x)
				return ip
			}
		case 0x0001: // MAPPED-ADDRESS (legacy servers)
			if l >= 8 && val[1] == 0x01 && mapped == nil {
				mapped = net.IPv4(val[4], val[5], val[6], val[7]).To4()
			}
		}
		pad := (4 - l%4) % 4
		if 4+l+pad > len(attrs) {
			break
		}
		attrs = attrs[4+l+pad:]
	}
	return mapped
}

// IsPublicIPv4 reports whether ip is a globally routable IPv4 address (not private, CGNAT, loopback, link-local).
func IsPublicIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4.IsPrivate() || v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsUnspecified() || v4.IsMulticast() {
		return false
	}
	// 100.64.0.0/10 carrier-grade NAT
	if v4[0] == 100 && v4[1]&0xC0 == 64 {
		return false
	}
	return true
}
