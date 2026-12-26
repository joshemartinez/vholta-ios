//go:build devbridge && !headless && !android && !ios

package main

import (
	"acr/internal/core"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// bridgeShell answers the dialogs with files of the test.
type bridgeShell struct {
	noShell
	dir string
}

func (b bridgeShell) saveAs(name string) (string, error) {
	_ = os.MkdirAll(filepath.Join(b.dir, "saved"), 0o700)
	return filepath.Join(b.dir, "saved", name), nil
}

func (b bridgeShell) pick(string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(b.dir, "pick.txt"))
	return strings.TrimSpace(string(raw)), err
}

func (b bridgeShell) device() (string, string) {
	name, platform := b.noShell.device()
	if n := os.Getenv("VHOLTA_DEVICE"); n != "" {
		name = n
	}
	return name, platform
}

// This file only exists in test builds (-tags devbridge). It lets a normal browser drive the app
// without its window, so several copies can be tested together. It is never part of the product.
func init() {
	addr := os.Getenv("VHOLTA_BRIDGE")
	if addr == "" {
		return
	}
	dir := dataDir("")
	began := time.Now()
	core.Trace = func(f string, args ...any) {
		fmt.Fprintf(os.Stderr, "%5.1fs "+f+"\n", append([]any{time.Since(began).Seconds()}, args...)...)
	}
	app, err := NewApp(dir, bridgeShell{dir: dir}, systemGuard())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var mu sync.Mutex
	listeners := map[chan []byte]bool{}
	app.sink = func(batch []any) {
		raw, err := json.Marshal(batch)
		if err != nil {
			fmt.Fprintln(os.Stderr, "event is not JSON:", err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for c := range listeners {
			select {
			case c <- raw:
			default:
				fmt.Fprintln(os.Stderr, "slow listener")
			}
		}
	}
	ctx := context.Background()
	go app.pump(ctx)
	app.begin(ctx)
	mux := http.NewServeMux()
	mux.Handle("/x/", content{app})
	mux.HandleFunc("/bridge/events", func(w http.ResponseWriter, r *http.Request) {
		c := make(chan []byte, 4096)
		mu.Lock()
		listeners[c] = true
		mu.Unlock()
		defer func() { mu.Lock(); delete(listeners, c); mu.Unlock() }()
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		fmt.Fprint(w, ": hi\n\n")
		fl.Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case raw := <-c:
				fmt.Fprintf(w, "data: %s\n\n", raw)
				fl.Flush()
			}
		}
	})
	mux.HandleFunc("/bridge/call/", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err == nil {
			body, err = invoke(app, strings.TrimPrefix(r.URL.Path, "/bridge/call/"), body)
		}
		if err != nil {
			w.WriteHeader(http.StatusTeapot)
			fmt.Fprint(w, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	mux.Handle("/", http.FileServer(http.Dir("ui/dist")))
	fmt.Println("bridge on", addr, "data in", dir)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	fmt.Fprintln(os.Stderr, srv.ListenAndServe())
	os.Exit(1)
}
