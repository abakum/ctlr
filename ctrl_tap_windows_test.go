package main

import "testing"

func TestWindowsCtrlTapTracker(t *testing.T) {
	type transition struct {
		msg   uintptr
		event hookEvent
		want  uint32
	}
	key := func(msg uintptr, vk uint32) transition {
		return transition{msg: msg, event: hookEvent{VK: vk}}
	}
	leftDown, leftUp := key(wmKeyDown, vkLeftCtrl), key(wmKeyUp, vkLeftCtrl)
	rightDown, rightUp := key(wmKeyDown, vkRightCtrl), key(wmKeyUp, vkRightCtrl)
	tapLeft, tapRight := leftUp, rightUp
	tapLeft.want, tapRight.want = vkLeftCtrl, vkRightCtrl
	toggleLeft, toggleRight := leftDown, rightDown
	toggleLeft.want, toggleRight.want = toggleCtrlSound, toggleCtrlSound
	shiftDown, shiftUp := key(wmKeyDown, 0xA1), key(wmKeyUp, 0xA1)
	sysAltDown, sysAltUp := key(wmSysKeyDown, 0xA5), key(wmSysKeyUp, 0xA5)
	selfDown, selfUp := leftDown, leftUp
	selfDown.event.Flags, selfDown.event.ExtraInfo = injected, inputTag
	selfUp.event.Flags, selfUp.event.ExtraInfo = injected, inputTag
	otherDown := rightDown
	otherDown.event.Flags = injected
	tagOnly := rightDown
	tagOnly.event.ExtraInfo = inputTag
	tagOnly.want = toggleCtrlSound
	for _, tc := range []struct {
		name string
		held uint32
		seq  []transition
	}{
		{"either side", 0, []transition{leftDown, tapLeft, rightDown, tapRight}},
		{"startup Shift", 0xA1, []transition{leftDown, shiftUp, leftUp}},
		{"startup same Ctrl repeat", vkLeftCtrl, []transition{leftDown, leftUp}},
		{"startup Win", 0x5B, []transition{leftDown, key(wmKeyUp, 0x5B), leftUp}},
		{"startup Caps Lock ignored", 0x14, []transition{leftDown, key(wmKeyUp, 0x14), tapLeft}},
		{"held Caps Lock allows both sides", 0, []transition{key(wmKeyDown, 0x14), leftDown, tapLeft, rightDown, tapRight, key(wmKeyUp, 0x14)}},
		{"Caps Lock released during tap", 0, []transition{key(wmKeyDown, 0x14), leftDown, key(wmKeyUp, 0x14), tapLeft}},
		{"system Alt already down", 0, []transition{sysAltDown, leftDown, sysAltUp, leftUp}},
		{"modifier pressed during tap", 0, []transition{leftDown, shiftDown, shiftUp, leftUp}},
		{"overlap left release first", 0, []transition{leftDown, toggleRight, leftUp, rightUp}},
		{"overlap right release first", 0, []transition{rightDown, toggleLeft, leftUp, rightUp}},
		{"rearms only after both are released", 0, []transition{leftDown, toggleRight, rightDown, rightUp, rightDown, leftUp, rightUp, rightDown, toggleLeft, rightUp, leftUp}},
		{"startup trigger does not arm gesture", vkLeftCtrl, []transition{rightDown, rightUp, leftUp}},
		{"canceled candidate cannot toggle", 0, []transition{leftDown, shiftDown, shiftUp, rightDown, rightUp, leftUp}},
		{"injected first cannot toggle", 0, []transition{otherDown, leftDown, leftUp, rightUp}},
		{"repeat then tap", 0, []transition{leftDown, leftDown, tapLeft}},
		{"repeat after cancellation", 0, []transition{leftDown, shiftDown, shiftUp, leftDown, leftUp}},
		{"ordinary key cancels", 0, []transition{leftDown, key(wmKeyDown, 'A'), leftUp}},
		{"unrelated up does not finish or cancel", 0, []transition{leftDown, rightUp, tapLeft}},
		{"system Ctrl down blocks", 0, []transition{key(wmSysKeyDown, vkRightCtrl), leftDown, rightUp, leftUp}},
		{"system Ctrl down never starts", 0, []transition{key(wmSysKeyDown, vkRightCtrl), rightUp}},
		{"system Ctrl up cancels and clears held state", 0, []transition{leftDown, key(wmSysKeyUp, vkLeftCtrl), leftUp}},
		{"own injection ignored", 0, []transition{selfDown, selfUp, leftDown, selfUp, selfDown, tapLeft}},
		{"other injection counts", 0, []transition{leftDown, otherDown, rightUp, leftUp}},
		{"tag alone is not injection", 0, []transition{leftDown, tagOnly, rightUp, leftUp}},
		{"lock keys do not block after release", 0, []transition{key(wmKeyDown, 0x14), key(wmKeyUp, 0x14), key(wmKeyDown, 0x90), key(wmKeyUp, 0x90), key(wmKeyDown, 0x91), key(wmKeyUp, 0x91), leftDown, tapLeft}},
		{"new lock press cancels", 0, []transition{leftDown, key(wmKeyDown, 0x14), key(wmKeyUp, 0x14), leftUp}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracker := newCtrlTapTracker(func(vk uint32) bool { return vk == tc.held })
			for i, step := range append(tc.seq, leftDown, tapLeft) {
				if got := tracker.key(step.msg, step.event); got != step.want {
					t.Errorf("step %d: tap = %#x, want %#x", i, got, step.want)
				}
			}
		})
	}
}

func TestWindowsMouseCancelsCtrlTap(t *testing.T) {
	for _, msg := range []uintptr{0x0201, 0x0202, 0x0204, 0x0205, 0x0207, 0x0208, 0x020A, 0x020B, 0x020C, 0x020E} {
		var tracker ctrlTapTracker
		ctrl := hookEvent{VK: vkLeftCtrl}
		tracker.key(wmKeyDown, ctrl)
		if !tracker.mouse(msg) {
			t.Errorf("message %#x did not cancel the tap", msg)
		}
		tracker.key(wmKeyDown, ctrl) // Autorepeat must not restart the canceled tap.
		if tracker.key(wmKeyUp, ctrl) != 0 {
			t.Errorf("message %#x allowed a canceled tap", msg)
		}
		tracker.key(wmKeyDown, ctrl)
		if tracker.key(wmKeyUp, ctrl) != vkLeftCtrl {
			t.Errorf("message %#x blocked the next clean tap", msg)
		}
	}
	if mouseCancelsCtrlTap(0x0200) { // WM_MOUSEMOVE.
		t.Error("pointer movement canceled the tap")
	}
}
