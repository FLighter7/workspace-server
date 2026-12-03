//go:build windows

package folderpick

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The common item dialog (IFileOpenDialog), in its folder mode: the window
// Explorer's own programs choose a folder in.

var (
	ole32   = windows.NewLazySystemDLL("ole32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")
	user32  = windows.NewLazySystemDLL("user32.dll")

	procCoCreateInstance            = ole32.NewProc("CoCreateInstance")
	procSHCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
	procCreateWindowExW             = user32.NewProc("CreateWindowExW")
	procDestroyWindow               = user32.NewProc("DestroyWindow")
	procEnumThreadWindows           = user32.NewProc("EnumThreadWindows")
	procPostMessageW                = user32.NewProc("PostMessageW")
	procAttachThreadInput           = user32.NewProc("AttachThreadInput")
	procSetForegroundWindow         = user32.NewProc("SetForegroundWindow")
	procMonitorFromWindow           = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW             = user32.NewProc("GetMonitorInfoW")
	procSetWindowsHookExW           = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx         = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx              = user32.NewProc("CallNextHookEx")
	procGetWindowRect               = user32.NewProc("GetWindowRect")
	procSetWindowPos                = user32.NewProc("SetWindowPos")
)

var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xDC1C5A9C, Data2: 0xE88A, Data3: 0x4DDE, Data4: [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xD57C7288, Data2: 0xD4AD, Data3: 0x4768, Data4: [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidShellItem        = windows.GUID{Data1: 0x43826D1E, Data2: 0xE718, Data3: 0x42EE, Data4: [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
)

const (
	clsctxInprocServer = 0x1

	// FILEOPENDIALOGOPTIONS
	fosNoChangeDir     = 0x8
	fosPickFolders     = 0x20
	fosForceFileSystem = 0x40
	fosPathMustExist   = 0x800

	sigdnFileSysPath = 0x80058000

	// HRESULT_FROM_WIN32(ERROR_CANCELLED): the window was closed without a choice.
	hrCancelled = 0x800704C7

	wsPopup         = 0x80000000
	wsExTopmost     = 0x8
	wsExToolWindow  = 0x80
	wmClose         = 0x10
	monitorNearest  = 0x2
	dialogClassName = "#32770"

	whCallWndProcRet = 12
	wmShowWindow     = 0x18
	swpNoSize        = 0x1
	swpNoZOrder      = 0x4
	swpNoActivate    = 0x10
)

// The methods used, by their index in the objects' vtables: IUnknown, then
// IModalWindow's Show, then IFileDialog's, in their declaration order.
const (
	vtRelease        = 2
	vtShow           = 3
	vtSetOptions     = 9
	vtGetOptions     = 10
	vtSetFolder      = 12
	vtSetTitle       = 17
	vtGetResult      = 20
	vtGetDisplayName = 5 // IShellItem's
)

// closeWait bounds how long a cancelled Pick waits for its window to go.
const closeWait = 5 * time.Second

func available() bool { return true }

func pick(ctx context.Context, title, start string) (string, error) {
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 1)
	thread := make(chan uint32, 1)
	go func() {
		// The window lives on this thread, with COM initialised for it. The
		// thread is never unlocked: Go ends it with the goroutine rather than
		// reuse a thread a window and COM ran on.
		runtime.LockOSThread()
		path, err := show(title, start, thread)
		done <- result{path, err}
	}()

	var tid uint32
	select {
	case r := <-done:
		return r.path, r.err
	case tid = <-thread:
	}
	select {
	case r := <-done:
		return r.path, r.err
	case <-ctx.Done():
	}
	// Close the window as its Cancel would, until it is gone: the request
	// may come before the window exists.
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(closeWait)
	for {
		closeDialogs(tid)
		select {
		case <-done:
			return "", ctx.Err()
		case <-deadline:
			return "", ctx.Err()
		case <-tick.C:
		}
	}
}

// show runs the window on the calling thread, which must be locked, and
// sends the thread's id on thread just before the window opens.
func show(title, start string, thread chan<- uint32) (string, error) {
	switch err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err {
	case nil, syscall.Errno(windows.S_FALSE):
		defer windows.CoUninitialize()
	default:
		return "", fmt.Errorf("choose a folder: initialise COM: %w", err)
	}

	var dlg unsafe.Pointer
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidFileOpenDialog)), uintptr(unsafe.Pointer(&dlg)))
	if failed(hr) {
		return "", hresultError("create the window", hr)
	}
	defer release(dlg)

	var opts uint32
	if hr, _, _ := syscall.SyscallN(method(dlg, vtGetOptions), uintptr(dlg), uintptr(unsafe.Pointer(&opts))); failed(hr) {
		return "", hresultError("read the window's options", hr)
	}
	opts |= fosPickFolders | fosForceFileSystem | fosPathMustExist | fosNoChangeDir
	if hr, _, _ := syscall.SyscallN(method(dlg, vtSetOptions), uintptr(dlg), uintptr(opts)); failed(hr) {
		return "", hresultError("set the window's options", hr)
	}
	if t, err := windows.UTF16PtrFromString(strings.ReplaceAll(title, "\x00", "")); err == nil && title != "" {
		syscall.SyscallN(method(dlg, vtSetTitle), uintptr(dlg), uintptr(unsafe.Pointer(t)))
	}
	if start != "" {
		if p, err := windows.UTF16PtrFromString(start); err == nil {
			var item unsafe.Pointer
			hr, _, _ := procSHCreateItemFromParsingName.Call(
				uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item)))
			if !failed(hr) {
				// Not fatal: the window then opens where it last was.
				syscall.SyscallN(method(dlg, vtSetFolder), uintptr(dlg), uintptr(item))
				release(item)
			}
		}
	}

	area := workArea(windows.GetForegroundWindow())
	owner := newOwner(area)
	if owner != 0 {
		defer procDestroyWindow.Call(uintptr(owner))
	}
	tid := windows.GetCurrentThreadId()
	thread <- tid
	bringForward(owner)

	// The window opens where it was last time, or at its owner's corner;
	// the hook moves it to the middle of the screen.
	centreIn.Store(tid, area)
	defer centreIn.Delete(tid)
	if hook, _, _ := procSetWindowsHookExW.Call(whCallWndProcRet, centreHook(), 0, uintptr(tid)); hook != 0 {
		defer procUnhookWindowsHookEx.Call(hook)
	}

	hr, _, _ = syscall.SyscallN(method(dlg, vtShow), uintptr(dlg), uintptr(owner))
	if uint32(hr) == hrCancelled {
		return "", nil
	}
	if failed(hr) {
		return "", hresultError("show the window", hr)
	}

	var item unsafe.Pointer
	if hr, _, _ := syscall.SyscallN(method(dlg, vtGetResult), uintptr(dlg), uintptr(unsafe.Pointer(&item))); failed(hr) {
		return "", hresultError("read the folder chosen", hr)
	}
	defer release(item)
	var name *uint16
	if hr, _, _ := syscall.SyscallN(method(item, vtGetDisplayName), uintptr(item), sigdnFileSysPath, uintptr(unsafe.Pointer(&name))); failed(hr) {
		return "", hresultError("read the folder's path", hr)
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))
	return windows.UTF16PtrToString(name), nil
}

