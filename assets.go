package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"acr/internal/core"
)

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// upload receives a file of the window in pieces.
type upload struct {
	w    *io.PipeWriter
	done chan struct{}
	file *core.File
	err  error
	last time.Time
}

func (u *upload) fail(err error) { _ = u.w.CloseWithError(err) }

// content answers the requests of the window for pictures and files. It is called directly by the
// window: nothing listens on the network. It is its own type so that the window does not see it as
// one more method of the app.
type content struct{ *App }

func (a content) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	h.Set("Cache-Control", "no-store")
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 3 || parts[0] != "x" {
		http.NotFound(w, r)
		return
	}
	e, err := a.engine()
	if err != nil {
		http.Error(w, "locked", http.StatusForbidden)
		return
	}
	switch parts[1] {
	case "up":
		a.receive(w, r, e, parts[2])
	case "file":
		if len(parts) == 5 {
			n, _ := strconv.Atoi(parts[4])
			f, err := a.attachment(e, parts[2], parts[3], n)
			if err == nil {
				a.serveFile(w, r, e, f)
				return
			}
		}
		http.NotFound(w, r)
	case "asset": // a sticker or a sound of a community
		if len(parts) == 4 {
			if f, err := e.Asset(parts[2], parts[3]); err == nil {
				a.serveFile(w, r, e, f)
				return
			}
		}
		http.NotFound(w, r)
	case "blob": // a picture the person saved
		q := r.URL.Query()
		a.serveFile(w, r, e, core.File{ID: parts[2], Key: q.Get("k"), Mime: q.Get("t")})
	default:
		sub := ""
		if len(parts) > 3 {
			sub = parts[3]
		}
		kind, data, err := e.Picture(parts[1], parts[2], sub)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", kind)
		_, _ = w.Write(data)
	}
}

func inlineType(name, kind string) string {
	if kind == "" {
		kind = mime.TypeByExtension(filepath.Ext(name))
	}
	kind, _, _ = strings.Cut(kind, ";")
	switch kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/bmp",
		"audio/mpeg", "audio/ogg", "audio/wav", "audio/x-wav", "audio/webm", "audio/mp4", "audio/aac", "audio/flac", "audio/x-m4a",
		"video/mp4", "video/webm", "video/ogg", "video/quicktime":
		return kind
	case "text/plain", "text/markdown", "text/csv", "application/json":
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream" // never something the window could run
}

const servePiece = 2 << 20

// serveFile decrypts on the way. Long videos are given in pieces, as the player asks for them.
func (a *App) serveFile(w http.ResponseWriter, r *http.Request, e *core.Engine, f core.File) {
	src, size, err := e.OpenFile(f.ID, f.Key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer src.Close()
	h := w.Header()
	h.Set("Content-Type", inlineType(f.Name, f.Mime))
	h.Set("Accept-Ranges", "bytes")
	from, to, ranged := parseRange(r.Header.Get("Range"), size)
	if !ranged {
		h.Set("Content-Length", strconv.FormatInt(size, 10))
		_, _ = io.Copy(w, src)
		return
	}
	if from >= size {
		h.Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	to = min(to, size-1, from+servePiece-1)
	if _, err := src.Seek(from, io.SeekStart); err != nil {
		http.Error(w, "seek", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, size))
	h.Set("Content-Length", strconv.FormatInt(to-from+1, 10))
	w.WriteHeader(http.StatusPartialContent)
	_, _ = io.CopyN(w, src, to-from+1)
}

func parseRange(s string, size int64) (from, to int64, ok bool) {
	s, found := strings.CutPrefix(s, "bytes=")
	if !found || strings.Contains(s, ",") {
		return 0, 0, false
	}
	a, b, found := strings.Cut(s, "-")
	if !found {
		return 0, 0, false
	}
	to = size - 1
	if a == "" { // the last bytes
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		return max(0, size-n), to, true
	}
	from, err := strconv.ParseInt(a, 10, 64)
	if err != nil || from < 0 {
		return 0, 0, false
	}
	if b != "" {
		if to, err = strconv.ParseInt(b, 10, 64); err != nil || to < from {
			return 0, 0, false
		}
	}
	return from, to, true
}

// receive takes the pieces of a file: POST /x/up/<id>?name=&type= and, in the last one, &end=1.
func (a *App) receive(w http.ResponseWriter, r *http.Request, e *core.Engine, id string) {
	if r.Method != http.MethodPost || len(id) > 64 {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	a.mu.Lock()
	for k, u := range a.uploads { // abandoned
		if time.Since(u.last) > 2*time.Minute {
			u.fail(errors.New("abandoned"))
			delete(a.uploads, k)
		}
	}
	u := a.uploads[id]
	if u == nil && q.Get("first") == "1" && len(a.uploads) < 40 {
		pr, pw := io.Pipe()
		u = &upload{w: pw, done: make(chan struct{})}
		a.uploads[id] = u
		go func() {
			u.file, u.err = e.AddFile(pr, q.Get("name"), q.Get("type"))
			_ = pr.CloseWithError(io.ErrClosedPipe)
			close(u.done)
		}()
	}
	if u != nil {
		u.last = time.Now()
	}
	a.mu.Unlock()
	if u == nil {
		http.Error(w, "unknown upload", http.StatusGone)
		return
	}
	drop := func() {
		a.mu.Lock()
		delete(a.uploads, id)
		a.mu.Unlock()
	}
	if q.Get("cancel") == "1" {
		u.fail(errors.New("cancelled"))
		drop()
		return
	}
	if _, err := io.Copy(u.w, r.Body); err != nil {
		drop()
		<-u.done
		if u.err != nil {
			err = u.err
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if q.Get("end") != "1" {
		return
	}
	_ = u.w.Close()
	<-u.done
	drop()
	if u.err != nil {
		http.Error(w, u.err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, u.file)
}
