//go:build windows

package nearby

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	afBTH          = 32
	sockStream     = 1
	bthProtoRFCOMM = 3
	btPortAny      = 0xFFFFFFFF
	soRcvTimeo     = 0x1006
	soSndTimeo     = 0x1005
	solSocket      = 0xFFFF
)

var (
	ws2DLL          = syscall.NewLazyDLL("ws2_32.dll")
	procSocket      = ws2DLL.NewProc("socket")
	procBind        = ws2DLL.NewProc("bind")
	procListen      = ws2DLL.NewProc("listen")
	procAccept      = ws2DLL.NewProc("accept")
	procConnect     = ws2DLL.NewProc("connect")
	procSend        = ws2DLL.NewProc("send")
	procRecv        = ws2DLL.NewProc("recv")
	procCloseSocket = ws2DLL.NewProc("closesocket")
	procGetSockName = ws2DLL.NewProc("getsockname")
	procSetSockOpt  = ws2DLL.NewProc("setsockopt")
	procWSAGetLast  = ws2DLL.NewProc("WSAGetLastError")
)

// packSockAddrBTH encodes Microsoft ws2bth.h SOCKADDR_BTH (packed 30 bytes: uint16 family + uint64 btAddr + 16-byte GUID + uint32 port).
func packSockAddrBTH(btAddr uint64, port uint32) [30]byte {
	var b [30]byte
	binary.LittleEndian.PutUint16(b[0:2], afBTH)
	binary.LittleEndian.PutUint64(b[2:10], btAddr)
	// bytes [10:26] = serviceClassId (zeros when dialing/binding explicit RFCOMM channel)
	binary.LittleEndian.PutUint32(b[26:30], port)
	return b
}

func unpackSockAddrBTH(b [30]byte) (btAddr uint64, port uint32) {
	btAddr = binary.LittleEndian.Uint64(b[2:10])
	port = binary.LittleEndian.Uint32(b[26:30])
	return
}

func wsaLastErr(op string) error {
	code, _, _ := procWSAGetLast.Call()
	return fmt.Errorf("bluetooth rfcomm %s failed (WSA %d)", op, code)
}

type btNetAddr struct {
	addr    string
	channel int
}

func (a btNetAddr) Network() string { return "rfcomm" }
func (a btNetAddr) String() string  { return fmt.Sprintf("bt://%s:%d", a.addr, a.channel) }

// rfcommConn wraps a Winsock2 AF_BTH RFCOMM socket as a standard Go net.Conn.
type rfcommConn struct {
	fd     uintptr
	local  btNetAddr
	remote btNetAddr
	closed atomic.Bool
}

func (c *rfcommConn) Read(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	r, _, _ := procRecv.Call(c.fd, uintptr(unsafe.Pointer(&p[0])), uintptr(len(p)), 0)
	n := int(int32(r))
	if n == 0 {
		return 0, errors.New("EOF")
	}
	if n < 0 {
		if c.closed.Load() {
			return 0, net.ErrClosed
		}
		return 0, wsaLastErr("recv")
	}
	return n, nil
}

func (c *rfcommConn) Write(p []byte) (int, error) {
	if c.closed.Load() {
		return 0, net.ErrClosed
	}
	total := 0
	for total < len(p) {
		r, _, _ := procSend.Call(c.fd, uintptr(unsafe.Pointer(&p[total])), uintptr(len(p)-total), 0)
		n := int(int32(r))
		if n <= 0 {
			if c.closed.Load() {
				return total, net.ErrClosed
			}
			return total, wsaLastErr("send")
		}
		total += n
	}
	return total, nil
}

func (c *rfcommConn) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	_, _, _ = procCloseSocket.Call(c.fd)
	return nil
}

func (c *rfcommConn) LocalAddr() net.Addr  { return c.local }
func (c *rfcommConn) RemoteAddr() net.Addr { return c.remote }

func (c *rfcommConn) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	return c.SetWriteDeadline(t)
}

func (c *rfcommConn) SetReadDeadline(t time.Time) error {
	return setSocketTimeout(c.fd, soRcvTimeo, t)
}

func (c *rfcommConn) SetWriteDeadline(t time.Time) error {
	return setSocketTimeout(c.fd, soSndTimeo, t)
}

func setSocketTimeout(fd uintptr, opt uintptr, t time.Time) error {
	var ms uint32
	if !t.IsZero() {
		d := time.Until(t)
		if d < time.Millisecond {
			ms = 1
		} else {
			ms = uint32(d.Milliseconds())
		}
	}
	_, _, _ = procSetSockOpt.Call(fd, solSocket, opt, uintptr(unsafe.Pointer(&ms)), unsafe.Sizeof(ms))
	return nil
}

