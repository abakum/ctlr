//go:build linux || darwin || windows

package main

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

var testPair = [2]uintptr{0x4090409, 0x4190419}

type fakeSwitch struct {
	table         map[uint32]Hotkey
	reads         []uint32
	active        uintptr
	classes       map[uintptr]string
	pids          map[uintptr]uint32
	owners        map[uintptr]uintptr
	previous      map[uintptr]uintptr
	visited       []uintptr
	activations   []uintptr
	activate      func(uintptr) bool
	held          func(uint16) bool
	profileErr    error
	profileChecks int
	layouts       []uintptr
	activeHKL     uintptr
	sent          [][]keyEvent
	sendCount     int
	now           time.Time
}

func switchFixture() *fakeSwitch {
	return &fakeSwitch{
		table: map[uint32]Hotkey{
			0x103: {0x103, CtrlDigits, '0', testPair[1]},
			0x10F: {0x10F, CtrlDigits, '7', testPair[0]},
		},
		active: 1, classes: map[uintptr]string{1: "OpusApp"}, pids: map[uintptr]uint32{1: 10},
		owners: make(map[uintptr]uintptr), previous: make(map[uintptr]uintptr),
		layouts: []uintptr{testPair[1], testPair[0]}, activeHKL: testPair[1], sendCount: 4,
	}
}

func (f *fakeSwitch) capture() Foreground {
	return captureForeground(f.active, func(w uintptr) string { return f.classes[w] }, func(w uintptr) uintptr { return f.owners[w] }, f.threadProcess)
}

func (f *fakeSwitch) threadProcess(w uintptr) (uint32, uint32) {
	if pid := f.pids[w]; pid != 0 {
		return 100 + uint32(w), pid
	}
	return 0, 0
}

func (f *fakeSwitch) switcher() *Switcher {
	return newSwitcher(testPair, func([2]uintptr) error {
		f.profileChecks++
		return f.profileErr
	}, nil, switchOps{
		readHotkey: func(slot uint32) (Hotkey, bool) {
			f.reads = append(f.reads, slot)
			h, ok := f.table[slot]
			return h, ok
		},
		foreground:    func() uintptr { return f.active },
		class:         func(w uintptr) string { return f.classes[w] },
		threadProcess: f.threadProcess,
		previous: func(w uintptr) uintptr {
			f.visited = append(f.visited, w)
			return f.previous[w]
		},
		activate: func(w uintptr) bool {
			f.activations = append(f.activations, w)
			if f.activate != nil {
				return f.activate(w)
			}
			f.active = w
			return true
		},
		held:         func(vk uint16) bool { return f.held != nil && f.held(vk) },
		layouts:      func() ([]uintptr, error) { return f.layouts, nil },
		threadLayout: func(uint32) uintptr { return f.activeHKL },
		send: func(events []keyEvent) (int, error) {
			f.sent = append(f.sent, events)
			return f.sendCount, nil
		},
		now:   func() time.Time { return f.now },
		sleep: func(d time.Duration) { f.now = f.now.Add(d) },
	})
}

func TestSwitcherSelectsAndRevalidatesExactSlot(t *testing.T) {
	f := switchFixture()
	f.table[0x100] = Hotkey{0x100, CtrlDigits, '3', testPair[0] ^ 0x10000}
	f.table[0x110] = Hotkey{0x110, CtrlDigits, '4', testPair[0]}
	s := f.switcher()
	if len(f.reads) != LastDirect-FirstDirect+1 {
		t.Fatalf("startup scanned %v", f.reads)
	}
	for i, slot := range f.reads {
		if slot != uint32(FirstDirect+i) {
			t.Fatalf("startup read %v", f.reads)
		}
	}
	f.reads = nil
	s.Switch(0, f.capture())
	s.Switch(1, f.capture())
	if want := []uint32{0x10F, 0x103}; !reflect.DeepEqual(f.reads, want) {
		t.Fatalf("tap slots = %v, want %v", f.reads, want)
	}
	want := [][]keyEvent{
		{{vkLeftCtrl, 0}, {'7', 0}, {'7', keyUp}, {vkLeftCtrl, keyUp}},
		{{vkRightCtrl, keyExtended}, {'0', 0}, {'0', keyUp}, {vkRightCtrl, keyExtended | keyUp}},
	}
	if !reflect.DeepEqual(f.sent, want) || f.profileChecks != 0 {
		t.Fatalf("sent = %v, want %v; profile checks = %d", f.sent, want, f.profileChecks)
	}
}

