package preview

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func picture(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = byte(rand.Intn(256))
	}
	img.Set(0, 0, color.Black)
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func TestPages(t *testing.T) {
	t.Parallel()
	big := picture(900, 600)
	var seen []http.Header
	mux := http.NewServeMux()
	mux.HandleFunc("/nota", func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.SetCookie(w, &http.Cookie{Name: "a", Value: "b"})
		_, _ = w.Write([]byte(`<html><head><title>Mal &amp; peor</title><meta property="og:title" content="Título   bueno"><meta name="description" content="De qué va">
			<meta property="og:image" content="/foto.png"></head><body><h1>x</h1></body></html>`))
	})
	mux.HandleFunc("/foto.png", func(w http.ResponseWriter, r *http.Request) { seen = append(seen, r.Header); _, _ = w.Write(big) })
	mux.HandleFunc("/latin", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
		_, _ = w.Write([]byte("<title>a\xf1o</title>"))
	})
	mux.HandleFunc("/vuelta", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/vuelta", http.StatusFound) })
	mux.HandleFunc("/lento", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	mux.HandleFunc("/pdf", func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Type", "application/pdf") })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	m := Maker{Allow: true, Wait: 700 * time.Millisecond}
	p, err := m.Make(context.Background(), srv.URL+"/nota")
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Título bueno" || p.Desc != "De qué va" || p.URL != srv.URL+"/nota" || p.W != 480 && p.W >= 480 || p.Image == "" || len(p.Image) > 62<<10 {
		t.Fatalf("%q %q %dx%d %d", p.Title, p.Desc, p.W, p.H, len(p.Image))
	}
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(p.Image, "data:image/jpeg;base64,"))
	if _, kind, err := image.DecodeConfig(bytes.NewReader(raw)); err != nil || kind != "jpeg" {
		t.Fatal(kind, err)
	}
	for _, h := range seen {
		if h.Get("Cookie") != "" || h.Get("Referer") != "" || strings.Contains(strings.ToLower(h.Get("User-Agent")), "vholta") {
			t.Fatal("it says too much", h)
		}
	}
	if p, err := m.Make(context.Background(), srv.URL+"/latin"); err != nil || p.Title != "año" {
		t.Fatal(p, err)
	}
	if p, err := m.Make(context.Background(), srv.URL+"/foto.png"); err != nil || p.Image == "" || p.Title != "foto.png" {
		t.Fatal(p, err)
	}
	for link, want := range map[string]error{"/vuelta": ErrSite, "/lento": ErrSite, "/pdf": ErrNothing, "/no-existe": ErrSite} {
		if _, err := m.Make(context.Background(), srv.URL+link); err != want {
			t.Fatal(link, err)
		}
	}
}

// A link must not be a way of reaching the router or a program of this computer.
func TestNothingAtHome(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("it got in") }))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":"):]
	for _, link := range []string{srv.URL, "http://localhost" + port, "http://127.0.0.1", "http://[::1]", "http://192.168.1.1", "http://10.0.0.1/a", "http://169.254.169.254/latest", "http://router",
		"http://impresora.local", "http://0.0.0.0", "http://100.64.0.1", "http://[fe80::1]", "http://[::ffff:127.0.0.1]", "http://2130706433", "https://algo.example:8443", "ftp://a.example", "file:///c:/x", "http://u:p@a.example", "http://x.onion"} {
		if _, err := (Maker{Wait: 3 * time.Second}).Make(context.Background(), link); err != ErrAddress && err != ErrSite {
			t.Fatal(link, err)
		}
	}
	dialled := ""
	tor := func(_ context.Context, _, addr string) (net.Conn, error) { dialled = addr; return nil, ErrSite }
	if _, err := (Maker{Tor: tor}).Make(context.Background(), "https://algo.example/x"); err != ErrSite || dialled != "algo.example:443" {
		t.Fatal(err, dialled)
	}
	dialled = ""
	if _, err := (Maker{Tor: tor}).Make(context.Background(), "http://192.168.0.1"); err != ErrAddress || dialled != "" {
		t.Fatal(err, dialled)
	}
}
