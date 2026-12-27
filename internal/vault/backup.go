package vault

import (
	"archive/tar"
	"bufio"
	"bytes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/chacha20poly1305"
)

// A backup is a tar sealed in pieces, so its size does not matter and a cut or edited file is
// noticed: magic, Argon2id parameters, salt, and pieces of [u32 length][sealed bytes]. The last
// piece says it is the last.
var backupMagic = []byte("VHBAK2")

const backupPiece = 256 << 10

var ErrBackup = errors.New("backup_damaged")

type sealer struct {
	w    io.Writer
	aead cipher.AEAD
	n    uint64
	buf  []byte
}

func pieceNonce(n uint64, last bool) []byte {
	out := make([]byte, chacha20poly1305.NonceSize)
	binary.BigEndian.PutUint64(out, n)
	if last {
		out[8] = 1
	}
	return out
}

func (s *sealer) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		n := min(len(p), backupPiece-len(s.buf))
		s.buf = append(s.buf, p[:n]...)
		p = p[n:]
		if len(s.buf) == backupPiece && len(p) > 0 {
			if err := s.flush(false); err != nil {
				return 0, err
			}
		}
	}
	return total, nil
}

func (s *sealer) flush(last bool) error {
	out := s.aead.Seal(make([]byte, 4, 4+len(s.buf)+16), pieceNonce(s.n, last), s.buf, nil)
	binary.BigEndian.PutUint32(out, uint32(len(out)-4))
	s.n++
	s.buf = s.buf[:0]
	_, err := s.w.Write(out)
	return err
}

type opener struct {
	r    *bufio.Reader
	aead cipher.AEAD
	n    uint64
	buf  []byte
	last bool
}

func (o *opener) Read(p []byte) (int, error) {
	for len(o.buf) == 0 {
		if o.last {
			return 0, io.EOF
		}
		head := make([]byte, 4)
		if _, err := io.ReadFull(o.r, head); err != nil {
			return 0, ErrBackup
		}
		n := binary.BigEndian.Uint32(head)
		if n > backupPiece+16 {
			return 0, ErrBackup
		}
		raw := make([]byte, n)
		if _, err := io.ReadFull(o.r, raw); err != nil {
			return 0, ErrBackup
		}
		_, err := o.r.Peek(1)
		o.last = err != nil
		plain, err := o.aead.Open(nil, pieceNonce(o.n, o.last), raw, nil)
		if err != nil {
			if o.n == 0 {
				return 0, ErrWrong
			}
			return 0, ErrBackup
		}
		o.n++
		o.buf = plain
	}
	n := copy(p, o.buf)
	o.buf = o.buf[n:]
	return n, nil
}

func backupAEAD(password string, a argon, salt []byte) cipher.AEAD {
	root := a.root(password, salt)
	defer clear(root)
	aead, err := chacha20poly1305.New(derive(root, salt, "vholta-2/backup"))
	if err != nil {
		panic(err)
	}
	return aead
}

// Export writes everything to w. keep chooses which attachments go along, by file name.
func (v *Vault) Export(w io.Writer, password string, keep func(name string) bool) error {
	if len([]rune(password)) < minPassword {
		return ErrShort
	}
	k, err := v.keys()
	if err != nil {
		return err
	}
	a, salt := argon{argonTime, argonMemory, argonThreads}, random(32)
	head := append([]byte{}, backupMagic...)
	head = binary.BigEndian.AppendUint32(head, a.Time)
	head = binary.BigEndian.AppendUint32(head, a.Memory)
	head = append(append(head, a.Threads), salt...)
	if _, err := w.Write(head); err != nil {
		return err
	}
	s := &sealer{w: w, aead: backupAEAD(password, a, salt)}
	t := tar.NewWriter(s)
	put := func(name string, size int64, r io.Reader) error {
		if err := t.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := io.CopyN(t, r, size)
		return err
	}
	c := *k
	c.Device, c.Panic, c.Rescue, c.Noted = "", false, "", false
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	defer clear(raw)
	if err := put("keyring", int64(len(raw)), bytes.NewReader(raw)); err != nil {
		return err
	}
	if raw, err := os.ReadFile(filepath.Join(v.dir, "settings.json")); err == nil {
		if err := put("settings.json", int64(len(raw)), bytes.NewReader(raw)); err != nil {
			return err
		}
	}
	for _, folder := range []string{dataFolder, blobFolder} {
		list, err := os.ReadDir(filepath.Join(v.dir, folder))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		for _, f := range list {
			name := f.Name()
			if f.IsDir() || !(strings.HasSuffix(name, ".doc") || strings.HasSuffix(name, ".log") || strings.HasSuffix(name, ".idx") || strings.HasSuffix(name, ".bin")) {
				continue
			}
			if folder == blobFolder && (keep == nil || !keep(name)) {
				continue
			}
			if err := v.pack(filepath.Join(v.dir, folder, name), func(size int64, r io.Reader) error {
				return put(folder+"/"+name, size, r)
			}); err != nil {
				return err
			}
		}
	}
	if err := t.Close(); err != nil {
		return err
	}
	return s.flush(true)
}

