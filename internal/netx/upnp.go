package netx

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// upnpGateway is a discovered Internet Gateway Device WAN connection service.
type upnpGateway struct {
	controlURL  string
	serviceType string
	localIP     string
}

// upnpMapping is an active TCP port forward on the router.
type upnpMapping struct {
	gw           upnpGateway
	externalPort int
	internalPort int
}

var ssdpSearchTargets = []string{
	"urn:schemas-upnp-org:device:InternetGatewayDevice:1",
	"urn:schemas-upnp-org:device:InternetGatewayDevice:2",
	"urn:schemas-upnp-org:service:WANIPConnection:1",
	"urn:schemas-upnp-org:service:WANIPConnection:2",
	"urn:schemas-upnp-org:service:WANPPPConnection:1",
}

// discoverGateway finds the router's WANIPConnection/WANPPPConnection control endpoint via SSDP.
func discoverGateway(ctx context.Context) (upnpGateway, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return upnpGateway{}, err
	}
	defer conn.Close()

	dst := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}
	for _, st := range ssdpSearchTargets {
		msg := "M-SEARCH * HTTP/1.1\r\n" +
			"HOST: 239.255.255.250:1900\r\n" +
			"MAN: \"ssdp:discover\"\r\n" +
			"MX: 2\r\n" +
			"ST: " + st + "\r\n\r\n"
		_, _ = conn.WriteToUDP([]byte(msg), dst)
	}

	deadline := time.Now().Add(3 * time.Second)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetReadDeadline(deadline)

	seen := map[string]bool{}
	buf := make([]byte, 2048)
	var lastErr error = errors.New("no UPnP gateway answered (UPnP disabled on router?)")
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			break
		}
		loc := headerValue(string(buf[:n]), "location")
		if loc == "" || seen[loc] {
			continue
		}
		seen[loc] = true
		gw, err := fetchGatewayService(ctx, loc)
		if err == nil {
			return gw, nil
		}
		lastErr = err
	}
	return upnpGateway{}, lastErr
}

func headerValue(resp, name string) string {
	for _, line := range strings.Split(resp, "\r\n") {
		if i := strings.IndexByte(line, ':'); i > 0 && strings.EqualFold(strings.TrimSpace(line[:i]), name) {
			return strings.TrimSpace(line[i+1:])
		}
	}
	return ""
}

type xmlService struct {
	ServiceType string `xml:"serviceType"`
	ControlURL  string `xml:"controlURL"`
}

type xmlDevice struct {
	Services []xmlService `xml:"serviceList>service"`
	Devices  []xmlDevice  `xml:"deviceList>device"`
}

type xmlRoot struct {
	URLBase string    `xml:"URLBase"`
	Device  xmlDevice `xml:"device"`
}

func findWANService(d xmlDevice) (xmlService, bool) {
	// Prefer WANIPConnection over WANPPPConnection.
	for _, want := range []string{"WANIPConnection", "WANPPPConnection"} {
		if s, ok := findServiceNamed(d, want); ok {
			return s, true
		}
	}
	return xmlService{}, false
}

func findServiceNamed(d xmlDevice, name string) (xmlService, bool) {
	for _, s := range d.Services {
		if strings.Contains(s.ServiceType, name) && s.ControlURL != "" {
			return s, true
		}
	}
	for _, child := range d.Devices {
		if s, ok := findServiceNamed(child, name); ok {
			return s, true
		}
	}
	return xmlService{}, false
}

