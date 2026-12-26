//go:build windows

package winutil

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW         = user32.NewProc("RegisterClassExW")
	procCreateWindowExW          = user32.NewProc("CreateWindowExW")
	procDefWindowProcW           = user32.NewProc("DefWindowProcW")
	procDestroyWindow            = user32.NewProc("DestroyWindow")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procSendMessageW             = user32.NewProc("SendMessageW")
	procPostQuitMessage          = user32.NewProc("PostQuitMessage")
	procGetMessageW              = user32.NewProc("GetMessageW")
	procTranslateMessage         = user32.NewProc("TranslateMessage")
	procDispatchMessageW         = user32.NewProc("DispatchMessageW")
	procLoadIconW                = user32.NewProc("LoadIconW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon              = user32.NewProc("DestroyIcon")
	procCreatePopupMenu          = user32.NewProc("CreatePopupMenu")
	procAppendMenuW              = user32.NewProc("AppendMenuW")
	procDestroyMenu              = user32.NewProc("DestroyMenu")
	procTrackPopupMenu           = user32.NewProc("TrackPopupMenu")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	procBringWindowToTop         = user32.NewProc("BringWindowToTop")
	procShowWindow               = user32.NewProc("ShowWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procGetCursorPos             = user32.NewProc("GetCursorPos")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetWindowLongPtrW        = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW        = user32.NewProc("SetWindowLongPtrW")
	procSetLayeredWindowAttrs    = user32.NewProc("SetLayeredWindowAttributes")
	procFlashWindowEx            = user32.NewProc("FlashWindowEx")
	procGetLastInputInfo         = user32.NewProc("GetLastInputInfo")
	procGetTickCount             = kernel32.NewProc("GetTickCount")
	procShellNotifyIconW         = shell32.NewProc("Shell_NotifyIconW")
	procExtractIconW             = shell32.NewProc("ExtractIconW")
	procGetModuleHandleW         = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmApp           = 0x8000
	wmTrayIcon      = wmApp + 1
	wmClose         = 0x0010
	wmDestroy       = 0x0002
	wmSetIcon       = 0x0080
	wmCommand       = 0x0111
	iconSmall       = 0
	iconBig         = 1
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmNull          = 0x0000

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifUser        = 0x00000004
	niifNoSound     = 0x00000010
	niifLargeIcon   = 0x00000020
	ninBalloonClick = 0x0405

	mfString     = 0x00000000
	mfSeparator  = 0x00000800
	tpmLeftAlign = 0x0000
	tpmBottom    = 0x0020
	tpmRightBtn  = 0x0002

	menuIDShow = 1001
	menuIDQuit = 1002

	gwlExStyle   = ^uintptr(19) // -20 (GWL_EXSTYLE)
	wsExLayered  = 0x00080000
	lwaAlpha     = 0x00000002
	flashwTray   = 0x00000002
	flashwNoFG   = 0x0000000C
	idiApp       = 32512
	swShow       = 5
	swRestore    = 9
	asfwAny      = uintptr(0xFFFFFFFF)
	trayClassStr = "VholtaTrayHiddenWindowClass"
)

type point struct {
	X int32
	Y int32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type notifyIconDataW struct {
	CbSize            uint32
	Hwnd              uintptr
	UID               uint32
	UFlags            uint32
	UCallbackMessage  uint32
	HIcon             uintptr
	SzTip             [128]uint16
	DwState           uint32
	DwStateMask       uint32
	SzInfo            [256]uint16
	UTimeoutOrVersion uint32
	SzInfoTitle       [64]uint16
	DwInfoFlags       uint32
	GuidItem          [16]byte
	HBalloonIcon      uintptr
}

type flashWInfo struct {
	CbSize    uint32
	Hwnd      uintptr
	DwFlags   uint32
	UCount    uint32
	DwTimeout uint32
}

// Tray manages a pure-Go Windows notification area icon for CR.
type Tray struct {
	mu          sync.Mutex
	hwnd        uintptr
	hIcon       uintptr
	customIcon  bool
	pendingIcon string
	started     bool
	onShow      func()
	onQuit      func()
	onNotice    func(tag string)
	noticeTag   string
	labels      [2]string
}

var (
	activeTrayMu  sync.Mutex
	activeTray    *Tray
	appIconMu     sync.Mutex
	curWinBigIcon uintptr
	curWinSmIcon  uintptr
	trayWndProc   = syscall.NewCallback(handleTrayWndProc)
)

func NewTray(onShow func(), onQuit func()) *Tray {
	return &Tray{
		onShow: onShow,
		onQuit: onQuit,
	}
}

func (t *Tray) Start(initialTooltip string) {
	t.mu.Lock()
	if t.started {
		t.mu.Unlock()
		return
	}
	t.started = true
	t.mu.Unlock()

	activeTrayMu.Lock()
	activeTray = t
	activeTrayMu.Unlock()

	go t.runLoop(initialTooltip)
}

func createHIconFromEmbedded(iconID string, desiredSize int) uintptr {
	frame := ExtractICOFrame(iconID, desiredSize)
	if len(frame) == 0 {
		return 0
	}
	h, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&frame[0])),
		uintptr(len(frame)),
		1,          // fIcon = TRUE
		0x00030000, // dwVer = Windows standard icon format (supports PNG frames)
		uintptr(desiredSize),
		uintptr(desiredSize),
		0,
	)
	return h
}