func TestMatchingLocalShortcutsSkipRDPDetection(t *testing.T) {
	f := switchFixture()
	f.table = map[uint32]Hotkey{
		FirstDirect:     {FirstDirect, CtrlDigits, '1', testPair[0]},
		FirstDirect + 1: {FirstDirect + 1, CtrlDigits, '2', testPair[1]},
	}
	s := f.switcher()
	s.ops.isRDPClient = func(uintptr) bool {
		t.Fatal("RDP detection must not run for a matching local shortcut")
		return false
	}
	s.Switch(0, f.capture())
	s.Switch(1, f.capture())
	if len(f.sent) != 2 {
		t.Fatalf("sent %v, want two shortcuts", f.sent)
	}
}

func TestRDPSwitchUsesFixedShortcuts(t *testing.T) {
	f := switchFixture()
	s := f.switcher()
	s.ops.isRDPClient = func(window uintptr) bool { return window == f.active }
	s.Switch(0, f.capture())
	s.Switch(1, f.capture())
	want := [][]keyEvent{
		{{vkLeftCtrl, 0}, {'1', 0}, {'1', keyUp}, {vkLeftCtrl, keyUp}},
		{{vkRightCtrl, keyExtended}, {'2', 0}, {'2', keyUp}, {vkRightCtrl, keyExtended | keyUp}},
	}
	if !reflect.DeepEqual(f.sent, want) {
		t.Fatalf("RDP shortcuts: got %v, want %v", f.sent, want)
	}
}

func TestSwitcherRejectsConflictingAssignment(t *testing.T) {
	for _, mask := range []uint32{CtrlDigits, 0x4002, 0xFFFF} {
		f := switchFixture()
		f.table[FirstDirect] = Hotkey{FirstDirect, mask, '7', 0x4070407}
		s := f.switcher()
		if s.bindings[0].hotkey.Slot != 0 || s.bindings[1].hotkey.Slot != 0x103 {
			t.Errorf("mask 0x%X: unexpected bindings %+v", mask, s.bindings)
		}
	}
}

func TestCtrlShiftDirectInput(t *testing.T) {
	f := switchFixture()
	f.table = map[uint32]Hotkey{
		FirstDirect:     {FirstDirect, CtrlShiftDigits, '1', testPair[0]},
		FirstDirect + 1: {FirstDirect + 1, CtrlShiftDigits, '2', testPair[1]},
	}
	f.sendCount = 6
	s := f.switcher()
	s.Switch(0, f.capture())
	s.Switch(1, f.capture())
	want := [][]keyEvent{
		{{vkLeftCtrl, 0}, {vkLeftShift, 0}, {'1', 0}, {'1', keyUp}, {vkLeftShift, keyUp}, {vkLeftCtrl, keyUp}},
		{{vkRightCtrl, keyExtended}, {vkLeftShift, 0}, {'2', 0}, {'2', keyUp}, {vkLeftShift, keyUp}, {vkRightCtrl, keyExtended | keyUp}},
	}
	if !reflect.DeepEqual(f.sent, want) || f.profileChecks != 0 {
		t.Fatalf("sent %v, want %v; profile checks=%d", f.sent, want, f.profileChecks)
	}
	f.sent = nil
	f.held = func(vk uint16) bool { return vk == '1' }
	s.Switch(0, f.capture())
	if len(f.sent) != 0 || f.profileChecks != 0 {
		t.Fatalf("sent %v with digit held; profile checks=%d", f.sent, f.profileChecks)
	}
}

func TestAltShiftDirectInput(t *testing.T) {
	f := switchFixture()
	f.table = map[uint32]Hotkey{
		FirstDirect:     {FirstDirect, AltShiftDigits, '1', testPair[0]},
		FirstDirect + 1: {FirstDirect + 1, AltShiftDigits, '2', testPair[1]},
	}
	f.sendCount = 6
	s := f.switcher()
	s.Switch(0, f.capture())
	s.Switch(1, f.capture())
	want := [][]keyEvent{
		{{vkLeftAlt, 0}, {vkLeftShift, 0}, {'1', 0}, {'1', keyUp}, {vkLeftShift, keyUp}, {vkLeftAlt, keyUp}},
		{{vkLeftAlt, 0}, {vkLeftShift, 0}, {'2', 0}, {'2', keyUp}, {vkLeftShift, keyUp}, {vkLeftAlt, keyUp}},
	}
	if !reflect.DeepEqual(f.sent, want) || f.profileChecks != 0 {
		t.Fatalf("sent %v, want %v; profile checks=%d", f.sent, want, f.profileChecks)
	}
}

