//go:build windows

package nearby

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/saltosystems/winrt-go"
	"github.com/saltosystems/winrt-go/windows/devices/bluetooth/advertisement"
	"github.com/saltosystems/winrt-go/windows/foundation"
	"github.com/saltosystems/winrt-go/windows/storage/streams"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	btAPI                = syscall.NewLazyDLL("BluetoothApis.dll")
	procBTFindFirstRadio = btAPI.NewProc("BluetoothFindFirstRadio")
	procBTFindRadioClose = btAPI.NewProc("BluetoothFindRadioClose")
	procBTGetRadioInfo   = btAPI.NewProc("BluetoothGetRadioInfo")
	procBTIsConnectable  = btAPI.NewProc("BluetoothIsConnectable")
)

type btFindRadioParams struct {
	dwSize uint32
}

type btRadioInfo struct {
	dwSize          uint32
	_pad            uint32
	address         uint64
	szName          [248]uint16
	ulClassofDevice uint32
	lmpSubversion   uint16
	manufacturer    uint16
}

type btRadioState struct {
	HardwareFound bool
	RadioOn       bool
	RadioName     string
	RadioAddr     string
}

func probeBluetoothRadio() btRadioState {
	var st btRadioState
	if err := btAPI.Load(); err == nil {
		params := btFindRadioParams{dwSize: uint32(unsafe.Sizeof(btFindRadioParams{}))}
		var radioHandle windows.Handle
		findHandle, _, _ := procBTFindFirstRadio.Call(
			uintptr(unsafe.Pointer(&params)),
			uintptr(unsafe.Pointer(&radioHandle)),
		)
		if findHandle != 0 {
			defer procBTFindRadioClose.Call(findHandle)
			defer windows.CloseHandle(radioHandle)
			st.HardwareFound = true
			st.RadioOn = true

			var info btRadioInfo
			info.dwSize = uint32(unsafe.Sizeof(info))
			res, _, _ := procBTGetRadioInfo.Call(uintptr(radioHandle), uintptr(unsafe.Pointer(&info)))
			if res == 0 {
				st.RadioAddr = FormatBTAddr(info.address)
				st.RadioName = strings.TrimSpace(windows.UTF16ToString(info.szName[:]))
			}
			// Double-check radio is actually active/connectable if API responds.
			if procBTIsConnectable.Find() == nil {
				// Even if not discoverable, having an open radio handle means Bluetooth radio is powered ON.
				st.RadioOn = true
			}
			return st
		}
	}

	// BluetoothFindFirstRadio returns 0 when the Bluetooth radio is powered OFF in Windows Settings.
	// Inspect HKLM\SYSTEM\CurrentControlSet\Enum\BTH\MS_BTHLE to distinguish "radio OFF" vs "no hardware".
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Enum\BTH\MS_BTHLE`, registry.ENUMERATE_SUB_KEYS); err == nil {
		names, _ := k.ReadSubKeyNames(4)
		_ = k.Close()
		if len(names) > 0 {
			st.HardwareFound = true
			st.RadioOn = false
			st.RadioName = "Bluetooth"
			return st
		}
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Enum\BTH\MS_BTHBRB`, registry.ENUMERATE_SUB_KEYS); err == nil {
		names, _ := k.ReadSubKeyNames(4)
		_ = k.Close()
		if len(names) > 0 {
			st.HardwareFound = true
			st.RadioOn = false
			st.RadioName = "Bluetooth"
		}
	}
	return st
}

type windowsBT struct {
	h btHooks

	mu      sync.Mutex
	enabled bool
	running bool
	cancel  context.CancelFunc
	pokes   chan struct{}
}

func newBluetooth(h btHooks) btDriver { return &windowsBT{h: h, pokes: make(chan struct{}, 2)} }

