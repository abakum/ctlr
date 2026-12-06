//go:build linux

package main

import "testing"

func TestIsRDPClientProcess(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"remmina", true},
		{"Remmina", true},
		{" remmina\t", true},
		{"krdc", true},
		{"KRDC", true},
		{" krdc\n", true},
		{"krdc-helper", false},
		{"gnome-terminal", false},
		{"xfreerdp", false},
		{"", false},
		{"   ", false},
	}
	for _, tt := range tests {
		if got := isRDPClientProcess(tt.name); got != tt.want {
			t.Errorf("isRDPClientProcess(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestRDPClientWindowClass(t *testing.T) {
	for _, tt := range []struct {
		process string
		class   string
		want    bool
	}{
		{"remmina", "org.remmina.Remmina\x00org.remmina.Remmina\x00", true},
		{"remmina", "remmina\x00Remmina\x00", true},
		{"krdc\n", "krdc\x00krdc\x00", true},
		{"KRDC", "krdc\x00Krdc\x00", true},
		{"krdc", "anything\x00krdc\x00", false},
		{"krdc", "krdc\x00anything\x00", false},
		{"krdc", "krdc\x00krdc", false},
		{"krdc", "krdc\x00krdc\x00junk", false},
		{"krdc", "krdc\x00krdc\x00\x00", false},
		{"krdc", "krdc", false},
		{"krdc", "", false},
		{"krdc", "remmina\x00Remmina\x00", false},
		{"remmina", "krdc\x00krdc\x00", false},
		{"other", "krdc\x00krdc\x00", false},
		{"", "krdc\x00krdc\x00", false},
	} {
		if got := isRDPClientWindowClass(tt.process, tt.class); got != tt.want {
			t.Errorf("isRDPClientWindowClass(%q, %q) = %t, want %t", tt.process, tt.class, got, tt.want)
		}
	}
}
