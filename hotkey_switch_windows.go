package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32              = windows.NewLazySystemDLL("user32.dll")
	immGetHotkey        = windows.NewLazySystemDLL("imm32.dll").NewProc("ImmGetHotKey")
	getForegroundWindow = user32.NewProc("GetForegroundWindow")
	getClassName        = user32.NewProc("GetClassNameW")
	getThreadProcess    = user32.NewProc("GetWindowThreadProcessId")
	getAncestor         = user32.NewProc("GetAncestor")
	getWindow           = user32.NewProc("GetWindow")
	setForeground       = user32.NewProc("SetForegroundWindow")
	getAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	getLayoutList       = user32.NewProc("GetKeyboardLayoutList")
	getThreadLayout     = user32.NewProc("GetKeyboardLayout")
	sendInput           = user32.NewProc("SendInput")
	mapVirtualKey       = user32.NewProc("MapVirtualKeyW")
)

func ReadHotkey(slot uint32) (Hotkey, bool) {
	h := Hotkey{Slot: slot}
	if immGetHotkey.Find() != nil {
		return h, false
	}
	ok, _, _ := immGetHotkey.Call(uintptr(slot), uintptr(unsafe.Pointer(&h.Modifiers)), uintptr(unsafe.Pointer(&h.VK)), uintptr(unsafe.Pointer(&h.HKL)))
	return h, ok != 0
}

func LoadedLayoutList() ([]uintptr, error) {
	n, _, _ := getLayoutList.Call(0, 0)
	if n == 0 || n > 65536 {
		return nil, errors.New("cannot enumerate loaded keyboard layouts")
	}
	// The extra element detects growth between the size and fill calls.
	layouts := make([]uintptr, int(n)+1)
	if count, _, _ := getLayoutList.Call(uintptr(len(layouts)), uintptr(unsafe.Pointer(&layouts[0]))); count != n {
		return nil, errors.New("loaded keyboard layouts changed during enumeration")
	}
	return layouts[:n], nil
}

// ProfileValidator compares the full profile against the already resolved startup
// TIPs without activating layouts. The switcher checks the exact loaded HKL set separately.
func ProfileValidator(startup [2]string) func([2]uintptr) error {
	return func([2]uintptr) error {
		if err := CheckInteractiveUser(); err != nil {
			return err
		}
		_, tips, err := ProfileLayouts(0)
		if err != nil {
			return err
		}
		if len(tips) != len(startup) {
			return fmt.Errorf("the current profile has %d input methods, not two", len(tips))
		}
		if tips[0] != startup[0] || tips[1] != startup[1] {
			return errors.New("the ordered current profile does not match the startup pair")
		}
		return nil
	}
}

// keyboardInput uses the alignment and size of the Win32 INPUT union on both architectures.
type keyboardInput struct {
	Type uint32
	Key  struct {
		VK        uint16
		ScanCode  uint16
		Flags     uint32
		_         uint32 // time
		ExtraInfo uintptr
	}
	_ [8]byte // MOUSEINPUT makes the union larger than KEYBDINPUT.
}

// CaptureForeground records the tap target before the foreground can return
// from a taskbar tooltip to its owner.
func CaptureForeground() Foreground {
	return captureForeground(foregroundWindow(), windowClass, rootOwner, threadProcess)
}

func foregroundWindow() uintptr {
	hwnd, _, _ := getForegroundWindow.Call()
	return hwnd
}

func windowClass(hwnd uintptr) string {
	var buf [256]uint16
	n, _, _ := getClassName.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(len(buf)) {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func threadProcess(hwnd uintptr) (uint32, uint32) {
	if hwnd == 0 {
		return 0, 0
	}
	var pid uint32
	tid, _, _ := getThreadProcess.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return uint32(tid), pid
}

func isRDPClient(hwnd uintptr) bool {
	_, pid := threadProcess(hwnd)
	if pid == 0 {
		return false
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	var path [windows.MAX_PATH]uint16
	size := uint32(len(path))
	return windows.QueryFullProcessImageName(process, 0, &path[0], &size) == nil &&
		strings.EqualFold(filepath.Base(windows.UTF16ToString(path[:size])), "mstsc.exe")
}

func rootOwner(hwnd uintptr) uintptr {
	const gaRootOwner = 3
	owner, _, _ := getAncestor.Call(hwnd, gaRootOwner)
	return owner
}

func NewSwitcher(pair [2]uintptr, inputTag uintptr, profile func([2]uintptr) error, logf func(string, ...any)) *Switcher {
	return newSwitcher(pair, profile, logf, switchOps{
		readHotkey:    ReadHotkey,
		foreground:    foregroundWindow,
		class:         windowClass,
		threadProcess: threadProcess,
		previous: func(hwnd uintptr) uintptr {
			const gwHwndPrev = 3
			prev, _, _ := getWindow.Call(hwnd, gwHwndPrev)
			return prev
		},
		activate: func(hwnd uintptr) bool {
			ok, _, _ := setForeground.Call(hwnd)
			return ok != 0
		},
		held: func(vk uint16) bool {
			state, _, _ := getAsyncKeyState.Call(uintptr(vk))
			return state&0x8000 != 0
		},
		layouts: LoadedLayoutList,
		threadLayout: func(tid uint32) uintptr {
			hkl, _, _ := getThreadLayout.Call(uintptr(tid))
			return hkl
		},
		isRDPClient: isRDPClient,
		send: func(events []keyEvent) (int, error) {
			var storage [6]keyboardInput
			input := storage[:len(events)]
			scanChord := len(events) == 4 &&
				(events[0].vk == vkLeftCtrl || events[0].vk == vkRightCtrl) &&
				(events[1].vk == '1' || events[1].vk == '2')
			for i, e := range events {
				input[i].Type = 1 // INPUT_KEYBOARD
				input[i].Key.VK = e.vk
				input[i].Key.Flags = e.flags
				input[i].Key.ExtraInfo = inputTag
				if scanChord {
					const mapVKToScanEx = 4
					const keyScanCode = 0x0008
					scan, _, _ := mapVirtualKey.Call(uintptr(e.vk), mapVKToScanEx)
					if scan == 0 {
						return 0, fmt.Errorf("no scan code for virtual key 0x%02X", e.vk)
					}
					input[i].Key.VK = 0
					input[i].Key.ScanCode = uint16(scan & 0xFF)
					input[i].Key.Flags |= keyScanCode
				}
			}
			send := func(batch []keyboardInput) (int, error) {
				sent, _, err := sendInput.Call(uintptr(len(batch)), uintptr(unsafe.Pointer(&batch[0])), unsafe.Sizeof(batch[0]))
				if int(sent) == len(batch) {
					return int(sent), nil
				}
				return int(sent), err
			}
			if !scanChord {
				return send(input)
			}
			window := foregroundWindow()
			if n, err := send(input[:1]); n != 1 {
				return n, err
			}
			time.Sleep(30 * time.Millisecond)
			if foregroundWindow() != window {
				n, releaseErr := send(input[3:])
				return 1 + n, errors.Join(errors.New("foreground changed before sending digit"), releaseErr)
			}
			n, err := send(input[1:3])
			time.Sleep(30 * time.Millisecond)
			if n == 1 {
				// Release the digit as well if only its key-down was inserted.
				released, releaseErr := send(input[2:])
				return 2 + released, errors.Join(err, releaseErr)
			}
			released, releaseErr := send(input[3:])
			return 1 + n + released, errors.Join(err, releaseErr)
		},
		now:   time.Now,
		sleep: time.Sleep,
	})
}