func (b *windowsBT) start(parent context.Context, enabled bool) {
	b.mu.Lock()
	b.enabled = enabled
	if b.running {
		b.mu.Unlock()
		b.refresh()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	b.cancel, b.running = cancel, true
	b.mu.Unlock()
	go b.loop(ctx)
}

func (b *windowsBT) enable(on bool) {
	b.mu.Lock()
	b.enabled = on
	b.mu.Unlock()
	b.refresh()
}

func (b *windowsBT) stop() {
	b.mu.Lock()
	cancel := b.cancel
	b.cancel, b.running = nil, false
	b.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (b *windowsBT) refresh() {
	select {
	case b.pokes <- struct{}{}:
	default:
	}
}

func (b *windowsBT) isEnabled() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.enabled
}

func (b *windowsBT) loop(ctx context.Context) {
	// Lock this goroutine to an OS thread and initialize WinRT MTA once.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_ = ole.RoInitialize(1)

	var watcher *advertisement.BluetoothLEAdvertisementWatcher
	var recvToken foundation.EventRegistrationToken
	var recvHandler *foundation.TypedEventHandler
	var publisher *advertisement.BluetoothLEAdvertisementPublisher
	var rfcomm *rfcommListener
	var lastPayload []byte

	stopAll := func() {
		if watcher != nil {
			_ = watcher.Stop()
			_ = watcher.RemoveReceived(recvToken)
			watcher.Release()
			watcher = nil
		}
		if recvHandler != nil {
			recvHandler.Release()
			recvHandler = nil
		}
		if publisher != nil {
			_ = publisher.Stop()
			publisher.Release()
			publisher = nil
		}
		if rfcomm != nil {
			rfcomm.Close()
			rfcomm = nil
		}
		lastPayload = nil
	}
	defer stopAll()

	startWatcher := func() error {
		w, err := advertisement.NewBluetoothLEAdvertisementWatcher()
		if err != nil {
			return err
		}
		_ = w.SetScanningMode(advertisement.BluetoothLEScanningModeActive)

		iid := ole.NewGUID(winrt.ParameterizedInstanceGUID(
			foundation.GUIDTypedEventHandler,
			advertisement.SignatureBluetoothLEAdvertisementWatcher,
			advertisement.SignatureBluetoothLEAdvertisementReceivedEventArgs,
		))
		handler := foundation.NewTypedEventHandler(iid, func(_ *foundation.TypedEventHandler, _ unsafe.Pointer, argsPtr unsafe.Pointer) {
			if argsPtr == nil {
				return
			}
			args := (*advertisement.BluetoothLEAdvertisementReceivedEventArgs)(argsPtr)
			btAddrU64, err := args.GetBluetoothAddress()
			if err != nil || btAddrU64 == 0 {
				return
			}
			btAddr := FormatBTAddr(btAddrU64)
			rssi16, _ := args.GetRawSignalStrengthInDBm()
			rssi := int(rssi16)

			adv, err := args.GetAdvertisement()
			if err != nil || adv == nil {
				return
			}
			defer adv.Release()

			localName, _ := adv.GetLocalName()
			localName = strings.TrimSpace(localName)

			mfgVec, err := adv.GetManufacturerData()
			if err == nil && mfgVec != nil {
				size, _ := mfgVec.GetSize()
				for i := uint32(0); i < size; i++ {
					itemPtr, gerr := mfgVec.GetAt(i)
					if gerr != nil || itemPtr == nil {
						continue
					}
					mfg := (*advertisement.BluetoothLEManufacturerData)(itemPtr)
					compID, cerr := mfg.GetCompanyId()
					if cerr == nil && compID == CompanyID {
						buf, berr := mfg.GetData()
						if berr == nil && buf != nil {
							blen, _ := buf.GetLength()
							if blen > 0 && blen <= 64 {
								if reader, rerr := streams.DataReaderFromBuffer(buf); rerr == nil && reader != nil {
									rawBytes, rdErr := reader.ReadBytes(blen)
									reader.Release()
									if rdErr == nil {
										b.h.heard(btAddr, rssi, rawBytes, false)
									}
								}
							}
							buf.Release()
						}
					}
					mfg.Release()
				}
				mfgVec.Release()
			}

			b.h.other(btAddr, rssi, localName)
		})

		tok, err := w.AddReceived(handler)
		if err != nil {
			handler.Release()
			w.Release()
			return err
		}
		if err := w.Start(); err != nil {
			_ = w.RemoveReceived(tok)
			handler.Release()
			w.Release()
			return err
		}
		watcher = w
		recvToken = tok
		recvHandler = handler
		return nil
	}

	syncPublisher := func(payload []byte) error {
		if len(payload) == 0 { // nothing to say: we are invisible
			if publisher != nil {
				_ = publisher.Stop()
				publisher.Release()
				publisher, lastPayload = nil, nil
			}
			return nil
		}
		if publisher != nil && bytes.Equal(payload, lastPayload) {
			return nil
		}
		if publisher != nil {
			_ = publisher.Stop()
			publisher.Release()
			publisher = nil
		}
		pub, err := advertisement.NewBluetoothLEAdvertisementPublisher()
		if err != nil {
			return err
		}
		adv, err := pub.GetAdvertisement()
		if err != nil || adv == nil {
			pub.Release()
			return fmt.Errorf("BLE advertisement init failed: %w", err)
		}
		defer adv.Release()

		writer, err := streams.NewDataWriter()
		if err != nil {
			pub.Release()
			return err
		}
		if err := writer.WriteBytes(uint32(len(payload)), payload); err != nil {
			_ = writer.Close()
			writer.Release()
			pub.Release()
			return err
		}
		buf, err := writer.DetachBuffer()
		_ = writer.Close()
		writer.Release()
		if err != nil || buf == nil {
			pub.Release()
			return fmt.Errorf("BLE buffer detach failed: %w", err)
		}
		defer buf.Release()

		mfg, err := advertisement.BluetoothLEManufacturerDataCreate(CompanyID, buf)
		if err != nil || mfg == nil {
			pub.Release()
			return fmt.Errorf("BLE manufacturer data failed: %w", err)
		}
		defer mfg.Release()

		mfgVec, err := adv.GetManufacturerData()
		if err != nil || mfgVec == nil {
			pub.Release()
			return fmt.Errorf("BLE manufacturer vector failed: %w", err)
		}
		appendErr := mfgVec.Append(unsafe.Pointer(mfg))
		mfgVec.Release()
		if appendErr != nil {
			pub.Release()
			return appendErr
		}

		if err := pub.Start(); err != nil {
			pub.Release()
			return err
		}
		publisher = pub
		lastPayload = append([]byte(nil), payload...)
		return nil
	}

	syncState := func() {
		radio := probeBluetoothRadio()
		enabled := b.isEnabled()
		var errMsg string

		if !enabled || !radio.RadioOn {
			stopAll()
			b.h.state(btState{hardware: radio.HardwareFound, on: radio.RadioOn, addr: radio.RadioAddr})
			return
		}
		if rfcomm == nil {
			if ln, err := startRFCOMMListener(b.h.conn); err == nil {
				rfcomm = ln
			} else {
				errMsg = err.Error()
			}
		}
		if watcher == nil {
			if err := startWatcher(); err != nil {
				errMsg = err.Error()
			}
		}
		var payload []byte
		if rfcomm.Channel() > 0 {
			if all := b.h.payloads(rfcomm.Channel(), false, radio.RadioAddr); len(all) > 0 {
				payload = all[0]
			}
		}
		if err := syncPublisher(payload); err != nil && errMsg == "" {
			errMsg = err.Error()
		}
		b.h.state(btState{hardware: true, on: true, scanning: watcher != nil, announced: publisher != nil, channel: rfcomm.Channel(),
			addr: radio.RadioAddr, err: errMsg})
	}

	syncState()
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-b.pokes:
			syncState()
		case <-ticker.C:
			syncState()
		}
	}
}
