package core

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// Files are cut in chunks and encrypted with a key that travels only inside the message. What is on
// disk, and what others hand over, is unreadable without that message.
const (
	chunkSize    = 64 << 10
	sealedChunk  = chunkSize + chacha20poly1305.Overhead
	MaxFileSize  = 512 << 20
	blobIDLen    = 20
	perSource    = 8
	farWindow    = 2
	askAgain     = 12 * time.Second
	stuckRequest = 45 * time.Second
)

// Why a file is here.
const (
	blobCached byte = iota // downloaded; can be downloaded again
	blobMine
	blobKept    // sealed, for someone who is away
	blobProgram // a signed version of the program, to pass it on
	blobSaved   // came from others and the person wants to keep it
)

type blob struct {
	ID     string
	Size   int64  // of the original
	Hashes []byte // 32 bytes per chunk
	Kind   byte
	Used   int64
}

func (b *blob) chunks() int { return int((b.Size + chunkSize - 1) / chunkSize) }

type fetch struct {
	id      string
	size    int64
	kind    byte
	users   map[string]bool // who may have it
	hashes  []byte
	have    []bool
	left    int
	flying  map[int]flight
	sources map[string]int // address of who has it -> requests in the air
	file    *os.File
	asked   time.Time
	last    time.Time
	wait    []chan error
	told    int
}

type flight struct {
	user string
	at   time.Time
}

type fileStore struct {
	e   *Engine
	dir string

	mu      sync.Mutex
	blobs   map[string]*blob
	fetches map[string]*fetch
	closed  bool
	stop    chan struct{}
	wg      sync.WaitGroup
}

func openFiles(e *Engine, dir string) (*fileStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f := &fileStore{e: e, dir: dir, blobs: map[string]*blob{}, fetches: map[string]*fetch{}, stop: make(chan struct{})}
	list, err := filepath.Glob(filepath.Join(dir, "*.idx"))
	if err != nil {
		return nil, err
	}
	for _, p := range list {
		raw, err := os.ReadFile(p)
		id := strings.TrimSuffix(filepath.Base(p), ".idx")
		if err != nil || len(raw) < 17 || !validBlobID(id) {
			continue
		}
		b := &blob{ID: id, Size: int64(binary.BigEndian.Uint64(raw)), Used: int64(binary.BigEndian.Uint64(raw[8:])), Kind: raw[16], Hashes: raw[17:]}
		if len(b.Hashes) != b.chunks()*32 || rootOf(b.Hashes) != id {
			continue
		}
		f.blobs[id] = b
	}
	parts, _ := filepath.Glob(filepath.Join(dir, "*.part"))
	for _, p := range parts {
		_ = os.Remove(p)
	}
	f.wg.Add(1)
	go f.loop()
	return f, nil
}

func validBlobID(id string) bool {
	raw, err := hex.DecodeString(id)
	return err == nil && len(raw) == blobIDLen && strings.ToLower(id) == id
}

func rootOf(hashes []byte) string {
	sum := sha256.Sum256(append([]byte("vh2/file|"), hashes...))
	return hex.EncodeToString(sum[:blobIDLen])
}

func (f *fileStore) path(id, ext string) string { return filepath.Join(f.dir, id+ext) }

func (f *fileStore) close() {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.closed = true
	close(f.stop)
	for id, x := range f.fetches {
		f.finish(x, errClosed)
		delete(f.fetches, id)
	}
	f.mu.Unlock()
	f.wg.Wait()
}

func (f *fileStore) saveIndex(b *blob) error {
	out := binary.BigEndian.AppendUint64(nil, uint64(b.Size))
	out = binary.BigEndian.AppendUint64(out, uint64(b.Used))
	out = append(out, b.Kind)
	tmp := f.path(b.ID, ".tmp")
	if err := os.WriteFile(tmp, append(out, b.Hashes...), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path(b.ID, ".idx"))
}

func chunkNonce(i int) []byte {
	n := make([]byte, chacha20poly1305.NonceSize)
	binary.BigEndian.PutUint64(n[4:], uint64(i))
	return n
}

// AddFile encrypts a file into the store and returns what the message must carry.
func (e *Engine) AddFile(r io.Reader, name, mime string) (*File, error) {
	return e.addBlob(r, name, mime, randBytes(32), blobMine)
}

