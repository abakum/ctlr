package main

import "testing"

func TestWindowsMouseCancelsCtrlTap(t *testing.T) {
	for _, msg := range []uintptr{0x0201, 0x0202, 0x0204, 0x0205, 0x0207, 0x0208, 0x020A, 0x020B, 0x020C, 0x020E} {
		if !mouseCancelsCtrlTap(msg) {
			t.Errorf("message %#x did not cancel the tap", msg)
		}
	}
	if mouseCancelsCtrlTap(0x0200) { // WM_MOUSEMOVE.
		t.Error("pointer movement canceled the tap")
	}
}