func TestChangedSlotDoesNotSelectReplacement(t *testing.T) {
	for _, changed := range []Hotkey{
		{}, {0x10F, CtrlDigits, '7', testPair[0] ^ 0x10000}, {0x10F, CtrlDigits, '8', testPair[0]}, {0x10F, 0x4002, '7', testPair[0]},
	} {
		f := switchFixture()
		s := f.switcher()
		f.table[0x10F] = changed
		f.table[0x10E] = Hotkey{0x10E, CtrlDigits, '3', testPair[0]}
		f.reads = nil
		s.Switch(0, f.capture())
		if want := [][]keyEvent{chord(vkLeftWin, vkSpace, keyExtended)}; !reflect.DeepEqual(f.sent, want) || !reflect.DeepEqual(f.reads, []uint32{0x10F}) {
			t.Errorf("changed %+v: sent %v, read slots %v", changed, f.sent, f.reads)
		}
		f.sent = nil
		f.profileChecks = 0
		s.SwitchDirect(0, f.active)
		if len(f.sent) != 0 || f.profileChecks != 0 {
			t.Errorf("legacy direct route fell back: sent %v, profile checks %d", f.sent, f.profileChecks)
		}
	}
}

func TestWinSpaceGuards(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*fakeSwitch)
		want int
	}{
		{"other HKL", func(*fakeSwitch) {}, 1},
		{"target already active", func(f *fakeSwitch) { f.activeHKL = testPair[0] }, 0},
		{"unknown active HKL", func(f *fakeSwitch) { f.activeHKL = 0 }, 0},
		{"third method", func(f *fakeSwitch) { f.profileErr = errors.New("third method") }, 0},
		{"stale loaded list", func(f *fakeSwitch) { f.layouts[1] ^= 0x10000 }, 0},
		{"stale foreground", func(f *fakeSwitch) { f.active = 2 }, 0},
		{"no foreground TID", func(f *fakeSwitch) { delete(f.pids, 1) }, 0},
		{"busy Space", func(f *fakeSwitch) { f.held = func(vk uint16) bool { return vk == vkSpace } }, 0},
		{"busy Shift", func(f *fakeSwitch) { f.held = func(vk uint16) bool { return vk == vkShift } }, 0},
		{"taskbar without tooltip", func(f *fakeSwitch) { f.classes[1] = "Shell_TrayWnd" }, 0},
		{"partial input not retried", func(f *fakeSwitch) { f.sendCount = 2 }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := switchFixture()
			f.table = nil
			captured := f.capture()
			tc.edit(f)
			f.switcher().Switch(0, captured)
			if len(f.sent) != tc.want || len(f.activations) != 0 {
				t.Fatalf("sent %v, active windows changed by switcher: %v", f.sent, f.activations)
			}
		})
	}
	f := switchFixture()
	f.table = nil
	f.activeHKL = testPair[0]
	f.switcher().Switch(1, f.capture())
	if !reflect.DeepEqual(f.sent, [][]keyEvent{chord(vkLeftWin, vkSpace, keyExtended)}) {
		t.Fatalf("right tap Win+Space = %v", f.sent)
	}
}

func TestDirectFailuresNeverFallBack(t *testing.T) {
	f := switchFixture()
	s := f.switcher()
	f.held = func(vk uint16) bool { return vk == '7' }
	s.Switch(0, f.capture())
	if len(f.sent) != 0 {
		t.Fatalf("sent with target VK held: %v", f.sent)
	}
	f.held = nil
	f.sendCount = 2
	s.Switch(0, f.capture())
	if len(f.sent) != 1 || f.sent[0][0].vk != vkLeftCtrl || f.profileChecks != 0 {
		t.Fatalf("sent %v, profile read %d times", f.sent, f.profileChecks)
	}
}

