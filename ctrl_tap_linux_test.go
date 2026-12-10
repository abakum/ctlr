package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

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
		{"X11 side button press", xrecordPointerEvent(4, 8), true},
		{"release", evdev.InputEvent{Type: evdev.EV_KEY, Code: evdev.BTN_RIGHT}, true},
		{"X11 release", xrecordPointerEvent(5, 1), true},
		{"movement", evdev.InputEvent{Type: evdev.EV_REL, Code: evdev.REL_X, Value: 1}, false},
		{"wheel", evdev.InputEvent{Type: evdev.EV_REL, Code: evdev.REL_WHEEL, Value: 1}, true},
		{"horizontal high-resolution wheel", evdev.InputEvent{Type: evdev.EV_REL, Code: 0x0c, Value: -15}, true},
		{"X11 wheel", xrecordPointerEvent(4, 7), true},
		{"X11 synthetic wheel release", xrecordPointerEvent(5, 7), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for position, ctrl := range []uint16{left, right} {
				var tracker linuxTapTracker
				tracker.resetDevice(nil, map[uint16]bool{})
				tracker.event(nil, evdev.InputEvent{Type: evdev.EV_KEY, Code: ctrl, Value: 1}, true, position+1)
				completed := tracker.event(nil, tc.middle, false, 0)
				if completed != 0 {
					t.Fatalf("pointer event completed a tap: %d", completed)
				}
				got := tracker.event(nil, evdev.InputEvent{Type: evdev.EV_KEY, Code: ctrl}, true, position+1)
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

func TestLinuxModifierTapTransitions(t *testing.T) {
	const l, r, shift, alt, super, caps = evdev.KEY_LEFTCTRL, evdev.KEY_RIGHTCTRL, evdev.KEY_RIGHTSHIFT, evdev.KEY_RIGHTALT, evdev.KEY_LEFTMETA, evdev.KEY_CAPSLOCK
	a, b := &evdev.InputDevice{Name: "a"}, &evdev.InputDevice{Name: "b"}
	for _, tc := range []struct {
		name string
		keys []int // negative is up; offset 1000 identifies the second device
		want int
	}{
		{"Shift already down and released before Ctrl", []int{shift, l, -shift, -l}, 0},
		{"AltGr on second keyboard", []int{1000 + alt, r, -1000 - alt, -r}, 0},
		{"left right release left first", []int{l, r, -l, -r}, 0},
		{"left right release right first", []int{l, r, -r, -l}, 0},
		{"right left on separate devices", []int{r, 1000 + l, -r, -1000 - l}, 0},
		{"rearms only after both are released", []int{l, r, r, -r, r, -l, -r, r, l, -r, -l}, 0},
		{"canceled candidate cannot toggle", []int{l, shift, -shift, r, -r, -l}, 0},
		{"Super pressed during tap", []int{r, super, -super, -r}, 0},
		{"same Ctrl on second keyboard", []int{r, 1000 + r, -r, -1000 - r}, 0},
		{"release must match device", []int{l, -1000 - l, -l}, 1},
		{"duplicate press", []int{l, l, -l}, 1},
		{"lock active does not block", []int{caps, -caps, l, -l}, 1},
		{"held Caps Lock allows left Ctrl", []int{caps, l, -l}, 1},
		{"held Caps Lock allows right Ctrl", []int{caps, r, -r}, 2},
		{"Caps Lock released during tap", []int{caps, l, -caps, -l}, 1},
		{"lock press cancels", []int{l, caps, -caps, -l}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tracker linuxTapTracker
			tracker.resetDevice(a, map[uint16]bool{})
			tracker.resetDevice(b, map[uint16]bool{})
			step := func(k int) int {
				value, device := int32(1), a
				if k < 0 {
					value, k = 0, -k
				}
				if k >= 1000 {
					device, k = b, k-1000
				}
				code := uint16(k)
				return tracker.event(device, evdev.InputEvent{Type: evdev.EV_KEY, Code: code, Value: value}, evdevModifier(code, l, r), linuxTapPosition(code, l, r))
			}
			for i, key := range tc.keys {
				want := 0
				switch tc.name {
				case "left right release left first", "left right release right first", "right left on separate devices":
					if i == 1 {
						want = toggleLinuxSound
					}
				case "rearms only after both are released":
					if i == 1 || i == 8 {
						want = toggleLinuxSound
					}
				}
				if i == len(tc.keys)-1 {
					want = tc.want
				}
				if got := step(key); got != want {
					t.Fatalf("step %d: got %d, want %d", i, got, want)
				}
			}
			step(r)
			if got := step(-r); got != 2 {
				t.Fatalf("first clean tap: got %d", got)
			}
		})
	}
}

func TestLinuxModifierTapResync(t *testing.T) {
	const ctrl = evdev.KEY_LEFTCTRL
	var tracker linuxTapTracker
	device := &evdev.InputDevice{}
	step := func(value int32) int {
		return tracker.event(device, evdev.InputEvent{Type: evdev.EV_KEY, Code: ctrl, Value: value}, true, 1)
	}
	tracker.resetDevice(device, map[uint16]bool{})
	step(1)
	tracker.resetDevice(device, nil) // SYN_DROPPED
	step(0)
	step(1)
	if step(0) != 0 {
		t.Fatal("accepted tap with unknown state")
	}
	tracker.resetDevice(device, map[uint16]bool{ctrl: true}) // SYN_REPORT snapshot or source restart
	step(1)
	step(2)
	if step(0) != 0 {
		t.Fatal("accepted a repeat of the held key from the snapshot")
	}
	step(1)
	step(2)
	if step(0) != 1 {
		t.Fatal("clean tap after resync did not complete")
	}
}

func TestXRecordModifierMap(t *testing.T) {
	var payload []byte
	for _, sym := range []uint32{0xffe3, 0xffe4, 0xfe03, 0xff7f, 0x62} {
		payload = append(payload, 0, 0, 0, 0, 1, 1)
		payload = binary.NativeEndian.AppendUint16(payload, 1)
		payload = binary.NativeEndian.AppendUint32(payload, sym)
	}
	payload = append(payload, 43, 16, 44, 32)
	mapping, err := decodeXRecordKeymap(40, 5, 2, payload)
	if err != nil {
		t.Fatal(err)
	}
	if mapping[40].position != 1 || mapping[41].position != 2 || !mapping[42].modifier || mapping[43].modifier || !mapping[44].modifier {
		t.Fatalf("unexpected XKB map entries: %+v", mapping[40:45])
	}
}

func TestXRecordRepeatAndInjectedKeys(t *testing.T) {
	const ctrl = 37
	var mapping xrecordKeymap
	mapping[ctrl] = xrecordKey{position: 1, modifier: true}
	var x xrecordTapTracker
	x.reset(mapping, [32]byte{})
	x.event(2, ctrl, 1, false)
	x.event(3, ctrl, 10, false)
	if released, pressed := x.event(2, ctrl, 10, false); released != 0 || pressed != 0 || x.flushRelease() != 0 {
		t.Fatal("legacy repeat completed a tap")
	}
	x.event(3, ctrl, 20, false)
	if got := x.flushRelease(); got != 1 {
		t.Fatalf("real release completed %d", got)
	}
	for _, includeDigit := range []bool{false, true} {
		x.cancel()
		x.event(2, ctrl, 30, true)
		if includeDigit {
			x.event(2, 10, 31, true)
			x.event(3, 10, 32, true)
		}
		x.event(3, ctrl, 33, true)
		x.cancel()
		if got := x.flushRelease(); got != 0 {
			t.Fatalf("synthetic sequence triggered tap: digit=%t, got %d", includeDigit, got)
		}
	}
}

func TestXRecordSoundGesture(t *testing.T) {
	const left, right = 37, 105
	var mapping xrecordKeymap
	mapping[left] = xrecordKey{position: 1, modifier: true}
	mapping[right] = xrecordKey{position: 2, modifier: true}
	var x xrecordTapTracker
	ts := uint32(0)
	step := func(typ, key int, synthetic bool, wantRelease, wantPress int) {
		t.Helper()
		ts += 10_000 // Hold duration does not affect the gesture.
		if r, p := x.event(typ, key, ts, synthetic); r != wantRelease || p != wantPress {
			t.Fatalf("event %d/%d: got (%d, %d), want (%d, %d)", typ, key, r, p, wantRelease, wantPress)
		}
	}
	x.reset(mapping, [32]byte{})
	step(2, left, false, 0, 0)
	step(3, left, false, 0, 0)
	step(2, right, false, 1, 0) // Deliver the old release before considering the new press.
	step(2, left, false, 0, toggleLinuxSound)
	step(3, left, false, 0, 0)
	step(2, left, false, 0, 0) // Still holding right, so no second gesture.
	step(3, right, false, 0, 0)
	step(3, left, false, 0, 0)
	step(2, left, false, 0, 0)
	step(2, right, true, 0, 0)
	var down [32]byte
	down[left/8] = 1 << (left % 8)
	x.reset(mapping, down)
	step(2, right, false, 0, 0)
	step(3, right, false, 0, 0)
	step(3, left, false, 0, 0)
	step(2, left, false, 0, 0)
	step(2, right, false, 0, toggleLinuxSound)
}

func TestXRecordLive(t *testing.T) {
	if os.Getenv("CTLR_TEST_XRECORD") == "" {
		t.Skip("requires isolated X11 display")
	}
	run := func(command string, args ...string) {
		t.Helper()
		if out, err := exec.Command(command, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v: %s", command, err, out)
		}
	}
	// Seed the snapshot with a real X11 held modifier before starting RECORD.
	run("xdotool", "keydown", "Shift_L")
	t.Cleanup(func() { run("xdotool", "keyup", "Shift_L") })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	inbox := make(chan xrecordMessage)
	done := make(chan error, 1)
	go func() { done <- runX11Record(ctx, inbox, true) }()
	next := func() xrecordMessage {
		t.Helper()
		select {
		case msg := <-inbox:
			return msg
		case err := <-done:
			t.Fatal(err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return xrecordMessage{}
	}
	close(next().takeover)
	if msg := next(); !msg.ready {
		t.Fatalf("expected ordered initial snapshot, got %+v", msg)
	}
	run("xdotool", "keydown", "Control_L", "keyup", "Shift_L", "keyup", "Control_L")
	run("xdotool", "key", "ctrl+1")
	if !xrecordMarkedChord(false) || !xrecordMarkedChord(true) {
		t.Fatal("could not send bracketed test chords")
	}
	run("xdotool", "keydown", "Control_L", "click", "1", "keyup", "Control_L")
	run("xdotool", "keydown", "105", "keyup", "105")
	if msg := next(); msg.position != 2 {
		t.Fatalf("only the final right Ctrl tap should complete, got %+v", msg)
	}
	run("xmodmap", "-e", "keycode 37 = Control_R")
	t.Cleanup(func() { run("xmodmap", "-e", "keycode 37 = Control_L") })
	if msg := next(); !msg.ready {
		t.Fatalf("expected refreshed XKB snapshot, got %+v", msg)
	}
	run("xdotool", "keydown", "37", "keyup", "37")
	for msg := next(); ; msg = next() {
		if msg.ready { // One map change can emit multiple notifications.
			continue
		}
		if msg.position != 2 {
			t.Fatalf("expected remapped right Ctrl tap, got %+v", msg)
		}
		break
	}
}

func TestXRecordDisplayLoss(t *testing.T) {
	xvfb := os.Getenv("CTLR_TEST_XVFB")
	if xvfb == "" {
		t.Skip("set CTLR_TEST_XVFB to an Xvfb executable for the isolated display-loss test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	server := exec.CommandContext(ctx, xvfb, "-displayfd", "1", "-noreset", "-nolisten", "tcp")
	stdout, err := server.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		server.Process.Kill()
		server.Wait()
	}()
	var display string
	if _, err := fmt.Fscan(stdout, &display); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DISPLAY", ":"+display)
	inbox, done := make(chan xrecordMessage), make(chan struct{})
	go func() {
		defer close(done)
		listenX11Record(ctx, inbox, false)
	}()
	defer func() { cancel(); <-done }()
	next := func() xrecordMessage {
		t.Helper()
		select {
		case msg := <-inbox:
			return msg
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return xrecordMessage{}
		}
	}
	msg := next()
	if msg.takeover == nil {
		t.Fatalf("expected takeover on display %s, got %+v", display, msg)
	}
	close(msg.takeover)
	if msg = next(); !msg.ready {
		t.Fatalf("expected active RECORD, got %+v", msg)
	}
	if err := server.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if msg = next(); !msg.lost {
		t.Fatalf("expected fallback on display loss, got %+v", msg)
	}
}