func (e *Engine) addBlob(r io.Reader, name, mime string, key []byte, kind byte) (*File, error) {
	f := e.files
	aead, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(f.dir, "new-*.part")
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*File, error) {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	var hashes []byte
	var size int64
	buf := make([]byte, chunkSize)
	for i := 0; ; i++ {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			size += int64(n)
			if size > MaxFileSize {
				return fail(errors.New("file_too_big"))
			}
			box := aead.Seal(nil, chunkNonce(i), buf[:n], nil)
			sum := sha256.Sum256(box)
			hashes = append(hashes, sum[:]...)
			if _, err := tmp.Write(box); err != nil {
				return fail(err)
			}
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return fail(err)
		}
	}
	if size == 0 {
		return fail(errors.New("empty_file"))
	}
	if err := tmp.Close(); err != nil {
		return fail(err)
	}
	b := &blob{ID: rootOf(hashes), Size: size, Hashes: hashes, Kind: kind, Used: time.Now().Unix()}
	if err := os.Rename(tmp.Name(), f.path(b.ID, ".bin")); err != nil {
		return fail(err)
	}
	if err := f.saveIndex(b); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.blobs[b.ID] = b
	f.mu.Unlock()
	return &File{ID: b.ID, Key: b64.EncodeToString(key), Name: clip(filepath.Base(strings.ReplaceAll(name, "\\", "/")), 160), Mime: mime, Size: size}, nil
}

// OpenFile gives random access to the readable content of a file we have.
func (e *Engine) OpenFile(id, key string) (io.ReadSeekCloser, int64, error) {
	raw, err := b64.DecodeString(key)
	if err != nil || len(raw) != 32 {
		return nil, 0, errBadKey
	}
	aead, err := chacha20poly1305.New(raw)
	if err != nil {
		return nil, 0, err
	}
	f := e.files
	f.mu.Lock()
	b := f.blobs[id]
	if b != nil {
		b.Used = time.Now().Unix()
	}
	f.mu.Unlock()
	if b == nil {
		return nil, 0, os.ErrNotExist
	}
	file, err := os.Open(f.path(id, ".bin"))
	if err != nil {
		return nil, 0, err
	}
	return &blobReader{b: b, file: file, open: aead.Open, at: -1}, b.Size, nil
}

type blobReader struct {
	b    *blob
	file *os.File
	open func(dst, nonce, box, aad []byte) ([]byte, error)
	pos  int64
	at   int // chunk held in cur
	cur  []byte
}

func (r *blobReader) Close() error { return r.file.Close() }

func (r *blobReader) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += r.pos
	case io.SeekEnd:
		off += r.b.Size
	}
	if off < 0 {
		return 0, errors.New("negative position")
	}
	r.pos = off
	return off, nil
}

func (r *blobReader) Read(p []byte) (int, error) {
	if r.pos >= r.b.Size {
		return 0, io.EOF
	}
	i := int(r.pos / chunkSize)
	if i != r.at {
		box := make([]byte, sealedChunk)
		n, err := r.file.ReadAt(box, int64(i)*sealedChunk)
		if err != nil && err != io.EOF {
			return 0, err
		}
		plain, err := r.open(nil, chunkNonce(i), box[:n], nil)
		if err != nil {
			return 0, errBadBox
		}
		r.at, r.cur = i, plain
	}
	n := copy(p, r.cur[r.pos%chunkSize:])
	r.pos += int64(n)
	return n, nil
}

func (e *Engine) HasFile(id string) bool {
	e.files.mu.Lock()
	defer e.files.mu.Unlock()
	return e.files.blobs[id] != nil
}

// OwnFile tells whether we were the one who added a file.
func (e *Engine) OwnFile(id string) bool {
	e.files.mu.Lock()
	defer e.files.mu.Unlock()
	b := e.files.blobs[id]
	return b != nil && b.Kind == blobMine
}

func (f *fileStore) kind(id string) byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b := f.blobs[id]; b != nil {
		return b.Kind
	}
	return blobCached
}

// DropFile deletes our copy.
func (e *Engine) DropFile(id string) {
	f := e.files
	f.mu.Lock()
	delete(f.blobs, id)
	f.mu.Unlock()
	_ = os.Remove(f.path(id, ".idx"))
	_ = os.Remove(f.path(id, ".bin"))
}

