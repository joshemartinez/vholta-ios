// Package release proves that a copy of the program is the one its makers published. A signed file
// is the program followed by its sheet, which says what it is and carries an Ed25519 signature; a
// Windows or Linux program works the same with it at the end.
package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
)

const (
	domain    = "vholta-release-v1\n"
	trailer   = "VHSIGN1\n"
	maxSheet  = 32 << 10
	extraTail = 4 + len(trailer)
)

var (
	ErrUnsigned = errors.New("update_unsigned")
	ErrForged   = errors.New("update_forged")
	ErrOther    = errors.New("update_other_device")
	ErrOld      = errors.New("update_old")
)

// Sheet describes one version for one kind of device.
type Sheet struct {
	App      string            `json:"app"`
	Version  string            `json:"version"`
	Platform string            `json:"platform"` // windows-amd64, linux-amd64, android, ios
	Name     string            `json:"name"`     // of the file once installed
	Size     int64             `json:"size"`     // without the sheet
	SHA256   string            `json:"sha256"`
	Date     string            `json:"date"`
	Notes    map[string]string `json:"notes,omitempty"` // by language

	raw []byte
}

// Platform is the one of this program.
func Platform() string {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return runtime.GOOS // one package for every processor
	}
	return runtime.GOOS + "-" + runtime.GOARCH
}

// Raw is the sheet with its signature, as it travels.
func (s *Sheet) Raw() []byte { return s.raw }

// Key seals the copies that friends keep for each other. It is the same for everyone.
func (s *Sheet) Key() []byte {
	k := sha256.Sum256([]byte("vholta-release-key\n" + s.SHA256))
	return k[:]
}

// Order compares versions such as 3.0.12.
func Order(v string) int {
	n := 0
	parts := strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3)
	for i := 0; i < 3; i++ {
		x := 0
		if i < len(parts) {
			num, _, _ := strings.Cut(parts[i], "-")
			x, _ = strconv.Atoi(num)
		}
		n = n*10000 + min(max(x, 0), 9999)
	}
	return n
}

// Parse checks the signature of a sheet with the key that is part of this program.
func Parse(raw []byte) (*Sheet, error) { return parseWith(raw, trusted()) }

func parseWith(raw []byte, keys []ed25519.PublicKey) (*Sheet, error) {
	if len(raw) <= ed25519.SignatureSize || len(raw) > maxSheet {
		return nil, ErrUnsigned
	}
	body, sig := raw[:len(raw)-ed25519.SignatureSize], raw[len(raw)-ed25519.SignatureSize:]
	good := false
	for _, k := range keys {
		good = good || ed25519.Verify(k, append([]byte(domain), body...), sig)
	}
	if !good {
		return nil, ErrForged
	}
	var s Sheet
	if json.Unmarshal(body, &s) != nil || s.App != "vholta" || len(s.SHA256) != 64 || s.Size <= 0 || s.Version == "" {
		return nil, ErrForged
	}
	s.raw = append([]byte{}, raw...)
	return &s, nil
}

// Check reads a signed file to the end and tells what it is. The reader stays at its beginning.
func Check(r io.ReadSeeker) (*Sheet, error) { return checkWith(r, trusted()) }

func checkWith(r io.ReadSeeker, keys []ed25519.PublicKey) (*Sheet, error) {
	end, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, err
	}
	if end < int64(extraTail) {
		return nil, ErrUnsigned
	}
	tail := make([]byte, extraTail)
	if _, err := r.Seek(end-int64(extraTail), io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(r, tail); err != nil {
		return nil, err
	}
	n := int64(binary.BigEndian.Uint32(tail))
	if !bytes.Equal(tail[4:], []byte(trailer)) || n > maxSheet || n > end-int64(extraTail) {
		return nil, ErrUnsigned
	}
	size := end - int64(extraTail) - n
	raw := make([]byte, n)
	if _, err := r.Seek(size, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(r, raw); err != nil {
		return nil, err
	}
	s, err := parseWith(raw, keys)
	if err != nil {
		return nil, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	h := sha256.New()
	if _, err := io.CopyN(h, r, size); err != nil {
		return nil, err
	}
	if s.Size != size || hex.EncodeToString(h.Sum(nil)) != s.SHA256 {
		return nil, ErrForged
	}
	_, err = r.Seek(0, io.SeekStart)
	return s, err
}

// CheckFile is Check for a file on disk.
func CheckFile(path string) (*Sheet, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return Check(f)
}

// Hash is the SHA-256 of a whole file, for whoever wants to compare it by hand.
func Hash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

// Fits tells whether a version is for this device and newer than the one that runs.
func (s *Sheet) Fits(platform, version string) error {
	switch {
	case s.Platform != platform:
		return ErrOther
	case Order(s.Version) <= Order(version):
		return ErrOld
	}
	return nil
}

// Sign writes a signed copy of a program.
func Sign(key ed25519.PrivateKey, s Sheet, program io.Reader, out io.Writer) (*Sheet, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), program)
	if err != nil {
		return nil, err
	}
	s.App, s.Size, s.SHA256 = "vholta", n, hex.EncodeToString(h.Sum(nil))
	body, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	raw := append(body, ed25519.Sign(key, append([]byte(domain), body...))...)
	if len(raw) > maxSheet {
		return nil, fmt.Errorf("the sheet is too long: %d bytes", len(raw))
	}
	tail := append(append([]byte{}, raw...), 0, 0, 0, 0)
	binary.BigEndian.PutUint32(tail[len(raw):], uint32(len(raw)))
	if _, err := out.Write(append(tail, trailer...)); err != nil {
		return nil, err
	}
	s.raw = raw
	return &s, nil
}