func TestTaskbarRoute(t *testing.T) {
	for _, tc := range []struct {
		name        string
		edit        func(*fakeSwitch)
		wantSend    bool
		wantAttempt bool
	}{
		{"same process tooltip", func(*fakeSwitch) {}, true, true},
		{"foreign tooltip", func(f *fakeSwitch) { f.pids[2] = 20 }, false, false},
		{"focus changes", func(f *fakeSwitch) { f.activate = func(uintptr) bool { f.active = 4; return true } }, false, true},
		{"activation refused", func(f *fakeSwitch) { f.activate = func(uintptr) bool { return false } }, false, true},
		{"activation times out", func(f *fakeSwitch) { f.activate = func(uintptr) bool { return true } }, false, true},
		{"alternate process during send", func(f *fakeSwitch) { f.activate = func(w uintptr) bool { f.active, f.pids[w] = w, 20; return true } }, false, true},
		{"Z-order cycle", func(f *fakeSwitch) { f.classes[2], f.previous[2] = "Other", 1 }, false, false},
		{"Z-order cap", func(f *fakeSwitch) {
			for i := uintptr(1); i <= 32; i++ {
				f.previous[i] = i + 1
			}
			f.classes[2], f.classes[33], f.pids[33] = "Other", "tooltips_class32", 10
		}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := switchFixture()
			f.classes[1], f.classes[2], f.pids[2], f.previous[1] = "Shell_SecondaryTrayWnd", "tooltips_class32", 10, 2
			tc.edit(f)
			f.switcher().Switch(0, f.capture())
			if (len(f.sent) == 1) != tc.wantSend || (len(f.activations) == 1) != tc.wantAttempt || len(f.visited) > 32 || f.profileChecks != 0 {
				t.Fatalf("sent %v, attempts %v, visited %v, profile checks %d", f.sent, f.activations, f.visited, f.profileChecks)
			}
		})
	}
}

func TestCapturedTooltipCanReturnToVerifiedOwner(t *testing.T) {
	f := switchFixture()
	f.active = 2
	f.classes[1], f.classes[2], f.pids[2], f.owners[2] = "Shell_TrayWnd", "tooltips_class32", 10, 1
	f.classes[3], f.pids[3], f.previous[1] = "tooltips_class32", 10, 3
	req := f.capture()
	delete(f.classes, 2)
	delete(f.pids, 2)
	f.active = 1
	f.switcher().Switch(0, req)
	if len(f.sent) != 1 || !reflect.DeepEqual(f.activations, []uintptr{3}) {
		t.Fatalf("sent %v, attempted activation %v", f.sent, f.activations)
	}
}

func TestTaskbarWinSpace(t *testing.T) {
	for _, tc := range []struct {
		name         string
		edit         func(*fakeSwitch)
		wantActivate bool
		wantSend     bool
	}{
		{"confirmed source and tooltip", func(*fakeSwitch) {}, true, true},
		{"target already active on taskbar", func(f *fakeSwitch) { f.activeHKL = testPair[0] }, false, false},
		{"unknown taskbar HKL", func(f *fakeSwitch) { f.activeHKL = 0 }, false, false},
		{"target already active on tooltip", func(f *fakeSwitch) {
			f.activate = func(w uintptr) bool { f.active, f.activeHKL = w, testPair[0]; return true }
		}, true, false},
		{"unknown tooltip HKL", func(f *fakeSwitch) {
			f.activate = func(w uintptr) bool { f.active, f.activeHKL = w, 0; return true }
		}, true, false},
		{"foreign tooltip", func(f *fakeSwitch) { f.pids[2] = 20 }, false, false},
		{"third method", func(f *fakeSwitch) { f.profileErr = errors.New("third method") }, false, false},
		{"activation denied", func(f *fakeSwitch) { f.activate = func(uintptr) bool { return false } }, true, false},
		{"foreground taken", func(f *fakeSwitch) {
			f.activate = func(uintptr) bool { f.active = 4; return true }
		}, true, false},
		{"partial send not retried", func(f *fakeSwitch) { f.sendCount = 2 }, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := switchFixture()
			f.table = map[uint32]Hotkey{
				FirstDirect:     {FirstDirect, 0x8005, '1', testPair[0]},
				FirstDirect + 1: {FirstDirect + 1, 0x8005, '2', testPair[1]},
			}
			f.classes[1], f.classes[2], f.pids[2], f.previous[1] = "Shell_TrayWnd", "tooltips_class32", 10, 2
			tc.edit(f)
			f.switcher().Switch(0, f.capture())
			var activations []uintptr
			if tc.wantActivate {
				activations = []uintptr{2}
			}
			var sent [][]keyEvent
			if tc.wantSend {
				sent = [][]keyEvent{chord(vkLeftWin, vkSpace, keyExtended)}
			}
			if !reflect.DeepEqual(f.activations, activations) || !reflect.DeepEqual(f.sent, sent) {
				t.Fatalf("activated %v, sent %v; want %v and %v", f.activations, f.sent, activations, sent)
			}
		})
	}
}
