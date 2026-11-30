//go:build darwin

package main

import "testing"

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
