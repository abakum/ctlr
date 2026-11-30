package main

import (
	"testing"

	"github.com/grafov/evdev"
)

func TestLinuxCtrlTapWithPointerEvents(t *testing.T) {
	const left, right = 29, 97
	for _, tc := range []struct {
		name   string
		middle evdev.InputEvent
		cancel bool
	}{
		{"physical press", evdev.InputEvent{Type: evdev.EV_KEY, Code: evdev.BTN_LEFT, Value: 1}, true},
		{"X11 side button press", xrecordInputEvent(4, 8), true},
		{"release", evdev.InputEvent{Type: evdev.EV_KEY, Code: evdev.BTN_RIGHT}, true},
		{"X11 release", xrecordInputEvent(5, 1), true},
		{"movement", evdev.InputEvent{Type: evdev.EV_REL, Code: evdev.REL_X, Value: 1}, false},
		{"wheel", evdev.InputEvent{Type: evdev.EV_REL, Code: evdev.REL_WHEEL, Value: 1}, true},
		{"horizontal high-resolution wheel", evdev.InputEvent{Type: evdev.EV_REL, Code: 0x0c, Value: -15}, true},
		{"X11 wheel", xrecordInputEvent(4, 7), true},
		{"X11 synthetic wheel release", xrecordInputEvent(5, 7), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for position, ctrl := range []uint16{left, right} {
				pending, _ := trackCtrlTap(0, evdev.InputEvent{Type: evdev.EV_KEY, Code: ctrl, Value: 1}, left, right)
				pending, completed := trackCtrlTap(pending, tc.middle, left, right)
				if completed != 0 {
					t.Fatalf("pointer event completed a tap: %d", completed)
				}
				_, got := trackCtrlTap(pending, evdev.InputEvent{Type: evdev.EV_KEY, Code: ctrl}, left, right)
				want := position + 1
				if tc.cancel {
					want = 0
				}
				if got != want {
					t.Errorf("Ctrl code %d: completed tap %d, want %d", ctrl, got, want)
				}
			}
		})
	}
}