// SetIcon swaps the live Windows System Tray icon dynamically at runtime.
func (t *Tray) SetIcon(iconID string) {
	id := NormalizeIconID(iconID)
	t.mu.Lock()
	t.pendingIcon = id
	hwnd := t.hwnd
	oldIcon := t.hIcon
	wasCustom := t.customIcon
	t.mu.Unlock()

	if hwnd == 0 {
		return
	}
	newIcon := createHIconFromEmbedded(id, 32)
	if newIcon == 0 {
		return
	}

	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	nid.UFlags = nifIcon
	nid.HIcon = newIcon
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))

	t.mu.Lock()
	t.hIcon = newIcon
	t.customIcon = true
	t.mu.Unlock()

	if wasCustom && oldIcon != 0 && oldIcon != newIcon {
		_, _, _ = procDestroyIcon.Call(oldIcon)
	}
}

func (t *Tray) SetTooltip(tip string) {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	nid.UFlags = nifTip
	copyUTF16(nid.SzTip[:], tip)
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

// SetLabels translates the menu of the tray icon.
func (t *Tray) SetLabels(show, quit string) {
	t.mu.Lock()
	t.labels = [2]string{show, quit}
	t.mu.Unlock()
}

// OnNotice is called with the tag of the last notification when someone clicks it.
func (t *Tray) OnNotice(fn func(tag string)) {
	t.mu.Lock()
	t.onNotice = fn
	t.mu.Unlock()
}

// Notify shows a Windows notification. The app plays its own sounds.
func (t *Tray) Notify(title, text, tag string) {
	t.mu.Lock()
	hwnd, icon := t.hwnd, t.hIcon
	t.noticeTag = tag
	t.mu.Unlock()
	if hwnd == 0 || title == "" {
		return
	}
	if text == "" {
		text = " "
	}
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	nid.UFlags = nifInfo
	nid.DwInfoFlags = niifUser | niifNoSound | niifLargeIcon
	nid.HBalloonIcon = icon
	copyUTF16(nid.SzInfoTitle[:], title)
	copyUTF16(nid.SzInfo[:], text)
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

type lastInputInfo struct {
	CbSize uint32
	DwTime uint32
}

// IdleFor tells how long ago the keyboard or the mouse were last used, in any program.
func IdleFor() time.Duration {
	in := lastInputInfo{CbSize: uint32(unsafe.Sizeof(lastInputInfo{}))}
	if ok, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&in))); ok == 0 {
		return 0
	}
	now, _, _ := procGetTickCount.Call()
	return time.Duration(uint32(now)-in.DwTime) * time.Millisecond
}

func (t *Tray) Stop() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}

func (t *Tray) runLoop(initialTooltip string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString(trayClassStr)

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   trayWndProc,
		HInstance:     hInst,
		LpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(className)),
		0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}

	t.mu.Lock()
	pending := t.pendingIcon
	t.mu.Unlock()

	var hIcon uintptr
	if pending != "" {
		hIcon = createHIconFromEmbedded(pending, 32)
	}
	if hIcon == 0 {
		if exe, err := os.Executable(); err == nil {
			if exePtr, err := syscall.UTF16PtrFromString(exe); err == nil {
				extracted, _, _ := procExtractIconW.Call(hInst, uintptr(unsafe.Pointer(exePtr)), 0)
				if extracted > 1 {
					hIcon = extracted
				}
			}
		}
	}
	customIcon := hIcon != 0
	if hIcon == 0 {
		hIcon, _, _ = procLoadIconW.Call(0, idiApp)
	}

	t.mu.Lock()
	t.hwnd = hwnd
	t.hIcon = hIcon
	t.customIcon = customIcon
	t.mu.Unlock()

	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMessage = wmTrayIcon
	nid.HIcon = hIcon
	if initialTooltip == "" {
		initialTooltip = "Vholta — Chat Room"
	}
	copyUTF16(nid.SzTip[:], initialTooltip)
	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))

	var m winMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	var del notifyIconDataW
	del.CbSize = uint32(unsafe.Sizeof(del))
	del.Hwnd = hwnd
	del.UID = 1
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&del)))

	t.mu.Lock()
	finalIcon := t.hIcon
	finalCustom := t.customIcon
	t.hwnd = 0
	t.hIcon = 0
	t.customIcon = false
	t.mu.Unlock()

	if finalCustom && finalIcon != 0 {
		_, _, _ = procDestroyIcon.Call(finalIcon)
	}
}

func handleTrayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmTrayIcon:
		switch uint32(lParam & 0xFFFF) {
		case wmLButtonDblClk, wmLButtonUp:
			activeTrayMu.Lock()
			tr := activeTray
			activeTrayMu.Unlock()
			if tr != nil && tr.onShow != nil {
				go tr.onShow()
			}
		case wmRButtonUp:
			showTrayMenu(hwnd)
		case ninBalloonClick:
			activeTrayMu.Lock()
			tr := activeTray
			activeTrayMu.Unlock()
			if tr != nil {
				tr.mu.Lock()
				tag, fn := tr.noticeTag, tr.onNotice
				tr.mu.Unlock()
				if fn != nil {
					go fn(tag)
				}
			}
		}
		return 0

	case wmCommand:
		cmdID := uint32(wParam & 0xFFFF)
		activeTrayMu.Lock()
		tr := activeTray
		activeTrayMu.Unlock()
		if tr != nil {
			if cmdID == menuIDShow && tr.onShow != nil {
				go tr.onShow()
			} else if cmdID == menuIDQuit && tr.onQuit != nil {
				go tr.onQuit()
			}
		}
		return 0

	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}

func showTrayMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	show, quit := "Open Vholta", "Quit Vholta"
	activeTrayMu.Lock()
	if tr := activeTray; tr != nil {
		tr.mu.Lock()
		if tr.labels[0] != "" {
			show, quit = tr.labels[0], tr.labels[1]
		}
		tr.mu.Unlock()
	}
	activeTrayMu.Unlock()
	showStr, _ := syscall.UTF16PtrFromString(show)
	quitStr, _ := syscall.UTF16PtrFromString(quit)
	_, _, _ = procAppendMenuW.Call(menu, mfString, menuIDShow, uintptr(unsafe.Pointer(showStr)))
	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	_, _, _ = procAppendMenuW.Call(menu, mfString, menuIDQuit, uintptr(unsafe.Pointer(quitStr)))

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(menu, tpmLeftAlign|tpmBottom|tpmRightBtn, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	_, _, _ = procPostMessageW.Call(hwnd, wmNull, 0, 0)
}

func copyUTF16(dst []uint16, s string) {
	u := syscall.StringToUTF16(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

func findAppWindow() uintptr {
	myPID := uint32(os.Getpid())
	var found uintptr
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var pid uint32
		_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid != myPID {
			return 1
		}
		var buf [256]uint16
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 {
			return 1
		}
		title := syscall.UTF16ToString(buf[:n])
		if (strings.Contains(title, "Vholta") || strings.Contains(title, "CR")) && title != trayClassStr {
			found = hwnd
			return 0
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	return found
}

// SetWindowOpacity applies alpha transparency (0.45..1.0) to the main ACR window.
func SetWindowOpacity(opacity float64) {
	if opacity < 0.45 {
		opacity = 0.45
	}
	if opacity > 1.0 {
		opacity = 1.0
	}
	hwnd := findAppWindow()
	if hwnd == 0 {
		return
	}
	exStyle, _, _ := procGetWindowLongPtrW.Call(hwnd, gwlExStyle)
	if exStyle&wsExLayered == 0 {
		_, _, _ = procSetWindowLongPtrW.Call(hwnd, gwlExStyle, exStyle|wsExLayered)
	}
	alpha := byte(opacity * 255.0)
	_, _, _ = procSetLayeredWindowAttrs.Call(hwnd, 0, uintptr(alpha), lwaAlpha)
}

// FlashTaskbar gently highlights the ACR taskbar entry when unfocused.
func FlashTaskbar() {
	hwnd := findAppWindow()
	if hwnd == 0 {
		return
	}
	fw := flashWInfo{
		CbSize:  uint32(unsafe.Sizeof(flashWInfo{})),
		Hwnd:    hwnd,
		DwFlags: flashwTray | flashwNoFG,
		UCount:  3,
	}
	_, _, _ = procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fw)))
}

// BringAppWindowToFront restores and focuses the main CR window (including from system tray).
func BringAppWindowToFront() {
	hwnd := findAppWindow()
	if hwnd == 0 {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
	}
	_, _, _ = procBringWindowToTop.Call(hwnd)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

// SetAppIcon swaps the live Windows taskbar, Alt+Tab, and system tray icon at runtime.
func SetAppIcon(iconID string) {
	id := NormalizeIconID(iconID)

	activeTrayMu.Lock()
	tr := activeTray
	activeTrayMu.Unlock()
	if tr != nil {
		tr.SetIcon(id)
	}

	hwnd := findAppWindow()
	if hwnd == 0 {
		return
	}
	hBig := createHIconFromEmbedded(id, 48)
	hSmall := createHIconFromEmbedded(id, 16)
	if hBig == 0 && hSmall == 0 {
		return
	}

	appIconMu.Lock()
	oldBig := curWinBigIcon
	oldSm := curWinSmIcon
	if hBig != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconBig, hBig)
		curWinBigIcon = hBig
	}
	if hSmall != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, hSmall)
		curWinSmIcon = hSmall
	}
	appIconMu.Unlock()

	if oldBig != 0 && oldBig != hBig {
		_, _, _ = procDestroyIcon.Call(oldBig)
	}
	if oldSm != 0 && oldSm != hSmall {
		_, _, _ = procDestroyIcon.Call(oldSm)
	}
}

// HideProcessWindow prevents Windows from flashing a black console window for child processes like tor.exe.
func HideProcessWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
}