func fetchGatewayService(ctx context.Context, location string) (upnpGateway, error) {
	locURL, err := url.Parse(location)
	if err != nil {
		return upnpGateway{}, err
	}
	// Only talk to devices on the local network.
	if ip := net.ParseIP(locURL.Hostname()); ip == nil || IsPublicIPv4(ip) {
		return upnpGateway{}, errors.New("ignoring non-LAN UPnP location")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, location, nil)
	if err != nil {
		return upnpGateway{}, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return upnpGateway{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return upnpGateway{}, err
	}
	var root xmlRoot
	if err := xml.Unmarshal(body, &root); err != nil {
		return upnpGateway{}, err
	}
	svc, ok := findWANService(root.Device)
	if !ok {
		return upnpGateway{}, errors.New("UPnP device has no WAN connection service")
	}
	base := locURL
	if root.URLBase != "" {
		if b, err := url.Parse(root.URLBase); err == nil {
			base = b
		}
	}
	ctrl, err := base.Parse(svc.ControlURL)
	if err != nil {
		return upnpGateway{}, err
	}

	// Our LAN address as seen by the router.
	localIP := ""
	if c, err := net.DialTimeout("udp4", net.JoinHostPort(locURL.Hostname(), "1900"), time.Second); err == nil {
		if ua, ok := c.LocalAddr().(*net.UDPAddr); ok {
			localIP = ua.IP.String()
		}
		_ = c.Close()
	}
	if localIP == "" {
		return upnpGateway{}, errors.New("could not determine LAN address for UPnP")
	}
	return upnpGateway{controlURL: ctrl.String(), serviceType: svc.ServiceType, localIP: localIP}, nil
}

func (g upnpGateway) soap(ctx context.Context, action string, args [][2]string) (string, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?>`)
	b.WriteString(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	fmt.Fprintf(&b, `<u:%s xmlns:u="%s">`, action, g.serviceType)
	for _, kv := range args {
		fmt.Fprintf(&b, "<%s>", kv[0])
		_ = xml.EscapeText(&b, []byte(kv[1]))
		fmt.Fprintf(&b, "</%s>", kv[0])
	}
	fmt.Fprintf(&b, `</u:%s></s:Body></s:Envelope>`, action)

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, g.controlURL, bytes.NewBufferString(b.String()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", fmt.Sprintf(`"%s#%s"`, g.serviceType, action))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode != http.StatusOK {
		code := between(string(body), "<errorCode>", "</errorCode>")
		desc := between(string(body), "<errorDescription>", "</errorDescription>")
		return string(body), fmt.Errorf("UPnP %s failed: %s %s", action, code, desc)
	}
	return string(body), nil
}

func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	j := strings.Index(s, b)
	if j < 0 {
		return ""
	}
	return strings.TrimSpace(s[:j])
}

func (g upnpGateway) externalIP(ctx context.Context) (net.IP, error) {
	body, err := g.soap(ctx, "GetExternalIPAddress", nil)
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(between(body, "<NewExternalIPAddress>", "</NewExternalIPAddress>"))
	if ip == nil {
		return nil, errors.New("router returned no external IP")
	}
	return ip, nil
}

// addPortMapping forwards externalPort -> localIP:internalPort (TCP). It retries with a permanent
// lease for routers that reject timed leases (error 725).
func (g upnpGateway) addPortMapping(ctx context.Context, externalPort, internalPort int, lease time.Duration) error {
	args := func(leaseSecs int) [][2]string {
		return [][2]string{
			{"NewRemoteHost", ""},
			{"NewExternalPort", fmt.Sprint(externalPort)},
			{"NewProtocol", "TCP"},
			{"NewInternalPort", fmt.Sprint(internalPort)},
			{"NewInternalClient", g.localIP},
			{"NewEnabled", "1"},
			{"NewPortMappingDescription", "Vholta P2P mesh"},
			{"NewLeaseDuration", fmt.Sprint(leaseSecs)},
		}
	}
	_, err := g.soap(ctx, "AddPortMapping", args(int(lease.Seconds())))
	if err != nil && strings.Contains(err.Error(), "725") {
		_, err = g.soap(ctx, "AddPortMapping", args(0))
	}
	return err
}

func (g upnpGateway) deletePortMapping(ctx context.Context, externalPort int) error {
	_, err := g.soap(ctx, "DeletePortMapping", [][2]string{
		{"NewRemoteHost", ""},
		{"NewExternalPort", fmt.Sprint(externalPort)},
		{"NewProtocol", "TCP"},
	})
	return err
}

// mapPort discovers the gateway and forwards a public TCP port to localPort, trying the same port
// number first and then a few alternatives if it is taken by another device.
func mapPort(ctx context.Context, localPort int, lease time.Duration) (*upnpMapping, net.IP, error) {
	gw, err := discoverGateway(ctx)
	if err != nil {
		return nil, nil, err
	}
	ext, _ := gw.externalIP(ctx)

	candidates := []int{localPort}
	for i := 1; i <= 4; i++ {
		candidates = append(candidates, localPort+i*101)
	}
	var lastErr error
	for _, port := range candidates {
		if port <= 0 || port > 65535 {
			continue
		}
		if err := gw.addPortMapping(ctx, port, localPort, lease); err != nil {
			lastErr = err
			continue
		}
		return &upnpMapping{gw: gw, externalPort: port, internalPort: localPort}, ext, nil
	}
	if lastErr == nil {
		lastErr = errors.New("UPnP port mapping failed")
	}
	return nil, ext, lastErr
}
