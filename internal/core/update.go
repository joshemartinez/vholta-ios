package core

import (
	"encoding/json"
	"errors"
	"io"
	"time"
)

// New versions of the program travel like everything else: from friend to friend. What makes one
// valid is its signature, checked by the app (internal/release), never who handed it over.

type updateNews struct {
	Sheet []byte `json:"m"` // the signed description of the version
	Blob  string `json:"id"`
	Size  int64  `json:"n"`
}

type updateDoc struct {
	News []updateNews `json:"news"`
}

func (e *Engine) loadUpdates() error {
	var doc updateDoc
	if _, err := e.cfg.Store.LoadDoc("updates", &doc); err != nil {
		return err
	}
	for _, n := range doc.News {
		if e.HasFile(n.Blob) {
			e.program = append(e.program, n)
		}
	}
	return nil
}

func (e *Engine) saveUpdates() {
	if err := e.cfg.Store.SaveDoc("updates", &updateDoc{e.program}); err != nil {
		e.emit("error", map[string]string{"code": "save_failed", "detail": err.Error()})
	}
}

// updateNews tells someone which versions we can pass on.
func (e *Engine) updateNews(l *Link) {
	if e.cfg.Judge == nil || !e.trusted(l.Peer) {
		return
	}
	for _, n := range e.program {
		e.sendJSON(l, "up.have", n)
	}
}

// onUpdateNews brings a version when the app says it is signed, newer and for this kind of device.
func (e *Engine) onUpdateNews(at string, body json.RawMessage) {
	var n updateNews
	if e.cfg.Judge == nil || !e.trusted(userOf(at)) || json.Unmarshal(body, &n) != nil || !validBlobID(n.Blob) || len(n.Sheet) > 32<<10 || n.Size <= 0 || n.Size > MaxFileSize {
		return
	}
	for _, o := range e.program {
		if o.Blob == n.Blob {
			return
		}
	}
	if !e.once("up|"+n.Blob, 10*time.Minute) {
		return
	}
	key, ok := e.cfg.Judge(n.Sheet, n.Size)
	if !ok {
		return
	}
	done := make(chan error, 1)
	if e.files.fetch(n.Blob, n.Size, map[string]bool{userOf(at): true}, blobProgram, done) != nil {
		return
	}
	go func() {
		select {
		case err := <-done:
			if err != nil {
				return
			}
			// What arrived is checked before anyone hears that we have it.
			if r, _, err := e.OpenFile(n.Blob, b64.EncodeToString(key)); err == nil {
				err = e.cfg.Prove(n.Sheet, r)
				_ = r.Close()
				if err == nil {
					e.haveProgram(n)
					return
				}
			}
			e.DropFile(n.Blob)
		case <-e.ctx.Done():
		}
	}()
}

func (e *Engine) haveProgram(n updateNews) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	for _, o := range e.program {
		if o.Blob == n.Blob {
			return
		}
	}
	e.program = append(e.program, n)
	for len(e.program) > 4 { // the newest ones are enough
		e.DropFile(e.program[0].Blob)
		e.program = e.program[1:]
	}
	e.saveUpdates()
	for _, l := range e.node.Links() {
		e.updateNews(l)
	}
	e.emit("update", map[string]any{"blob": n.Blob, "sheet": n.Sheet})
}

// AddProgram takes a version from a file, to install it or to pass it on. key must be the same for
// everyone, so that the sealed copy is too.
func (e *Engine) AddProgram(r io.Reader, key, sheet []byte) (string, error) {
	f, err := e.addBlob(r, "vholta", "", key, blobProgram)
	if err != nil {
		return "", err
	}
	e.haveProgram(updateNews{sheet, f.ID, f.Size})
	return f.ID, nil
}

// DropProgram stops keeping a version.
func (e *Engine) DropProgram(sheet []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, n := range e.program {
		if string(n.Sheet) == string(sheet) {
			e.program = append(e.program[:i:i], e.program[i+1:]...)
			e.DropFile(n.Blob)
			e.saveUpdates()
			return
		}
	}
}

// Programs lists the versions kept here.
func (e *Engine) Programs() (sheets [][]byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, n := range e.program {
		sheets = append(sheets, n.Sheet)
	}
	return sheets
}

// Program opens a version kept here.
func (e *Engine) Program(sheet, key []byte) (io.ReadSeekCloser, error) {
	e.mu.Lock()
	id := ""
	for _, n := range e.program {
		if string(n.Sheet) == string(sheet) {
			id = n.Blob
		}
	}
	e.mu.Unlock()
	if id == "" {
		return nil, errors.New("no_file")
	}
	r, _, err := e.OpenFile(id, b64.EncodeToString(key))
	return r, err
}