// rfcommListener listens on a local Windows Bluetooth RFCOMM channel for people nearby.
type rfcommListener struct {
	mu      sync.Mutex
	fd      uintptr
	channel int
	closed  atomic.Bool
}

func startRFCOMMListener(onConn func(btAddr string, conn net.Conn)) (*rfcommListener, error) {
	// Ensure Winsock is initialized via Go net stack.
	_, _ = net.Interfaces()

	fd, _, _ := procSocket.Call(afBTH, sockStream, bthProtoRFCOMM)
	if fd == ^uintptr(0) {
		return nil, wsaLastErr("socket")
	}

	sa := packSockAddrBTH(0, btPortAny)
	r, _, _ := procBind.Call(fd, uintptr(unsafe.Pointer(&sa[0])), uintptr(len(sa)))
	if int32(r) != 0 {
		_, _, _ = procCloseSocket.Call(fd)
		return nil, wsaLastErr("bind")
	}

	var bound [30]byte
	nameLen := int32(len(bound))
	r, _, _ = procGetSockName.Call(fd, uintptr(unsafe.Pointer(&bound[0])), uintptr(unsafe.Pointer(&nameLen)))
	if int32(r) != 0 {
		_, _, _ = procCloseSocket.Call(fd)
		return nil, wsaLastErr("getsockname")
	}
	localBT, assignedPort := unpackSockAddrBTH(bound)

	r, _, _ = procListen.Call(fd, 8)
	if int32(r) != 0 {
		_, _, _ = procCloseSocket.Call(fd)
		return nil, wsaLastErr("listen")
	}

	ln := &rfcommListener{
		fd:      fd,
		channel: int(assignedPort),
	}

	go func() {
		for !ln.closed.Load() {
			var peerSA [30]byte
			peerLen := int32(len(peerSA))
			cfd, _, _ := procAccept.Call(fd, uintptr(unsafe.Pointer(&peerSA[0])), uintptr(unsafe.Pointer(&peerLen)))
			if cfd == ^uintptr(0) {
				if ln.closed.Load() {
					return
				}
				time.Sleep(150 * time.Millisecond)
				continue
			}
			peerBT, peerPort := unpackSockAddrBTH(peerSA)
			peerStr := FormatBTAddr(peerBT)
			conn := &rfcommConn{
				fd:     cfd,
				local:  btNetAddr{addr: FormatBTAddr(localBT), channel: int(assignedPort)},
				remote: btNetAddr{addr: peerStr, channel: int(peerPort)},
			}
			if onConn != nil {
				go onConn(peerStr, conn)
			} else {
				_ = conn.Close()
			}
		}
	}()

	return ln, nil
}

func (l *rfcommListener) Channel() int {
	if l == nil {
		return 0
	}
	return l.channel
}

func (l *rfcommListener) Close() {
	if l == nil || l.closed.Swap(true) {
		return
	}
	_, _, _ = procCloseSocket.Call(l.fd)
}

// DialBluetooth connects by Bluetooth, with no network at all. Windows can only call other computers:
// phones listen on a kind of channel it does not offer, so they are the ones who call.
func DialBluetooth(ctx context.Context, btAddrStr string, channel int) (net.Conn, error) {
	if channel <= 0 || channel > 30 {
		return nil, fmt.Errorf("invalid RFCOMM channel %d", channel)
	}
	addrU64, err := ParseBTAddr(btAddrStr)
	if err != nil {
		return nil, err
	}
	_, _ = net.Interfaces()

	fd, _, _ := procSocket.Call(afBTH, sockStream, bthProtoRFCOMM)
	if fd == ^uintptr(0) {
		return nil, wsaLastErr("socket")
	}

	// Cancel connect if ctx expires by closing the socket from a watcher goroutine.
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_, _, _ = procCloseSocket.Call(fd)
		case <-done:
		}
	}()

	sa := packSockAddrBTH(addrU64, uint32(channel))
	r, _, _ := procConnect.Call(fd, uintptr(unsafe.Pointer(&sa[0])), uintptr(len(sa)))
	close(done)

	if int32(r) != 0 {
		_, _, _ = procCloseSocket.Call(fd)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, wsaLastErr("connect")
	}

	return &rfcommConn{
		fd:     fd,
		remote: btNetAddr{addr: FormatBTAddr(addrU64), channel: channel},
	}, nil
}
