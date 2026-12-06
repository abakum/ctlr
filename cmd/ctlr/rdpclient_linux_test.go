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
		{"krdc", "krdc\x00org.kde.krdc\x00", true},
		{" KRDC\n", "KRDC\x00org.kde.KRDC\x00", true},
		{"krdc", "other\x00org.kde.krdc\x00", false},
		{"krdc", "krdc\x00org.kde.krdc-helper\x00", false},
		{"krdc", "krdc\x00org.kde.krdc", false},
		{"krdc", "krdc\x00org.kde.krdc\x00junk", false},
		{"krdc", "krdc\x00org.kde.krdc\x00\x00", false},
		{"krdc", "org.kde.krdc\x00krdc\x00", false},
		{"remmina", "krdc\x00org.kde.krdc\x00", false},
		{"other", "krdc\x00org.kde.krdc\x00", false},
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

func TestRDPClientWindowType(t *testing.T) {
	const normal, dialog, tool = 10, 11, 12
	for _, tt := range []struct {
		name    string
		process string
		types   []uint32
		want    bool
	}{
		{"KRDC normal", "krdc", []uint32{normal}, true},
		{"KRDC normal with fallback", " KRDC\n", []uint32{normal, tool}, true},
		{"KRDC missing defaults to normal", "krdc", nil, true},
		{"KRDC dialog", "krdc", []uint32{dialog}, false},
		{"KRDC dialog with normal fallback", "krdc", []uint32{dialog, normal}, false},
		{"KRDC tool with normal fallback", "krdc", []uint32{tool, normal}, false},
		{"KRDC invalid atom", "krdc", []uint32{0}, false},
		{"Remmina normal", "remmina", []uint32{normal}, true},
		{"Remmina missing unchanged", "remmina", nil, false},
		{"Remmina list unchanged", "remmina", []uint32{normal, tool}, false},
		{"Remmina dialog", "remmina", []uint32{dialog, normal}, false},
		{"unrelated process", "terminal", []uint32{normal}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := isRDPClientWindowType(tt.process, tt.types, normal); got != tt.want {
				t.Errorf("isRDPClientWindowType(%q, %v) = %t, want %t", tt.process, tt.types, got, tt.want)
			}
		})
	}
	if isRDPClientWindowType("krdc", nil, 0) {
		t.Fatal("accepted unresolved NORMAL atom")
	}
}
