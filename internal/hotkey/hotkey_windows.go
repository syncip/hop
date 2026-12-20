//go:build windows

package hotkey

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32                = syscall.NewLazyDLL("user32.dll")
	kernel32              = syscall.NewLazyDLL("kernel32.dll")
	procRegisterHotKey    = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey  = user32.NewProc("UnregisterHotKey")
	procGetMessageW       = user32.NewProc("GetMessageW")
	procPostThreadMessage = user32.NewProc("PostThreadMessageW")
	procSendInput         = user32.NewProc("SendInput")
	procGetAsyncKeyState  = user32.NewProc("GetAsyncKeyState")
	procClipSeq           = user32.NewProc("GetClipboardSequenceNumber")
	procGetThreadID       = kernel32.NewProc("GetCurrentThreadId")
)

const (
	wmHotkey    = 0x0312
	wmQuit      = 0x0012
	modNoRepeat = 0x4000
)

func Supported() bool { return true }

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
	private uint32
}

// Manager owns the registered shortcuts (they live on one OS thread).
type Manager struct {
	mu     sync.Mutex
	thread uintptr
	done   chan struct{}
}

// Start registers the bindings and returns one error per binding that could
// not be registered (usually: already used by another program).
func (m *Manager) Start(bindings []Binding) map[string]error {
	m.Stop()
	errs := map[string]error{}
	ready := make(chan struct{})
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)
		tid, _, _ := procGetThreadID.Call()
		m.mu.Lock()
		m.thread = tid
		m.mu.Unlock()
		active := map[uintptr]func(){}
		for i, b := range bindings {
			id := uintptr(i + 1)
			if r, _, err := procRegisterHotKey.Call(0, id, uintptr(b.Combo.Mods|modNoRepeat), uintptr(b.Combo.VK)); r == 0 {
				errs[b.Combo.Text] = fmt.Errorf("%s ist bereits von einem anderen Programm belegt (%v)", b.Combo.Text, err)
				continue
			}
			active[id] = b.Fn
		}
		close(ready)
		var m0 msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m0)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			if m0.message == wmHotkey {
				if fn := active[m0.wParam]; fn != nil {
					go fn()
				}
			}
		}
		for id := range active {
			procUnregisterHotKey.Call(0, id)
		}
	}()
	<-ready
	m.mu.Lock()
	m.done = done
	m.mu.Unlock()
	return errs
}

// Stop unregisters all shortcuts.
func (m *Manager) Stop() {
	m.mu.Lock()
	tid, done := m.thread, m.done
	m.thread, m.done = 0, nil
	m.mu.Unlock()
	if done == nil {
		return
	}
	procPostThreadMessage.Call(tid, wmQuit, 0, 0)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

// Check reports whether a shortcut is still free.
func Check(c Combo) error {
	var m Manager
	errs := m.Start([]Binding{{Combo: c, Fn: func() {}}})
	m.Stop()
	return errs[c.Text]
}

type keybdInput struct {
	vk, scan    uint16
	flags, time uint32
	extra       uintptr
}

type input struct {
	typ uint32
	_   uint32
	ki  keybdInput
	_   [8]byte
}

func keyDown(vk uint16) bool {
	r, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return r&0x8000 != 0
}

// CopySelection presses Ctrl+C in the focused program (after the user has let go
// of the shortcut's keys) and reports whether the clipboard changed.
func CopySelection() bool {
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) && (keyDown(0x10) || keyDown(0x11) || keyDown(0x12) || keyDown(0x5B) || keyDown(0x5C)) {
		time.Sleep(15 * time.Millisecond)
	}
	before, _, _ := procClipSeq.Call()
	const keyUp = 0x2
	seq := []input{
		{typ: 1, ki: keybdInput{vk: 0x11}},
		{typ: 1, ki: keybdInput{vk: 'C'}},
		{typ: 1, ki: keybdInput{vk: 'C', flags: keyUp}},
		{typ: 1, ki: keybdInput{vk: 0x11, flags: keyUp}},
	}
	procSendInput.Call(uintptr(len(seq)), uintptr(unsafe.Pointer(&seq[0])), unsafe.Sizeof(seq[0]))
	for i := 0; i < 25; i++ {
		time.Sleep(20 * time.Millisecond)
		if now, _, _ := procClipSeq.Call(); now != before {
			time.Sleep(30 * time.Millisecond) // let the app finish writing all formats
			return true
		}
	}
	return false
}

// Paste presses Ctrl+V in the focused program (after the user has let go of any
// modifier keys), like the Windows clipboard history does when an entry is chosen.
func Paste() {
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) && (keyDown(0x10) || keyDown(0x11) || keyDown(0x12) || keyDown(0x5B) || keyDown(0x5C)) {
		time.Sleep(15 * time.Millisecond)
	}
	const keyUp = 0x2
	seq := []input{
		{typ: 1, ki: keybdInput{vk: 0x11}},
		{typ: 1, ki: keybdInput{vk: 'V'}},
		{typ: 1, ki: keybdInput{vk: 'V', flags: keyUp}},
		{typ: 1, ki: keybdInput{vk: 0x11, flags: keyUp}},
	}
	procSendInput.Call(uintptr(len(seq)), uintptr(unsafe.Pointer(&seq[0])), unsafe.Sizeof(seq[0]))
}
