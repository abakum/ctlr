//go:build darwin

package main

const (
	leftCtrlCode      uint32 = 59
	rightCtrlCode     uint32 = 62
	leftCommandCode   uint32 = 55
	rightCommandCode  uint32 = 54
	toggleDarwinSound uint32 = 0xffffffff
)

type darwinKeyEvent struct {
	keycode   uint32
	pressed   bool
	modifiers uint64 // Other non-lock modifiers held on key press.
	cancel    bool
	otherKey  uint32 // The sole other non-lock modifier, if known.
	physical  bool   // Quartz reports a HID source without a posting process.
}

type darwinTap struct {
	keys            [2]uint32 // Zero value preserves single-key capture for binding setup.
	pending         uint32
	pendingPhysical bool
	soundLatched    bool
	held            uint8
}

func (tap *darwinTap) handle(event darwinKeyEvent) uint32 {
	var bit uint8
	if event.keycode != 0 {
		for i, key := range tap.keys {
			if event.keycode == key {
				bit = 1 << i
			}
		}
	}
	previous := tap.held
	if event.pressed {
		tap.held |= bit
	} else {
		tap.held &^= bit
		if tap.held == 0 {
			tap.soundLatched = false
		}
	}
	if event.cancel {
		tap.pending = 0
		return 0
	}
	if event.pressed {
		toggle := !tap.soundLatched && bit != 0 && previous == (3^bit) && event.otherKey != 0 &&
			tap.pending == event.otherKey && tap.pendingPhysical && event.physical
		tap.pending = 0
		if toggle {
			tap.soundLatched = true
			return toggleDarwinSound
		}
		if event.modifiers == 0 && !tap.soundLatched {
			tap.pending = event.keycode
			tap.pendingPhysical = event.physical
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
