//go:build darwin

package main

const (
	leftCtrlCode     uint32 = 59
	rightCtrlCode    uint32 = 62
	leftCommandCode  uint32 = 55
	rightCommandCode uint32 = 54
)

type darwinKeyEvent struct {
	keycode   uint32
	pressed   bool
	modifiers uint64 // Other non-lock modifiers held on key press.
	cancel    bool
}

type darwinTap struct {
	pending uint32
}

func (tap *darwinTap) handle(event darwinKeyEvent) uint32 {
	if event.cancel {
		tap.pending = 0
		return 0
	}
	if event.pressed {
		tap.pending = 0
		if event.modifiers == 0 {
			tap.pending = event.keycode
		}
		return 0
	}
	key := tap.pending
	tap.pending = 0
	if key == event.keycode {
		return key
	}
	return 0
}

func darwinKeyNames(keys [2]uint32) [2]string {
	names := [2]string{"Left Command", "Right Command"}
	if keys[0] == leftCtrlCode {
		names[0] = "Left Control"
	}
	if keys[1] == rightCtrlCode {
		names[1] = "Right Control"
	}
	return names
}
