// Package preview looks at a page to show what a link is about. Only whoever sends the link does it,
// so the people who read it never touch the site.
package preview

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"acr/internal/core"
)

const (
	maxPage    = 1 << 20
	maxPicture = 4 << 20
	maxPixels  = 40_000_000
	side       = 480
	room       = 44 << 10 // of the picture once made small
	// Says what it is without telling which program it comes from.
	agent = "Mozilla/5.0 (compatible; LinkPreview/1.0)"
)

var (
	ErrAddress = errors.New("preview_address")
	ErrNothing = errors.New("preview_nothing")
	ErrSite    = errors.New("preview_site")
)

// Dial opens a connection. When it goes through Tor the name is resolved at the other end.
type Dial func(ctx context.Context, network, addr string) (net.Conn, error)

type Maker struct {
	Tor   Dial // nil goes straight to the site
	Allow bool // tests: also addresses of this computer
	Wait  time.Duration
}

// inside tells whether an address belongs to a home or office network, where a link has no business.
func inside(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		if v4[0] == 0 || v4[0] >= 224 || v4[0] == 100 && v4[1]&0xc0 == 64 || v4[0] == 192 && v4[1] == 0 && v4[2] == 0 || v4[0] == 198 && v4[1]&0xfe == 18 {
			return true
		}
	} else if ip[0] == 0x20 && ip[1] == 0x02 || bytes.HasPrefix(ip, []byte{0, 0x64, 0xff, 0x9b}) || bytes.HasPrefix(ip, []byte{0x20, 1, 0, 0}) {
		return true // ways of writing another address inside this one
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast()
}

func (m Maker) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if m.Allow {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	if port != "80" && port != "443" {
		return nil, ErrAddress
	}
	low := strings.TrimSuffix(strings.ToLower(host), ".")
	if ip := net.ParseIP(host); ip != nil && inside(ip) || ip == nil && !strings.Contains(low, ".") ||
		strings.HasSuffix(low, ".local") || strings.HasSuffix(low, ".localhost") || strings.HasSuffix(low, ".internal") || strings.HasSuffix(low, ".lan") || strings.HasSuffix(low, ".home.arpa") {
		return nil, ErrAddress
	}
	if m.Tor != nil {
		return m.Tor(ctx, network, addr)
	}
	if strings.HasSuffix(low, ".onion") {
		return nil, ErrAddress
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return nil, ErrSite
	}
	for _, ip := range ips {
		if inside(ip) {
			return nil, ErrAddress // a public name that points to something at home
		}
	}
	err = ErrSite
	for i, ip := range ips { // the address that was checked, not the name again
		if i == 3 {
			break
		}
		var c net.Conn
		if c, err = (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); err == nil {
			return c, nil
		}
	}
	return nil, err
}

func (m Maker) get(ctx context.Context, c *http.Client, link, accept string, most int64) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, nil, ErrAddress
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", accept)
	r, err := c.Do(req)
	if err != nil {
		if errors.Is(err, ErrAddress) {
			return nil, nil, ErrAddress
		}
		return nil, nil, ErrSite
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, nil, ErrSite
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, most))
	if err != nil && len(body) == 0 {
		return nil, nil, ErrSite
	}
	return r, body, nil
}

