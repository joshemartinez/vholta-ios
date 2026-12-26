package vault

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"acr/internal/core"
)

// Names on disk say nothing: they are a keyed hash of the real one.
func (k *keyring) name(kind, name string) string {
	m := hmac.New(sha256.New, k.Data)
	m.Write([]byte(kind + "/" + name))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

func (v *Vault) keys() (*keyring, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return nil, ErrLocked
	}
	return v.ring, nil
}

func (v *Vault) dataPath(name string) string { return filepath.Join(v.dir, dataFolder, name) }

func (v *Vault) BlobDir() string { return filepath.Join(v.dir, blobFolder) }

func (v *Vault) LoadDoc(name string, dst any) (bool, error) {
	k, err := v.keys()
	if err != nil {
		return false, err
	}
	raw, err := os.ReadFile(v.dataPath(k.name("doc", name) + ".doc"))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	plain, err := newBox(k.Data, "doc/"+name).open(raw, []byte("doc/"+name))
	if err != nil {
		return false, err
	}
	defer clear(plain)
	return true, json.Unmarshal(plain, dst)
}

func (v *Vault) SaveDoc(name string, src any) error {
	k, err := v.keys()
	if err != nil {
		return err
	}
	plain, err := json.Marshal(src)
	if err != nil {
		return err
	}
	defer clear(plain)
	return writeFile(v.dataPath(k.name("doc", name)+".doc"), newBox(k.Data, "doc/"+name).seal(plain, []byte("doc/"+name)))
}

func (v *Vault) OpenLog(name string) (core.Log, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return nil, ErrLocked
	}
	if l := v.logs[name]; l != nil && !l.gone() {
		return l, nil
	}
	if err := os.MkdirAll(filepath.Join(v.dir, dataFolder), 0o700); err != nil {
		return nil, err
	}
	l := &journal{path: v.dataPath(v.ring.name("log", name) + ".log"), box: newBox(v.ring.Data, "log/"+name)}
	v.logs[name] = l
	return l, nil
}

var journalMagic = []byte("VHJ2")

const (
	journalHead = 20 // magic and a random id
	maxRecord   = 4 << 20
)

// journal is a file that only grows. Every record is sealed with its position and the id of the
// file, so records cannot be moved, removed from the middle or mixed with an older copy.
type journal struct {
	path string
	box  *box

	mu     sync.Mutex
	f      *os.File
	id     []byte
	n      uint64
	size   int64
	closed bool
}

func (l *journal) gone() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

func recordAAD(id []byte, n uint64) []byte {
	return binary.BigEndian.AppendUint64(append(make([]byte, 0, 24), id...), n)
}

// open reads the file once to find its end. fn may be nil.
func (l *journal) scan(fn func([]byte) error) error {
	if l.closed {
		return ErrLocked
	}
	if l.f == nil {
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return err
		}
		l.f = f
	}
	if _, err := l.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReaderSize(l.f, 1<<18)
	head := make([]byte, journalHead)
	if _, err := io.ReadFull(r, head); err != nil || !bytes.Equal(head[:4], journalMagic) {
		if err == nil || errors.Is(err, io.ErrUnexpectedEOF) {
			if err := l.keepDamaged(); err != nil {
				return err
			}
		}
		return l.begin()
	}
	l.id, l.n, l.size = head[4:], 0, journalHead
	size := make([]byte, 4)
	for {
		if _, err := io.ReadFull(r, size); err == io.EOF {
			return nil
		} else if err != nil {
			return l.cut(false)
		}
		n := binary.BigEndian.Uint32(size)
		if n > maxRecord {
			return l.cut(true)
		}
		raw := make([]byte, n)
		if _, err := io.ReadFull(r, raw); err != nil {
			return l.cut(false) // the power went out while writing
		}
		plain, err := l.box.open(raw, recordAAD(l.id, l.n))
		if err != nil {
			return l.cut(true)
		}
		l.n++
		l.size += int64(4 + n)
		if fn != nil {
			if err := fn(plain); err != nil {
				return err
			}
		}
	}
}

// cut drops an unusable end. What others have comes back by itself when we meet them.
func (l *journal) cut(damaged bool) error {
	if damaged {
		if err := l.keepDamaged(); err != nil {
			return err
		}
	}
	return l.f.Truncate(l.size)
}

func (l *journal) keepDamaged() error {
	info, err := l.f.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	out, err := os.OpenFile(fmt.Sprintf("%s.bad-%d", l.path, time.Now().Unix()), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, io.NewSectionReader(l.f, 0, info.Size()))
	return err
}

func (l *journal) begin() error {
	l.id, l.n, l.size = random(16), 0, journalHead
	if err := l.f.Truncate(0); err != nil {
		return err
	}
	_, err := l.f.WriteAt(append(append([]byte{}, journalMagic...), l.id...), 0)
	return err
}

func (l *journal) Replay(fn func([]byte) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.scan(fn)
}

func (l *journal) ready() error {
	if l.closed {
		return ErrLocked
	}
	if l.f == nil {
		return l.scan(nil)
	}
	return nil
}

func (l *journal) frames(id []byte, n uint64, recs [][]byte) []byte {
	var out []byte
	for i, rec := range recs {
		raw := l.box.seal(rec, recordAAD(id, n+uint64(i)))
		out = append(binary.BigEndian.AppendUint32(out, uint32(len(raw))), raw...)
	}
	return out
}

func (l *journal) Append(recs [][]byte, sync bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.ready(); err != nil {
		return err
	}
	if len(recs) > 0 {
		buf := l.frames(l.id, l.n, recs)
		if _, err := l.f.WriteAt(buf, l.size); err != nil {
			_ = l.f.Truncate(l.size)
			return err
		}
		l.n += uint64(len(recs))
		l.size += int64(len(buf))
	}
	if sync {
		return l.f.Sync()
	}
	return nil
}

// Rewrite replaces the whole journal, for example to forget deleted messages for good.
func (l *journal) Rewrite(recs [][]byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.ready(); err != nil {
		return err
	}
	id := random(16)
	buf := append(append(append([]byte{}, journalMagic...), id...), l.frames(id, 0, recs)...)
	if err := l.f.Close(); err != nil {
		return err
	}
	l.f = nil
	if err := writeFile(l.path, buf); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	l.f, l.id, l.n, l.size = f, id, uint64(len(recs)), int64(len(buf))
	return nil
}

func (l *journal) Remove() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	l.closed = true
	err := retry(func() error { return os.Remove(l.path) })
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (l *journal) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.f == nil {
		return nil
	}
	_ = l.f.Sync()
	err := l.f.Close()
	l.f = nil
	return err
}

// retry waits out antivirus and indexers, which open new files for a moment.
func retry(fn func() error) error {
	var err error
	for i := 0; i < 12; i++ {
		if err = fn(); err == nil || os.IsNotExist(err) {
			return err
		}
		time.Sleep(time.Duration(5+i*10) * time.Millisecond)
	}
	return err
}

// writeFile replaces a file so that a power cut leaves either the old or the new one.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = retry(func() error { return os.Rename(tmp, path) })
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// WriteFile is writeFile for the settings of the app.
func WriteFile(path string, data []byte) error { return writeFile(path, data) }

func shred(path string) {
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() < 64<<20 {
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			_, _ = f.Write(random(int(info.Size())))
			_ = f.Sync()
			_ = f.Close()
		}
	}
	_ = retry(func() error { return os.Remove(path) })
}