// Fetch downloads a file from the members of a space who have it. It returns at once; progress
// arrives as "file" events. done, if given, receives the result.
func (e *Engine) Fetch(space string, file File, done chan error) error {
	if !validBlobID(file.ID) || file.Size <= 0 || file.Size > MaxFileSize {
		return errors.New("bad_file")
	}
	e.mu.Lock()
	s := e.spaces[space]
	users := map[string]bool{e.me: true} // our other devices too
	if s != nil {
		for u := range s.st.Members {
			users[u] = true
		}
		for _, n := range s.st.Meta.Nodes {
			users[n.User] = true
		}
	}
	for _, n := range e.nodes {
		users[n.User] = true
	}
	for u := range e.offers[file.ID] {
		users[u] = true
	}
	e.mu.Unlock()
	return e.files.fetch(file.ID, file.Size, users, blobCached, done)
}

func (f *fileStore) fetch(id string, size int64, users map[string]bool, kind byte, done chan error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return errClosed
	}
	if b := f.blobs[id]; b != nil {
		if b.Kind == blobKept && kind == blobCached {
			b.Kind = kind // it was for someone else; now it is ours too
			_ = f.saveIndex(b)
		}
		if done != nil {
			done <- nil
		}
		return nil
	}
	x := f.fetches[id]
	if x == nil {
		x = &fetch{id: id, size: size, kind: kind, users: users, flying: map[int]flight{}, sources: map[string]int{}, last: time.Now()}
		f.fetches[id] = x
	} else {
		for u := range users {
			x.users[u] = true
		}
		if kind == blobCached { // the user wants it now
			x.kind = kind
		}
	}
	if done != nil {
		x.wait = append(x.wait, done)
	}
	go f.look(x)
	return nil
}

// moreUsers adds someone who says they have a file we are looking for.
func (f *fileStore) moreUsers(id, user string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fetches[id]; x != nil && !x.users[user] {
		x.users[user] = true
		go f.look(x)
	}
}

// KeepFile saves a file that came from others from being cleared away, or lets it go again.
func (e *Engine) KeepFile(id string, on bool) {
	f := e.files
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.blobs[id]
	if b == nil {
		return
	}
	from, to := blobCached, blobSaved
	if !on {
		from, to = to, from
	}
	if b.Kind == from {
		b.Kind = to
		_ = f.saveIndex(b)
	}
}

func (e *Engine) CancelFetch(id string) {
	f := e.files
	f.mu.Lock()
	defer f.mu.Unlock()
	if x := f.fetches[id]; x != nil {
		f.finish(x, errors.New("cancelled"))
		delete(f.fetches, id)
	}
}

func (f *fileStore) progress() map[string]float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]float64{}
	for id, x := range f.fetches {
		if x.kind == blobCached {
			out[id] = x.ratio()
		}
	}
	return out
}

func (x *fetch) ratio() float64 {
	if x.have == nil {
		return 0
	}
	return float64(len(x.have)-x.left) / float64(len(x.have))
}

func (f *fileStore) finish(x *fetch, err error) {
	if x.file != nil {
		_ = x.file.Close()
		x.file = nil
	}
	state := "done"
	if err != nil {
		state = "failed"
		_ = os.Remove(f.path(x.id, ".part"))
	}
	for _, c := range x.wait {
		select {
		case c <- err:
		default:
		}
	}
	x.wait = nil
	if x.kind != blobCached {
		return
	}
	f.e.emit("file", map[string]any{"id": x.id, "state": state, "p": x.ratio()})
}

type (
	blobAsk struct {
		ID string `json:"id"`
	}
	blobHave struct {
		ID     string `json:"id"`
		Size   int64  `json:"n"`
		Hashes []byte `json:"h"`
	}
	blobGet struct {
		ID string `json:"id"`
		I  []int  `json:"i"`
	}
	blobFar struct {
		D []byte `json:"d"`
	}
)

// look asks around for people who have the file.
func (f *fileStore) look(x *fetch) {
	f.mu.Lock()
	x.asked = time.Now()
	busy := map[string]bool{}
	for at := range x.sources {
		busy[userOf(at)] = true
	}
	users := make([]string, 0, len(x.users))
	for u := range x.users {
		if !busy[u] {
			users = append(users, u)
		}
	}
	f.mu.Unlock()
	sort.Strings(users)
	f.e.mu.Lock()
	defer f.e.mu.Unlock()
	if f.e.closed {
		return
	}
	far := 0
	for _, u := range users {
		if f.e.node.LinkTo(u) != nil {
			f.e.send(u, "bl.q", blobAsk{x.id})
		} else if at := f.e.farAt(u); at != "" && far < 6 {
			far++
			f.e.send(at, "bl.q", blobAsk{x.id})
		}
	}
}

