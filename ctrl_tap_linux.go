package main

import (
	"encoding/binary"
	"fmt"
	"time"

	"github.com/grafov/evdev"
)

type linuxTapTracker struct {
	devices      map[*evdev.InputDevice]map[uint16]bool // nil value means unknown state
	candidate    *evdev.InputDevice
	code         uint16
	position     int
	soundLatched bool
}

const toggleLinuxSound = -1

func (t *linuxTapTracker) modifiersClear() bool {
	for _, state := range t.devices {
		if state == nil || len(state) != 0 {
			return false
		}
	}
	return true
}

func (t *linuxTapTracker) resetDevice(device *evdev.InputDevice, held map[uint16]bool) {
	t.position = 0
	if t.devices == nil {
		t.devices = make(map[*evdev.InputDevice]map[uint16]bool)
	}
	t.devices[device] = held
	if t.modifiersClear() {
		t.soundLatched = false
	}
}

func (t *linuxTapTracker) event(device *evdev.InputDevice, ev evdev.InputEvent, modifier bool, position int) int {
	if cancelsCtrlTap(ev) {
		t.position = 0
		return 0
	}
	if ev.Type != evdev.EV_KEY || isPointerButton(ev.Code) {
		return 0
	}
	held := t.devices[device]
	switch ev.Value {
	case 1:
		if modifier && held[ev.Code] { // Duplicate down, including X11 repeat.
			return 0
		}
		toggle := !t.soundLatched && position != 0 && modifier && held != nil &&
			t.position != 0 && position != t.position && t.devices[t.candidate][t.code]
		t.position = 0
		if position != 0 && modifier && held != nil {
			if t.modifiersClear() {
				t.candidate, t.code, t.position = device, ev.Code, position
			}
		}
		if modifier && held != nil {
			held[ev.Code] = true
		}
		if toggle {
			t.soundLatched = true
			return toggleLinuxSound
		}
	case 0:
		wasHeld := held[ev.Code]
		delete(held, ev.Code)
		if t.soundLatched && t.modifiersClear() {
			t.soundLatched = false
		}
		if wasHeld && t.position != 0 && t.candidate == device && t.code == ev.Code {
			completed := t.position
			t.position = 0
			return completed
		}
	}
	return 0
}

func evdevModifier(code, left, right uint16) bool {
	switch code {
	case left, right, evdev.KEY_LEFTCTRL, evdev.KEY_RIGHTCTRL,
		evdev.KEY_LEFTSHIFT, evdev.KEY_RIGHTSHIFT, evdev.KEY_LEFTALT, evdev.KEY_RIGHTALT,
		evdev.KEY_LEFTMETA, evdev.KEY_RIGHTMETA, evdev.KEY_FN:
		return true
	}
	return false
}

func linuxTapPosition(code, left, right uint16) int {
	switch code {
	case left:
		return 1
	case right:
		return 2
	}
	return 0
}

type xrecordKey struct {
	position int
	modifier bool
	lock     bool
}

type xrecordKeymap [256]xrecordKey

func decodeXRecordKeymap(first uint8, keys, modifiers int, payload []byte) (xrecordKeymap, error) {
	var mapping xrecordKeymap
	badMap := fmt.Errorf("invalid XKB symbol/modifier map")
	if int(first)+keys > len(mapping) || keys == 0 {
		return mapping, badMap
	}
	for code := int(first); code < int(first)+keys; code++ {
		if len(payload) < 8 {
			return mapping, badMap
		}
		count := int(binary.NativeEndian.Uint16(payload[6:]))
		payload = payload[8:]
		if count*4 > len(payload) {
			return mapping, badMap
		}
		for i := 0; i < count; i++ {
			sym := binary.NativeEndian.Uint32(payload[i*4:])
			switch sym {
			case 0xffe3, 0xffe4: // Control_L/R
				mapping[code].position = int(sym - 0xffe2)
				mapping[code].modifier = true
			case 0xffe1, 0xffe2, 0xffe7, 0xffe8, 0xffe9, 0xffea, 0xffeb, 0xffec, 0xffed, 0xffee,
				0xff7e, 0xfe03, 0xfe04, 0xfe05, 0xfe11, 0xfe12, 0xfe13: // Shift, Meta, Alt, Super, Hyper, Mode_switch, ISO levels 3/5
				mapping[code].modifier = true
			case 0xffe5, 0xffe6, 0xff7f, 0xff14: // Caps, Shift, Num, Scroll Lock
				mapping[code].lock = true
			}
		}
		payload = payload[count*4:]
	}
	if modifiers*2 > len(payload) {
		return mapping, badMap
	}
	for i := 0; i < modifiers*2; i += 2 {
		key := &mapping[payload[i]]
		if payload[i+1] != 0 && !key.lock {
			key.modifier = true
		}
	}
	return mapping, nil
}

type xrecordTapTracker struct {
	tracker        linuxTapTracker
	keymap         xrecordKeymap
	pendingRelease bool
	releaseAt      time.Time
	releaseTime    uint32
	releaseCode    uint16
}

func (x *xrecordTapTracker) reset(keymap xrecordKeymap, down [32]byte) {
	*x = xrecordTapTracker{keymap: keymap}
	held := make(map[uint16]bool)
	for code, key := range keymap {
		if key.modifier && down[code/8]&(1<<uint(code%8)) != 0 {
			held[uint16(code)] = true
		}
	}
	x.tracker.resetDevice(nil, held)
}

func (x *xrecordTapTracker) cancel() {
	x.tracker.position = 0
}

func (x *xrecordTapTracker) flushRelease() int {
	if !x.pendingRelease {
		return 0
	}
	x.pendingRelease = false
	return x.tracker.event(nil, evdev.InputEvent{Type: evdev.EV_KEY, Code: x.releaseCode}, true, 0)
}

func (x *xrecordTapTracker) event(typ, detail int, timestamp uint32, synthetic bool) (released, pressed int) {
	const keyPress, keyRelease = 2, 3
	if x.pendingRelease && typ == keyPress && uint16(detail) == x.releaseCode && timestamp == x.releaseTime {
		x.pendingRelease = false
		// Legacy autorepeat is a release/press pair with identical time.
		return 0, 0
	}
	released = x.flushRelease()
	if typ == keyPress || typ == keyRelease {
		key := x.keymap[detail]
		if typ == keyPress {
			if synthetic {
				key.position = 0
			}
			pressed = x.tracker.event(nil, evdev.InputEvent{Type: evdev.EV_KEY, Code: uint16(detail), Value: 1}, key.modifier, key.position)
		} else if key.modifier {
			x.pendingRelease, x.releaseAt, x.releaseTime, x.releaseCode = true, time.Now().Add(10*time.Millisecond), timestamp, uint16(detail)
		}
	} else {
		x.tracker.event(nil, xrecordPointerEvent(typ, detail), false, 0)
	}
	return released, pressed
}

func xrecordPointerEvent(typ, detail int) evdev.InputEvent {
	if typ != 4 && typ != 5 || detail == 0 {
		return evdev.InputEvent{}
	}
	var value int32
	if typ == 4 {
		value = 1
	}
	if detail < 4 || detail > 7 {
		return evdev.InputEvent{Type: evdev.EV_KEY, Code: evdev.BTN_MOUSE, Value: value}
	}
	code := uint16(evdev.REL_WHEEL)
	if detail >= 6 {
		code = evdev.REL_HWHEEL
	}
	return evdev.InputEvent{Type: evdev.EV_REL, Code: code, Value: value}
}
