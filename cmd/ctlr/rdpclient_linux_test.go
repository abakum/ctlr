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