// pack reads a file while nobody writes to it.
func (v *Vault) pack(path string, fn func(size int64, r io.Reader) error) error {
	v.mu.Lock()
	var l *journal
	for _, x := range v.logs {
		if x.path == path {
			l = x
		}
	}
	v.mu.Unlock()
	if l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return fn(info.Size(), f)
}

// Backup is a copy that was read, checked and left ready to take the place of what is here.
type Backup struct {
	ring *keyring
	dir  string
}

func (b *Backup) Discard() { _ = os.RemoveAll(b.dir) }

// ReadBackup unpacks a backup without changing anything else.
func (v *Vault) ReadBackup(r io.Reader, password string) (*Backup, error) {
	br := bufio.NewReaderSize(r, 1<<16)
	head := make([]byte, len(backupMagic)+9+32)
	if _, err := io.ReadFull(br, head); err != nil || !bytes.Equal(head[:6], backupMagic) {
		return nil, ErrBackup
	}
	a := argon{binary.BigEndian.Uint32(head[6:]), binary.BigEndian.Uint32(head[10:]), head[14]}
	if !a.valid() {
		return nil, ErrBackup
	}
	b := &Backup{dir: filepath.Join(v.dir, "incoming")}
	b.Discard()
	if err := b.unpack(tar.NewReader(&opener{r: br, aead: backupAEAD(password, a, head[15:])})); err != nil {
		b.Discard()
		return nil, err
	}
	return b, nil
}

func (b *Backup) unpack(t *tar.Reader) error {
	for {
		h, err := t.Next()
		if err == io.EOF {
			break
		}
		if errors.Is(err, ErrWrong) {
			return ErrWrong
		}
		if err != nil {
			return ErrBackup
		}
		if h.Name == "keyring" && h.Size < 4096 {
			raw, err := io.ReadAll(t)
			if err != nil {
				return ErrBackup
			}
			var k keyring
			err = json.Unmarshal(raw, &k)
			clear(raw)
			k.Device = NewDevice() // never continue the logs of the copy this came from
			if err != nil || !k.ok() {
				return ErrBackup
			}
			b.ring = &k
			continue
		}
		folder, name, two := strings.Cut(h.Name, "/")
		if !two {
			folder, name = "", h.Name
		}
		if h.Typeflag != tar.TypeReg || name != filepath.Base(name) || strings.ContainsAny(name, `/\:`) || strings.HasPrefix(name, ".") ||
			folder != dataFolder && folder != blobFolder && h.Name != "settings.json" {
			return ErrBackup
		}
		if err := os.MkdirAll(filepath.Join(b.dir, folder), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(filepath.Join(b.dir, folder, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, t)
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
	}
	if b.ring == nil {
		return ErrBackup
	}
	return nil
}

// Restore puts a backup in place. The vault ends open and without password.
func (v *Vault) Restore(b *Backup) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.forget()
	for _, folder := range []string{dataFolder, blobFolder} {
		if err := retry(func() error { return os.RemoveAll(filepath.Join(v.dir, folder)) }); err != nil {
			return err
		}
		if _, err := os.Stat(filepath.Join(b.dir, folder)); err == nil {
			if err := retry(func() error { return os.Rename(filepath.Join(b.dir, folder), filepath.Join(v.dir, folder)) }); err != nil {
				return err
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(b.dir, "settings.json")); err == nil {
		_ = writeFile(filepath.Join(v.dir, "settings.json"), raw)
	}
	v.free, v.key = nil, nil
	if err := v.saveOpen(b.ring); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(v.dir, recordFile))
	v.dropBiometric(v.rec)
	v.ring, v.rec = b.ring, nil
	return nil
}
