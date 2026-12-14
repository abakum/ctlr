//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105

	injected               = 0x10
	inputTag               = 0x43314332
	debounce               = 150 * time.Millisecond
	beepDuration           = 100 * time.Millisecond
	toggleCtrlSound uint32 = 0xffffffff
)

var (
	setWindowsHookEx    = user32.NewProc("SetWindowsHookExW")
	callNextHookEx      = user32.NewProc("CallNextHookEx")
	unhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	getMessage          = user32.NewProc("GetMessageW")
	beep                = windows.NewLazySystemDLL("kernel32.dll").NewProc("Beep")

	ctrlTaps    ctrlTapTracker
	lastCtrl    uint32
	lastSwitch  time.Time
	requests    = make(chan switchRequest, 8)
	sound       = &tapSound{queue: make(chan toneRequest, 8)}
	diagnostics chan string
)

type hookEvent struct {
	VK        uint32
	ScanCode  uint32
	Flags     uint32
	_         uint32 // time
	ExtraInfo uintptr
}

var tapModifiers = [...]uint32{vkLeftCtrl, vkRightCtrl, 0xA0, 0xA1, 0xA4, 0xA5, 0x5B, 0x5C} // Ctrl, Shift, Alt, Win.

type ctrlTapTracker struct {
	held              uint8
	candidate         uint32
	candidatePhysical bool
	soundLatched      bool
}

func newCtrlTapTracker(isDown func(uint32) bool) ctrlTapTracker {
	var tracker ctrlTapTracker
	for i, vk := range tapModifiers {
		if isDown(vk) {
			tracker.held |= 1 << i
		}
	}
	return tracker
}

func (t *ctrlTapTracker) key(msg uintptr, event hookEvent) uint32 {
	if event.Flags&injected != 0 && event.ExtraInfo == inputTag {
		return 0
	}
	var bit uint8
	for i, vk := range tapModifiers {
		if event.VK == vk {
			bit = 1 << i
			break
		}
	}
	switch msg {
	case wmKeyDown, wmSysKeyDown:
		if t.held&bit != 0 {
			return 0 // Modifier autorepeat is not a fresh press.
		}
		physical := event.Flags&injected == 0
		toggle := !t.soundLatched && physical && t.candidatePhysical && t.candidate != 0 &&
			msg == wmKeyDown && (bit == 1 && t.held == 2 || bit == 2 && t.held == 1)
		t.candidate = 0
		if t.held == 0 && msg == wmKeyDown && (bit == 1 || bit == 2) {
			t.candidate = event.VK
			t.candidatePhysical = physical
		}
		t.held |= bit
		if toggle {
			t.soundLatched = true
			return toggleCtrlSound
		}
	case wmKeyUp, wmSysKeyUp:
		t.held &^= bit
		if t.held&3 == 0 {
			t.soundLatched = false
		}
		if t.candidate == event.VK && t.candidate != 0 {
			t.candidate = 0
			if msg == wmKeyUp {
				return event.VK
			}
		}
	}
	return 0
}

func (t *ctrlTapTracker) mouse(msg uintptr) bool {
	if t.candidate == 0 || !mouseCancelsCtrlTap(msg) {
		return false
	}
	t.candidate = 0
	return true
}

// Win32 MSG storage for GetMessageW.
type message struct {
	hwnd   uintptr
	id     uint32
	wParam uintptr
	_      uintptr
	_      uint32
	_      [2]int32
	_      uint32
}

type switchRequest struct {
	foreground Foreground
	index      int
}

func traceHook(message string) {
	// Never write to the console or wait for the worker from the low-level hook.
	select {
	case diagnostics <- message:
	default:
	}
}

func mouseHook(code int32, wParam, lParam uintptr) uintptr {
	if code == 0 && ctrlTaps.mouse(wParam) {
		traceHook("Skipped: mouse button or scroll canceled the Ctrl tap.")
	}
	result, _, _ := callNextHookEx.Call(0, uintptr(code), wParam, lParam)
	return result
}

func mouseCancelsCtrlTap(msg uintptr) bool {
	switch msg {
	case 0x0201, 0x0202, 0x0204, 0x0205, 0x0207, 0x0208, 0x020B, 0x020C: // Button down/up.
		return true
	case 0x020A, 0x020E: // WM_MOUSEWHEEL, WM_MOUSEHWHEEL.
		return true
	default:
		return false
	}
}