// Make visits a link and brings back its title, a short text and a small picture.
func (m Maker) Make(ctx context.Context, link string) (*core.Preview, error) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || len(link) > 2000 || u.User != nil {
		return nil, ErrAddress
	}
	wait := m.Wait
	if wait == 0 {
		if wait = 9 * time.Second; m.Tor != nil {
			wait = 25 * time.Second
		}
	}
	ctx, stop := context.WithTimeout(ctx, wait)
	defer stop()
	tr := &http.Transport{DialContext: m.dial, ForceAttemptHTTP2: true, TLSHandshakeTimeout: wait / 2, MaxResponseHeaderBytes: 64 << 10, DisableKeepAlives: false}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || r.URL.Scheme != "http" && r.URL.Scheme != "https" {
			return ErrSite
		}
		r.Header.Del("Referer")
		return nil
	}}
	r, body, err := m.get(ctx, client, link, "text/html,application/xhtml+xml,image/*;q=0.8,*/*;q=0.1", maxPicture)
	if err != nil {
		return nil, err
	}
	kind, _, _ := strings.Cut(strings.ToLower(r.Header.Get("Content-Type")), ";")
	kind = strings.TrimSpace(kind)
	p := &core.Preview{URL: link}
	if strings.HasPrefix(kind, "image/") {
		if p.Image, p.W, p.H = Shrink(body); p.Image == "" {
			return nil, ErrNothing
		}
		p.Title = path.Base(r.Request.URL.Path)
		return p, nil
	}
	if kind != "" && kind != "text/html" && kind != "application/xhtml+xml" {
		return nil, ErrNothing
	}
	if len(body) > maxPage {
		body = body[:maxPage]
	}
	title, desc, picture := read(body, r.Header.Get("Content-Type"))
	p.Title, p.Desc = title, desc
	if picture != "" {
		if at, err := r.Request.URL.Parse(picture); err == nil && (at.Scheme == "http" || at.Scheme == "https") {
			if _, raw, err := m.get(ctx, client, at.String(), "image/webp,image/png,image/jpeg,image/gif;q=0.8", maxPicture); err == nil {
				p.Image, p.W, p.H = Shrink(raw)
			}
		}
	}
	if p.Title == "" && p.Image == "" {
		return nil, ErrNothing
	}
	return p, nil
}

func read(body []byte, contentType string) (title, desc, picture string) {
	src, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		src = bytes.NewReader(body)
	}
	z := html.NewTokenizer(src)
	z.SetMaxBuf(256 << 10)
	found := map[string]string{}
	inTitle := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return pick(found)
		case html.TextToken:
			if inTitle && found["title"] == "" {
				found["title"] = string(z.Text())
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if string(name) == "title" {
				inTitle = false
			}
			if string(name) == "head" {
				return pick(found)
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			attr := map[string]string{}
			for _, a := range t.Attr {
				attr[a.Key] = a.Val
			}
			switch t.Data {
			case "title":
				inTitle = true
			case "body":
				if found["og:title"] != "" || found["title"] != "" {
					return pick(found)
				}
			case "meta":
				k := strings.ToLower(attr["property"])
				if k == "" {
					k = strings.ToLower(attr["name"])
				}
				if k != "" && found[k] == "" {
					found[k] = attr["content"]
				}
			case "link":
				if strings.EqualFold(attr["rel"], "image_src") {
					found["image_src"] = attr["href"]
				}
			}
		}
	}
}

func pick(found map[string]string) (title, desc, picture string) {
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.Join(strings.Fields(found[k]), " "); v != "" {
				return v
			}
		}
		return ""
	}
	return cut(first("og:title", "twitter:title", "title"), 200), cut(first("og:description", "twitter:description", "description"), 400),
		first("og:image:secure_url", "og:image", "og:image:url", "twitter:image", "twitter:image:src", "image_src")
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// Shrink draws a picture again, small. Nothing of the original file goes with it.
func Shrink(raw []byte) (data string, w, h int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width < 16 || cfg.Height < 16 || cfg.Width*cfg.Height > maxPixels {
		return "", 0, 0
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", 0, 0
	}
	most := side
	for try := 0; try < 6; try++ {
		w, h = cfg.Width, cfg.Height
		if big := max(w, h); big > most {
			w, h = max(1, w*most/big), max(1, h*most/big)
		}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
		var out bytes.Buffer
		if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 74 - try*6}) != nil {
			return "", 0, 0
		}
		if out.Len() <= room {
			return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), w, h
		}
		most = most * 4 / 5
	}
	return "", 0, 0
}
