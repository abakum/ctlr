//go:build windows

package main

import (
	"fmt"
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

	injected     = 0x10
	inputTag     = 0x43314332
	debounce     = 150 * time.Millisecond
	beepDuration = 100 * time.Millisecond
)

var (
	setWindowsHookEx    = user32.NewProc("SetWindowsHookExW")
	callNextHookEx      = user32.NewProc("CallNextHookEx")
	unhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	getMessage          = user32.NewProc("GetMessageW")
	beep                = windows.NewLazySystemDLL("kernel32.dll").NewProc("Beep")

	ctrlHeld       uint8
	standaloneCtrl uint32
	lastCtrl       uint32
	lastSwitch     time.Time
	requests       = make(chan switchRequest, 8)
	tones          = make(chan uintptr, 8)
	diagnostics    chan string
)

type hookEvent struct {
	VK        uint32
	ScanCode  uint32
	Flags     uint32
	_         uint32 // time
	ExtraInfo uintptr
}

// Win32 MSG storage for GetMessageW; only its return value is used.
type message struct {
	_ uintptr
	_ uint32
	_ [2]uintptr
	_ uint32
	_ [2]int32
	_ uint32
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
	if code == 0 && standaloneCtrl != 0 && mouseCancelsCtrlTap(wParam) {
		standaloneCtrl = 0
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

	var bit uint8
	switch event.VK {
	case vkLeftCtrl:
		bit = 1
	case vkRightCtrl:
		bit = 2
	}
	repeat := bit != 0 && ctrlHeld&bit != 0 && (wParam == wmKeyDown || wParam == wmSysKeyDown)
	if diagnostics != nil && !repeat && (bit != 0 || event.VK == vkControl) {
		traceHook(fmt.Sprintf("Ctrl hook: msg=0x%04X vk=0x%02X scan=0x%02X flags=0x%02X held=0x%X candidate=0x%02X.",
			wParam, event.VK, event.ScanCode, event.Flags, ctrlHeld, standaloneCtrl))
	}
	switch wParam {
	case wmKeyDown, wmSysKeyDown:
		if bit == 0 {
			if standaloneCtrl != 0 {
				traceHook("Skipped: another key down canceled the Ctrl tap.")
			}
			standaloneCtrl = 0
		} else if !repeat {
			standaloneCtrl = 0
			if ctrlHeld == 0 && wParam == wmKeyDown {
				standaloneCtrl = event.VK
			}
			ctrlHeld |= bit
		}
	case wmKeyUp, wmSysKeyUp:
		if bit == 0 {
			return result
		}
		ctrlHeld &^= bit
		standalone := standaloneCtrl == event.VK
		standaloneCtrl = 0
		if wParam == wmSysKeyUp {
			traceHook("Skipped: Ctrl was released as a system key (WM_SYSKEYUP).")
		} else if !standalone {
			traceHook("Skipped: Ctrl release was not recognized as a standalone tap.")
		}
		if standalone && wParam == wmKeyUp {
			if bit == 1 {
				traceHook("Recognized standalone left Ctrl tap.")
			} else {
				traceHook("Recognized standalone right Ctrl tap.")
			}
			now := time.Now()
			if lastCtrl == event.VK && now.Sub(lastSwitch) < debounce {
				traceHook("Skipped: repeated Ctrl tap within the debounce interval.")
				return result
			}
			foreground := CaptureForeground()
			index, freq := 0, uintptr(1046)
			if bit == 2 {
				index, freq = 1, 523
			}
			lastCtrl, lastSwitch = event.VK, now
			// Play complete tones in order without blocking input.
			select {
			case tones <- freq:
			default:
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
		}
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
	go func() {
		for freq := range tones {
			beep.Call(freq, uintptr(beepDuration.Milliseconds()))
		}
	}()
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
	}
}
