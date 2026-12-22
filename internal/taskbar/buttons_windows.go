package taskbar

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The buttons of the Windows 11 taskbar are no windows of their own; only UI
// Automation (the interface for screen readers) knows where they are.

var (
	clsidUIA = windows.GUID{Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201, Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidUIA   = windows.GUID{Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a, Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}

	ole32             = windows.NewLazySystemDLL("ole32.dll")
	pCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	pCoCreateInstance = ole32.NewProc("CoCreateInstance")
)

type comObject struct{ vtbl *[64]uintptr }

func (o *comObject) call(slot int, args ...uintptr) bool {
	r, _, _ := syscall.SyscallN(o.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return int32(r) >= 0
}

func (o *comObject) release() {
	if o != nil {
		o.call(2)
	}
}

// watchObstacles keeps the list of occupied places on the taskbar up to date.
func watchObstacles() {
	runtime.LockOSThread()
	pCoInitializeEx.Call(0, 0) // multithreaded
	if p := user32.NewProc("SetThreadDpiAwarenessContext"); p.Find() == nil {
		p.Call(^uintptr(3))
	}
	var uia *comObject
	pCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidUIA)), 0, 1, uintptr(unsafe.Pointer(&iidUIA)), uintptr(unsafe.Pointer(&uia)))
	if uia == nil {
		return // without it the display could cover buttons, so it stays hidden
	}
	for {
		mu.Lock()
		on := enabled
		mu.Unlock()
		if on {
			if s, ok := buttons(uia); ok {
				mu.Lock()
				taken, takenKnown = s, true
				mu.Unlock()
				post(wmObstacles)
			}
		}
		select {
		case <-kick:
			time.Sleep(300 * time.Millisecond) // let the taskbar finish its animation
		case <-time.After(5 * time.Second):
		}
	}
}

func buttons(uia *comObject) ([]span, bool) {
	bar := taskbar()
	if bar == 0 {
		return nil, false
	}
	var root, cond, list *comObject
	defer func() { list.release(); cond.release(); root.release() }()
	if !uia.call(6, bar, uintptr(unsafe.Pointer(&root))) || root == nil { // ElementFromHandle
		return nil, false
	}
	if !uia.call(21, uintptr(unsafe.Pointer(&cond))) || cond == nil { // CreateTrueCondition
		return nil, false
	}
	if !root.call(6, 4, uintptr(unsafe.Pointer(cond)), uintptr(unsafe.Pointer(&list))) || list == nil { // FindAll(Descendants)
		return nil, false
	}
	var n int32
	list.call(3, uintptr(unsafe.Pointer(&n)))
	var out []span
	for i := int32(0); i < n; i++ {
		var e *comObject
		if !list.call(4, uintptr(i), uintptr(unsafe.Pointer(&e))) || e == nil {
			continue
		}
		var typ int32
		var r rect
		if e.call(21, uintptr(unsafe.Pointer(&typ))) && typ == 50000 && e.call(43, uintptr(unsafe.Pointer(&r))) && r.Right > r.Left { // buttons only
			out = append(out, span{r.Left, r.Right})
		}
		e.release()
	}
	return out, len(out) > 0 // the start button is always there
}