func (f *fileStore) loop() {
	defer f.wg.Done()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-f.stop:
			return
		case <-tick.C:
		}
		f.mu.Lock()
		now := time.Now()
		for _, x := range f.fetches {
			for i, fl := range x.flying {
				if now.Sub(fl.at) > stuckRequest {
					delete(x.flying, i)
					delete(x.sources, fl.user) // too slow or gone; it can offer again
				}
			}
			if now.Sub(x.asked) > askAgain && (len(x.sources) == 0 || now.Sub(x.last) > askAgain) {
				go f.look(x)
			}
			f.request(x)
		}
		f.mu.Unlock()
	}
}

// onMsg runs with the engine locked.
func (f *fileStore) onMsg(from, typ string, body json.RawMessage, l *Link) {
	switch typ {
	case "bl.q":
		var m blobAsk
		if json.Unmarshal(body, &m) != nil {
			return
		}
		f.mu.Lock()
		b := f.blobs[m.ID]
		f.mu.Unlock()
		if b != nil {
			f.e.send(from, "bl.have", blobHave{b.ID, b.Size, b.Hashes})
		}
	case "bl.have":
		var m blobHave
		if json.Unmarshal(body, &m) != nil {
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		x := f.fetches[m.ID]
		if x == nil || m.Size != x.size || !x.users[userOf(from)] {
			return
		}
		if x.have == nil {
			n := (&blob{Size: m.Size}).chunks()
			if len(m.Hashes) != n*32 || rootOf(m.Hashes) != x.id {
				return
			}
			file, err := os.OpenFile(f.path(x.id, ".part"), os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
			if err != nil {
				f.finish(x, err)
				delete(f.fetches, x.id)
				return
			}
			x.hashes, x.have, x.left, x.file = m.Hashes, make([]bool, n), n, file
		}
		if _, ok := x.sources[from]; !ok {
			x.sources[from] = 0
		}
		go func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.request(x)
		}()
	case "bl.get":
		var m blobGet
		if json.Unmarshal(body, &m) != nil || len(m.I) > perSource*2 {
			return
		}
		f.mu.Lock()
		b := f.blobs[m.ID]
		f.mu.Unlock()
		if b == nil {
			f.e.send(from, "bl.no", blobAsk{m.ID})
			return
		}
		go f.serve(from, l, b, m.I)
	case "bl.no":
		var m blobAsk
		if json.Unmarshal(body, &m) != nil {
			return
		}
		f.mu.Lock()
		if x := f.fetches[m.ID]; x != nil {
			f.forgetSource(x, from)
		}
		f.mu.Unlock()
	case "bl.far":
		var m blobFar
		if json.Unmarshal(body, &m) == nil {
			go f.chunk(from, m.D)
		}
	}
}

func (f *fileStore) serve(user string, l *Link, b *blob, list []int) {
	file, err := os.Open(f.path(b.ID, ".bin"))
	if err != nil {
		return
	}
	defer file.Close()
	id, _ := hex.DecodeString(b.ID)
	for _, i := range list {
		if i < 0 || i >= b.chunks() {
			continue
		}
		buf := make([]byte, blobIDLen+4+sealedChunk)
		copy(buf, id)
		binary.BigEndian.PutUint32(buf[blobIDLen:], uint32(i))
		n, err := file.ReadAt(buf[blobIDLen+4:], int64(i)*sealedChunk)
		if err != nil && err != io.EOF {
			return
		}
		buf = buf[:blobIDLen+4+n]
		if l != nil {
			if !l.Send(prioBulk, frChunk, buf) {
				return
			}
			continue
		}
		f.e.mu.Lock()
		f.e.send(user, "bl.far", blobFar{buf})
		f.e.mu.Unlock()
	}
}

func (f *fileStore) onChunk(l *Link, data []byte) { f.chunk(l.at(), data) }

func (f *fileStore) chunk(from string, data []byte) {
	if len(data) < blobIDLen+4 {
		return
	}
	id, i, box := hex.EncodeToString(data[:blobIDLen]), int(binary.BigEndian.Uint32(data[blobIDLen:])), data[blobIDLen+4:]
	f.mu.Lock()
	defer f.mu.Unlock()
	x := f.fetches[id]
	if x == nil || x.have == nil || i < 0 || i >= len(x.have) {
		return
	}
	if fl, ok := x.flying[i]; ok && fl.user == from {
		delete(x.flying, i)
		if n, ok := x.sources[from]; ok && n > 0 {
			x.sources[from] = n - 1
		}
	}
	sum := sha256.Sum256(box)
	if x.have[i] || string(sum[:]) != string(x.hashes[i*32:i*32+32]) {
		if !x.have[i] {
			f.forgetSource(x, from) // it sent something else
		}
		f.request(x)
		return
	}
	if _, err := x.file.WriteAt(box, int64(i)*sealedChunk); err != nil {
		f.finish(x, err)
		delete(f.fetches, id)
		return
	}
	x.have[i] = true
	x.left--
	x.last = time.Now()
	if x.left == 0 {
		b := &blob{ID: id, Size: x.size, Hashes: x.hashes, Kind: x.kind, Used: time.Now().Unix()}
		err := x.file.Close()
		x.file = nil
		if err == nil {
			err = os.Rename(f.path(id, ".part"), f.path(id, ".bin"))
		}
		if err == nil {
			err = f.saveIndex(b)
		}
		if err == nil {
			f.blobs[id] = b
			go f.e.gotFile(id, b.Size)
		}
		f.finish(x, err)
		delete(f.fetches, id)
		return
	}
	if pct := int(x.ratio() * 50); pct != x.told && x.kind == blobCached {
		x.told = pct
		f.e.emit("file", map[string]any{"id": id, "state": "loading", "p": x.ratio()})
	}
	f.request(x)
}

func (f *fileStore) forgetSource(x *fetch, user string) {
	delete(x.sources, user)
	for i, fl := range x.flying {
		if fl.user == user {
			delete(x.flying, i)
		}
	}
}

func (f *fileStore) unlinked(l *Link) {
	go func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, x := range f.fetches {
			f.forgetSource(x, l.at())
		}
	}()
}

