package main

import (
	"strings"
	"testing"
)

func TestWaylandEvdevAccessHint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		access evdevAccess
		want   string
		group  bool
	}{
		{"no nodes", evdevAccess{}, "no /dev/input/event* devices", false},
		{"no keyboard without permission error", evdevAccess{nodes: 1}, "no usable evdev keyboard", false},
		{"group could grant access", evdevAccess{nodes: 2, denied: 2, inputGroupMayHelp: true}, "no usable evdev keyboard", true},
		{"missing pointer", evdevAccess{nodes: 2, denied: 1, keyboards: 1}, "no usable evdev pointer", false},
		{"working devices", evdevAccess{nodes: 2, keyboards: 1, pointers: 1}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hint := tc.access.waylandHint()
			if (tc.want == "" && hint != "") || !strings.Contains(hint, tc.want) || strings.Contains(hint, "sudo usermod") != tc.group {
				t.Fatalf("unexpected hint: %q", hint)
			}
		})
	}
}

func TestWaylandEvdevGNOMELogoutHint(t *testing.T) {
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	access := evdevAccess{nodes: 1, denied: 1, inputGroupMayHelp: true}
	if hint := access.waylandHint(); !strings.Contains(hint, "gnome-session-quit --logout") {
		t.Fatalf("GNOME logout command missing: %q", hint)
	}
}
