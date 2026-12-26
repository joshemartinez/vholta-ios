package core

import (
	"encoding/json"
	"sync"
)

// Storage keeps everything the engine remembers. The app uses an encrypted one on disk
// (internal/store); tests use the one in memory.
type Storage interface {
	LoadDoc(name string, v any) (bool, error)
	SaveDoc(name string, v any) error
	OpenLog(name string) (Log, error)
	BlobDir() string
}

// Log is an append-only list of records.
type Log interface {
	Replay(fn func(rec []byte) error) error
	Append(recs [][]byte, sync bool) error
	Rewrite(recs [][]byte) error
	Remove() error
	Close() error
}

type memStorage struct {
	mu   sync.Mutex
	docs map[string][]byte
	logs map[string]*memLog
	dir  string
}

// NewMemStorage keeps everything in memory. Blobs go to dir.
func NewMemStorage(dir string) Storage {
	return &memStorage{docs: map[string][]byte{}, logs: map[string]*memLog{}, dir: dir}
}

func (m *memStorage) BlobDir() string { return m.dir }

func (m *memStorage) LoadDoc(name string, v any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.docs[name]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, v)
}

func (m *memStorage) SaveDoc(name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docs[name] = raw
	return nil
}

func (m *memStorage) OpenLog(name string) (Log, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.logs[name]
	if l == nil {
		l = &memLog{}
		m.logs[name] = l
	}
	return l, nil
}

type memLog struct {
	mu   sync.Mutex
	recs [][]byte
}

func (l *memLog) Replay(fn func([]byte) error) error {
	l.mu.Lock()
	recs := append([][]byte{}, l.recs...)
	l.mu.Unlock()
	for _, r := range recs {
		if err := fn(r); err != nil {
			return err
		}
	}
	return nil
}

func (l *memLog) Append(recs [][]byte, _ bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range recs {
		l.recs = append(l.recs, append([]byte{}, r...))
	}
	return nil
}

func (l *memLog) Rewrite(recs [][]byte) error {
	l.mu.Lock()
	l.recs = nil
	l.mu.Unlock()
	return l.Append(recs, true)
}

func (l *memLog) Remove() error { return l.Rewrite(nil) }
func (l *memLog) Close() error  { return nil }