// request keeps a few chunks in the air with every person who has the file. It runs with f.mu held;
// sending needs the engine lock, so it happens on its own goroutine.
func (f *fileStore) request(x *fetch) {
	if x.have == nil || x.left == 0 || f.closed {
		return
	}
	next := 0
	plan := map[string][]int{}
	users := make([]string, 0, len(x.sources))
	for u := range x.sources {
		users = append(users, u)
	}
	sort.Slice(users, func(i, j int) bool { return x.sources[users[i]] < x.sources[users[j]] })
	for _, u := range users {
		window := perSource
		if f.e.node.LinkTo(u) == nil {
			window = farWindow
		}
		for x.sources[u] < window {
			for next < len(x.have) && (x.have[next] || x.flying[next].user != "") {
				next++
			}
			if next >= len(x.have) {
				break
			}
			x.flying[next] = flight{u, time.Now()}
			x.sources[u]++
			plan[u] = append(plan[u], next)
		}
	}
	if len(plan) == 0 {
		return
	}
	id := x.id
	go func() {
		f.e.mu.Lock()
		defer f.e.mu.Unlock()
		for u, list := range plan {
			f.e.send(u, "bl.get", blobGet{id, list})
		}
	}()
}

// Usage tells how much room downloaded and own files take.
func (e *Engine) Usage() (mine, cached int64, count int) {
	f := e.files
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.blobs {
		switch b.Kind {
		case blobMine, blobSaved:
			mine += b.Size
		case blobCached:
			cached += b.Size
		}
	}
	return mine, cached, len(f.blobs)
}

// ClearCache removes downloaded files, oldest first, until at most keep bytes are left.
func (e *Engine) ClearCache(keep int64) int64 {
	f := e.files
	f.mu.Lock()
	var list []*blob
	var total int64
	for _, b := range f.blobs {
		if b.Kind == blobCached {
			list = append(list, b)
			total += b.Size
		}
	}
	f.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Used < list[j].Used })
	var freed int64
	for _, b := range list {
		if total <= keep {
			break
		}
		e.DropFile(b.ID)
		total -= b.Size
		freed += b.Size
	}
	return freed
}