// newOwner creates the window's owner: an invisible, topmost window on the
// screen the browser is on, whose work area is area. A server started at
// login has no window of its own, and a window without an owner opens
// behind the browser; one owned by a topmost window stays above it.
func newOwner(area windows.Rect) windows.HWND {
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExTopmost|wsExToolWindow, uintptr(unsafe.Pointer(class)), 0, wsPopup,
		uintptr(area.Left), uintptr(area.Top), 0, 0, 0, 0, 0, 0)
	return windows.HWND(hwnd)
}

// centreIn holds, by thread id, the work area the thread's dialog window
// opens in the middle of.
var centreIn sync.Map

// centreHook is the WH_CALLWNDPROCRET hook that moves a dialog window to
// the middle of its thread's work area (centreIn) once it has handled
// WM_SHOWWINDOW: by then it has taken the place and size it keeps from last
// time, and it is not drawn yet. It is made once: Windows callbacks made
// with NewCallback are never freed.
var centreHook = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(code, wparam, lparam uintptr) uintptr {
		// lparam points to the message, in memory Windows owns.
		m := *(**cwpRetStruct)(unsafe.Pointer(&lparam))
		if int32(code) >= 0 && m.message == wmShowWindow && m.wParam != 0 && isDialog(m.hwnd) {
			if area, ok := centreIn.LoadAndDelete(windows.GetCurrentThreadId()); ok {
				centre(m.hwnd, area.(windows.Rect))
			}
		}
		next, _, _ := procCallNextHookEx.Call(0, code, wparam, lparam)
		return next
	})
})