func keyboardHook(code int32, wParam uintptr, lParam unsafe.Pointer) uintptr {
	result, _, _ := callNextHookEx.Call(0, uintptr(code), wParam, uintptr(lParam))
	if code != 0 {
		return result
	}
	event := (*hookEvent)(lParam)
	if event.Flags&injected != 0 && event.ExtraInfo == inputTag {
		return result
	}

	before := ctrlTaps
	tap := ctrlTaps.key(wParam, *event)
	if tap == toggleCtrlSound {
		sound.toggle()
		return result
	}
	isCtrl := event.VK == vkLeftCtrl || event.VK == vkRightCtrl
	if diagnostics != nil && (isCtrl && (before != ctrlTaps || wParam == wmKeyUp || wParam == wmSysKeyUp) || event.VK == vkControl) {
		traceHook(fmt.Sprintf("Ctrl hook: msg=0x%04X vk=0x%02X scan=0x%02X flags=0x%02X held=0x%X candidate=0x%02X.",
			wParam, event.VK, event.ScanCode, event.Flags, before.held, before.candidate))
	}
	if tap == 0 {
		switch {
		case isCtrl && wParam == wmSysKeyUp:
			traceHook("Skipped: Ctrl was released as a system key (WM_SYSKEYUP).")
		case isCtrl && wParam == wmKeyUp:
			traceHook("Skipped: Ctrl release was not recognized as a standalone tap.")
		case before.candidate != 0 && ctrlTaps.candidate == 0:
			traceHook("Skipped: another key down canceled the Ctrl tap.")
		}
		return result
	}
	index, freq := 0, uint(1046)
	if tap == vkLeftCtrl {
		traceHook("Recognized standalone left Ctrl tap.")
	} else {
		traceHook("Recognized standalone right Ctrl tap.")
		index, freq = 1, 523
	}
	now := time.Now()
	if lastCtrl == tap && now.Sub(lastSwitch) < debounce {
		traceHook("Skipped: repeated Ctrl tap within the debounce interval.")
		return result
	}
	foreground := CaptureForeground()
	lastCtrl, lastSwitch = tap, now
	// Play complete tones in order without blocking input.
	if !sound.enqueue(freq) {
		traceHook("Skipped sound: tap audio queue is full.")
	}
	if foreground.Window != 0 {
		select {
		case requests <- switchRequest{foreground: foreground, index: index}:
		default:
			traceHook("Skipped: switch request queue is full.")
		}
	} else {
		traceHook("Skipped: no foreground window at Ctrl release.")
	}
	return result
}

func runSwitcher(console bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, tips, err := ProfileLayouts(2)
	if err != nil {
		return err
	}
	layouts, err := LoadedLayouts(tips)
	if err != nil {
		return err
	}
	var logf func(string, ...any)
	if console {
		diagnostics = make(chan string, 16)
		logf = func(format string, args ...any) { fmt.Printf(format, args...) }
	}
	validateProfile := ProfileValidator([2]string{tips[0], tips[1]})
	switcher := NewSwitcher([2]uintptr{layouts[0], layouts[1]}, inputTag, validateProfile, logf)
	// Sample once before installing the hook; async state lags transitions in the callback.
	ctrlTaps = newCtrlTapTracker(func(vk uint32) bool {
		state, _, _ := getAsyncKeyState.Call(uintptr(vk))
		return state&0x8000 != 0
	})
	hook, _, err := setWindowsHookEx.Call(whKeyboardLL, windows.NewCallback(keyboardHook), 0, 0)
	if hook == 0 {
		return fmt.Errorf("SetWindowsHookEx WH_KEYBOARD_LL: %w", err)
	}
	defer unhookWindowsHookEx.Call(hook)
	mouse, _, err := setWindowsHookEx.Call(whMouseLL, windows.NewCallback(mouseHook), 0, 0)
	if mouse == 0 {
		return fmt.Errorf("SetWindowsHookEx WH_MOUSE_LL: %w", err)
	}
	defer unhookWindowsHookEx.Call(mouse)
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	defer stopWorkers()
	go sound.play(workerCtx, func(_ context.Context, freq uint) {
		beep.Call(uintptr(freq), uintptr(beepDuration.Milliseconds()))
	})
	go func() {
		for {
			select {
			case req := <-requests:
				switcher.Switch(req.index, req.foreground)
			case message := <-diagnostics:
				fmt.Println(message)
			}
		}
	}()

	if console {
		switcher.PrintBindings(logf)
		fmt.Println("Tap left Ctrl for the first profile layout or right Ctrl for the second.")
		fmt.Println("Running in console mode. Press Ctrl+C to exit.")
	} else {
		loge("Switcher ready (PID %d): %s (HKL 0x%X), %s (HKL 0x%X)", os.Getpid(), tips[0], layouts[0], tips[1], layouts[1])
	}
	var snips chan struct{}
	if path := snippingToolPath(logf); tryRegisterSnippingHotkey(path, logf, func() bool {
		// A null HWND delivers WM_HOTKEY to this locked OS thread.
		ok, _, err := registerHotKey.Call(0, snippingHotkeyID, modShift|modWin, 'S')
		if logf != nil {
			if ok != 0 {
				logf("Registered Win+Shift+S for Snipping Tool.\n")
			} else {
				logf("Cannot register Win+Shift+S for Snipping Tool: %v\n", err)
			}
		}
		return ok != 0
	}) {
		defer func() {
			ok, _, err := unregisterHotKey.Call(0, snippingHotkeyID)
			if logf != nil {
				if ok != 0 {
					logf("Unregistered Win+Shift+S for Snipping Tool.\n")
				} else {
					logf("Cannot unregister Win+Shift+S for Snipping Tool: %v\n", err)
				}
			}
		}()
		snips = make(chan struct{}, 1)
		go runSnippingTool(workerCtx, snips, path, logf)
	}
	var msg message
	for {
		ret, _, err := getMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		switch int32(ret) {
		case -1:
			return fmt.Errorf("GetMessage: %w", err)
		case 0:
			return nil
		}
		queueSnippingHotkey(snips, msg)
	}
}
