package main

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestSupportsSnippingHotkey(t *testing.T) {
	for _, tt := range []struct {
		name                string
		major, minor, build uint32
		want                bool
	}{
		{"Vista", 6, 0, 6002, false},
		{"Windows 7", 6, 1, 7600, true},
		{"Windows 8", 6, 2, 9200, true},
		{"Windows 8.1", 6, 3, 9600, true},
		{"Windows 10 1507", 10, 0, 10240, true},
		{"Before 1809", 10, 0, 17762, true},
		{"Windows 10 1809", 10, 0, 17763, false},
		{"Windows 11", 10, 0, 22000, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := supportsSnippingHotkey(tt.major, tt.minor, tt.build); got != tt.want {
				t.Errorf("supportsSnippingHotkey = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestAllowsSnippingHotkey(t *testing.T) {
	for _, tt := range []struct {
		name, value string
		kind        uint32
		err         error
		want        bool
	}{
		{"missing", "", 0, registry.ErrNotExist, true},
		{"empty", "", registry.SZ, nil, true},
		{"other letters", "AB", registry.SZ, nil, true},
		{"uppercase", "S", registry.SZ, nil, false},
		{"lowercase", "s", registry.SZ, nil, false},
		{"among other letters", "ASB", registry.SZ, nil, false},
		{"access denied", "", 0, windows.ERROR_ACCESS_DENIED, false},
		{"unexpected type", "", registry.DWORD, registry.ErrUnexpectedType, false},
		{"expandable string", "", registry.EXPAND_SZ, nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := allowsSnippingHotkey(tt.value, tt.kind, tt.err); got != tt.want {
				t.Errorf("allowsSnippingHotkey = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestTryRegisterSnippingHotkey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SnippingTool.exe")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, path       string
		canRegister      bool
		wantAttempt      bool
		wantRegistration bool
	}{
		{"ineligible", "", true, false, false},
		{"missing", filepath.Join(dir, "missing.exe"), true, false, false},
		{"directory", dir, true, false, false},
		{"busy", path, false, true, false},
		{"free", path, true, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			attempted := false
			got := tryRegisterSnippingHotkey(tt.path, nil, func() bool {
				if attempted {
					t.Fatal("registration attempted twice")
				}
				attempted = true
				return tt.canRegister
			})
			if got != tt.wantRegistration || attempted != tt.wantAttempt {
				t.Errorf("registered = %t, attempted = %t; want %t, %t", got, attempted, tt.wantRegistration, tt.wantAttempt)
			}
		})
	}
}

func TestQueueSnippingHotkey(t *testing.T) {
	hotkey := message{id: wmHotkey, wParam: snippingHotkeyID}
	queueSnippingHotkey(nil, hotkey) // Not registered; must not block.
	requests := make(chan struct{}, 1)
	for _, msg := range []message{
		{hwnd: 1, id: wmHotkey, wParam: snippingHotkeyID},
		{id: wmKeyDown, wParam: snippingHotkeyID},
		{id: wmHotkey, wParam: snippingHotkeyID + 1},
	} {
		queueSnippingHotkey(requests, msg)
		if len(requests) != 0 {
			t.Fatalf("unexpected request for %+v", msg)
		}
	}
	queueSnippingHotkey(requests, hotkey)
	if len(requests) != 1 {
		t.Fatal("matching hotkey did not queue a request")
	}
	queueSnippingHotkey(requests, hotkey) // A full queue must not block the hook thread.
}

func TestMessageLayout(t *testing.T) {
	var msg message
	ptrSize := unsafe.Sizeof(msg.hwnd)
	wantSize := uintptr(32)
	if ptrSize == 8 {
		wantSize = 48
	}
	if unsafe.Sizeof(msg) != wantSize || unsafe.Offsetof(msg.hwnd) != 0 ||
		unsafe.Offsetof(msg.id) != ptrSize || unsafe.Offsetof(msg.wParam) != 2*ptrSize {
		t.Errorf("MSG size = %d and offsets = %d/%d/%d; want %d and 0/%d/%d",
			unsafe.Sizeof(msg), unsafe.Offsetof(msg.hwnd), unsafe.Offsetof(msg.id), unsafe.Offsetof(msg.wParam),
			wantSize, ptrSize, 2*ptrSize)
	}
}