// cwpRetStruct is Windows' CWPRETSTRUCT: a message a window has handled.
type cwpRetStruct struct {
	lResult, lParam, wParam uintptr
	message                 uint32
	hwnd                    windows.HWND
}

// centre moves hwnd to the middle of area, keeping its top left corner in it.
func centre(hwnd windows.HWND, area windows.Rect) {
	if area.Right <= area.Left {
		return
	}
	var r windows.Rect
	if ok, _, _ := procGetWindowRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&r))); ok == 0 {
		return
	}
	x := max(area.Left, area.Left+(area.Right-area.Left-(r.Right-r.Left))/2)
	y := max(area.Top, area.Top+(area.Bottom-area.Top-(r.Bottom-r.Top))/2)
	procSetWindowPos.Call(uintptr(hwnd), 0, uintptr(x), uintptr(y), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
}

func isDialog(hwnd windows.HWND) bool {
	var buf [64]uint16
	n, err := windows.GetClassName(hwnd, &buf[0], int32(len(buf)))
	return err == nil && windows.UTF16ToString(buf[:n]) == dialogClassName
}

// workArea returns the work area of the screen that hwnd is on, or of the
// primary screen; an empty one when Windows does not say.
func workArea(hwnd windows.HWND) windows.Rect {
	type monitorInfo struct {
		size    uint32
		monitor windows.Rect
		work    windows.Rect
		flags   uint32
	}
	mon, _, _ := procMonitorFromWindow.Call(uintptr(hwnd), monitorNearest)
	info := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, _ := procGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return windows.Rect{}
	}
	return info.work
}

// bringForward makes owner the foreground window, so that the window it
// owns opens active, taking the keys. Windows lets only the foreground
// thread do that, so this thread shares the browser's input state for the
// call.
func bringForward(owner windows.HWND) {
	if owner == 0 {
		return
	}
	me := windows.GetCurrentThreadId()
	fg, _ := windows.GetWindowThreadProcessId(windows.GetForegroundWindow(), nil)
	if fg != 0 && fg != me {
		if ok, _, _ := procAttachThreadInput.Call(uintptr(me), uintptr(fg), 1); ok != 0 {
			defer procAttachThreadInput.Call(uintptr(me), uintptr(fg), 0)
		}
	}
	procSetForegroundWindow.Call(uintptr(owner))
}

// closeDialogs asks every dialog window of thread tid to close, as its
// Cancel button would.
func closeDialogs(tid uint32) {
	procEnumThreadWindows.Call(uintptr(tid), closeDialog(), 0)
}

// closeDialog is the EnumThreadWindows callback of closeDialogs, made once:
// Windows callbacks made with NewCallback are never freed.
var closeDialog = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(hwnd windows.HWND, _ uintptr) uintptr {
		if isDialog(hwnd) {
			procPostMessageW.Call(uintptr(hwnd), wmClose, 0, 0)
		}
		return 1
	})
})

// method returns the address of the method at index i of the vtable of the
// COM object obj.
func method(obj unsafe.Pointer, i uintptr) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	return *(*uintptr)(unsafe.Add(vtbl, i*unsafe.Sizeof(uintptr(0))))
}

func release(obj unsafe.Pointer) {
	syscall.SyscallN(method(obj, vtRelease), uintptr(obj))
}

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func hresultError(what string, hr uintptr) error {
	return fmt.Errorf("choose a folder: %s: %w", what, syscall.Errno(uint32(hr)))
}
