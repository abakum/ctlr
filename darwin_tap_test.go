//go:build darwin

package main

import "testing"

// Raw Quartz/IOKit flags, including the device-dependent low bits.
const (
	darwinTestLeftCtrl     = 0x40001
	darwinTestRightCtrl    = 0x42000
	darwinTestLeftCommand  = 0x100008
	darwinTestRightCommand = 0x100010
	darwinTestCapsLock     = 0x10000
	darwinTestNumericPad   = 0x200000
)

type darwinTestTransition struct {
	key   uint32
	flags uint64
}

func TestDarwinModifierDecoder(t *testing.T) {
	press := darwinTestTransition{leftCtrlCode, darwinTestLeftCtrl}
	release := darwinTestTransition{leftCtrlCode, 0}
	both := uint64(darwinTestLeftCtrl | darwinTestRightCtrl)
	for _, tt := range []struct {
		name   string
		events []darwinTestTransition
	}{
		{"opposite side held before listening", []darwinTestTransition{{leftCtrlCode, both}, {rightCtrlCode, darwinTestLeftCtrl}, release}},
		{"left released first", []darwinTestTransition{press, {rightCtrlCode, both}, {leftCtrlCode, darwinTestRightCtrl}, {rightCtrlCode, 0}}},
		{"right released first", []darwinTestTransition{press, {rightCtrlCode, both}, {rightCtrlCode, darwinTestLeftCtrl}, release}},
		{"command held before listening", []darwinTestTransition{{leftCtrlCode, darwinTestLeftCtrl | darwinTestRightCommand}, {rightCommandCode, darwinTestLeftCtrl}, release}},
		{"modifier visible only at release", []darwinTestTransition{press, {leftCtrlCode, darwinTestLeftCommand}, {leftCommandCode, 0}}},
		{"duplicate press", []darwinTestTransition{press, press, release}},
		{"release without press", []darwinTestTransition{release}},
		{"contradictory aggregate does not rearm", []darwinTestTransition{press, {leftCtrlCode, 0x40000}, press, release}},
		{"side without aggregate does not rearm", []darwinTestTransition{{leftCtrlCode, 1}, press, release}},
		{"contradiction preserves other side tracking", []darwinTestTransition{press, {rightCtrlCode, 0x40000}, {rightCtrlCode, darwinTestLeftCtrl}, press, release}},
		{"lock key transition cancels", []darwinTestTransition{press, {57, darwinTestLeftCtrl | darwinTestCapsLock}, {leftCtrlCode, darwinTestCapsLock}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var decoder darwinEventTap
			var tap darwinTap
			for i, ev := range tt.events {
				if got := tap.handle(decoder.modifierEvent(ev.key, ev.flags)); got != 0 {
					t.Fatalf("event %d completed unexpected tap %d", i, got)
				}
			}
			if got := tap.handle(decoder.modifierEvent(press.key, press.flags)); got != 0 {
				t.Fatalf("press completed tap %d", got)
			}
			if got := tap.handle(decoder.modifierEvent(release.key, release.flags)); got != leftCtrlCode {
				t.Fatalf("clean tap after cancellation = %d, want %d", got, leftCtrlCode)
			}
		})
	}
}

func TestDarwinModifierDecoderFlags(t *testing.T) {
	for _, tt := range []struct {
		name  string
		flags uint64
		block bool
	}{
		{"shift", 0x20000, true},
		{"option", 0x80000, true},
		{"fn", 0x800000, true},
		{"shift side only", 0x2, true},
		{"option side only", 0x40, true},
		{"lock and numeric pad", darwinTestCapsLock | darwinTestNumericPad, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var decoder darwinEventTap
			press := decoder.modifierEvent(rightCommandCode, darwinTestRightCommand|tt.flags)
			if press.cancel || !press.pressed || (press.modifiers != 0) != tt.block {
				t.Fatalf("decoded press = %+v, want blocked=%v", press, tt.block)
			}
			release := decoder.modifierEvent(rightCommandCode, tt.flags)
			if release.pressed || release.cancel != tt.block {
				t.Fatalf("decoded release = %+v, want canceled=%v", release, tt.block)
			}
		})
	}
}

func TestDarwinStandaloneTap(t *testing.T) {
	press := darwinKeyEvent{keycode: rightCommandCode, pressed: true}
	release := darwinKeyEvent{keycode: rightCommandCode}
	for _, tt := range []struct {
		name   string
		events []darwinKeyEvent
		want   uint32
	}{
		{"standalone", []darwinKeyEvent{press, release}, rightCommandCode},
		{"without press", []darwinKeyEvent{release}, 0},
		{"other input", []darwinKeyEvent{press, {cancel: true}, release}, 0},
		{"already held modifier", []darwinKeyEvent{{keycode: rightCommandCode, pressed: true, modifiers: 1}, release}, 0},
		{"two eligible modifiers", []darwinKeyEvent{press, {keycode: leftCtrlCode, pressed: true, modifiers: 1}, release, {keycode: leftCtrlCode}}, 0},
		{"recovers after cancellation", []darwinKeyEvent{press, {cancel: true}, release, press, release}, rightCommandCode},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var tap darwinTap
			var got uint32
			for i, event := range tt.events {
				got = tap.handle(event)
				if i < len(tt.events)-1 && got != 0 {
					t.Fatalf("event %d unexpectedly completed tap %d", i, got)
				}
			}
			if got != tt.want {
				t.Errorf("completed tap = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestDarwinSoundGesture(t *testing.T) {
	for _, pair := range [][2]darwinTestTransition{
		{{leftCtrlCode, darwinTestLeftCtrl}, {rightCtrlCode, darwinTestRightCtrl}},
		{{leftCommandCode, darwinTestLeftCommand}, {rightCommandCode, darwinTestRightCommand}},
		{{leftCtrlCode, darwinTestLeftCtrl}, {rightCommandCode, darwinTestRightCommand}},
	} {
		left, right := pair[0], pair[1]
		both := left.flags | right.flags
		for _, reverse := range []bool{false, true} {
			first, second := left, right
			if reverse {
				first, second = second, first
			}
			tap := darwinTap{keys: [2]uint32{left.key, right.key}}
			var decoder darwinEventTap
			step := func(key uint32, flags uint64, synthetic bool, want uint32) {
				t.Helper()
				ev := decoder.modifierEvent(key, flags)
				ev.physical = !synthetic
				if got := tap.handle(ev); got != want {
					t.Fatalf("key %d flags %#x: got %d, want %d", key, flags, got, want)
				}
			}
			step(first.key, first.flags, false, 0)
			step(second.key, both, false, toggleDarwinSound)
			step(second.key, both, false, 0)
			step(second.key, first.flags, false, 0)
			step(second.key, both, false, 0)
			step(first.key, second.flags, false, 0)
			step(second.key, 0, false, 0)
			step(second.key, second.flags, false, 0)
			step(first.key, both, false, toggleDarwinSound)
			step(first.key, second.flags, false, 0)
			step(second.key, 0, false, 0)
			step(first.key, first.flags, false, 0)
			step(second.key, both, true, 0)
			step(second.key, first.flags, true, 0)
			step(first.key, 0, false, 0)
			step(first.key, first.flags, false, 0)
			tap.handle(darwinKeyEvent{cancel: true})
			step(second.key, both, false, 0)
			step(first.key, second.flags, false, 0)
			step(second.key, 0, false, 0)
			step(first.key, first.flags, false, 0)
			step(first.key, 0, false, first.key)
		}
	}
}
