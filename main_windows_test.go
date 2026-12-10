package main

import "testing"

func TestIsOtherInstance(t *testing.T) {
	for _, tt := range []struct {
		name string
		pid  int
		exe  string
		want bool
	}{
		{"self", 10, "ctlr.exe", false},
		{"Scoop shim", 20, "ctlr.exe", false},
		{"other instance", 30, "CTLR.EXE", true},
		{"unrelated process", 40, "cmd.exe", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := isOtherInstance(tt.pid, 10, 20, tt.exe, "ctlr.exe"); got != tt.want {
				t.Errorf("isOtherInstance = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestParseWindowsCommand(t *testing.T) {
	for _, tt := range []struct {
		args           []string
		command        string
		nonInteractive bool
		wantErr        bool
	}{
		{nil, "", false, false},
		{[]string{"install"}, "install", false, false},
		{[]string{"install", nonInteractiveFlag}, "install", true, false},
		{[]string{"uninstall", nonInteractiveFlag}, "uninstall", true, false},
		{[]string{"stop", nonInteractiveFlag}, "stop", true, true},
		{[]string{"install", nonInteractiveFlag, "extra"}, "install", true, true},
	} {
		command, nonInteractive, err := parseWindowsCommand(tt.args)
		if command != tt.command || nonInteractive != tt.nonInteractive || (err != nil) != tt.wantErr {
			t.Errorf("parseWindowsCommand(%q) = %q, %t, %v", tt.args, command, nonInteractive, err)
		}
	}
}
