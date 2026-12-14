package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestRunWindowsInstall(t *testing.T) {
	stages := []string{"preflight", "shortcuts", "task", "stop", "launch"}
	failures := make(map[string]error)
	for _, stage := range stages {
		failures[stage] = errors.New(stage + " failure")
	}
	for _, tt := range []struct {
		name  string
		fail  []string
		calls int
		log   string
	}{
		{"success", nil, 5, "background launch: completed"},
		{"unsafe preflight", []string{"preflight"}, 1, "Task Scheduler: skipped"},
		{"shortcuts unavailable", []string{"shortcuts"}, 5, "layout shortcuts: failed"},
		{"task failure still launches", []string{"task"}, 5, "background launch: completed"},
		{"task and launch fail", []string{"task", "launch"}, 5, "background launch: failed"},
		{"stop failure blocks launch", []string{"stop"}, 4, "background launch: skipped"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			var output strings.Builder
			step := func(stage string) func() error {
				return func() error {
					calls = append(calls, stage)
					if slices.Contains(tt.fail, stage) {
						return failures[stage]
					}
					return nil
				}
			}
			err := runWindowsInstall(step("preflight"), step("shortcuts"), step("task"), step("stop"), step("launch"), func(format string, args ...any) {
				fmt.Fprintf(&output, format+"\n", args...)
			})
			if !slices.Equal(calls, stages[:tt.calls]) || !strings.Contains(output.String(), tt.log) || (err != nil) != (len(tt.fail) > 0) {
				t.Fatalf("calls = %v, err = %v, log = %q", calls, err, output.String())
			}
			for _, stage := range tt.fail {
				if !errors.Is(err, failures[stage]) {
					t.Errorf("lost %s error: %v", stage, err)
				}
			}
		})
	}
}

func TestFinishWindowsInstall(t *testing.T) {
	failure := errors.New("shortcuts failed")
	for _, tt := range []struct {
		unattended bool
		err        error
		opens      bool
	}{
		{false, nil, true},
		{false, errors.Join(hotkeySettingsError{failure}, errors.New("task failed")), true},
		{false, errors.New("task failed"), false},
		{true, hotkeySettingsError{failure}, false},
		{true, nil, false},
	} {
		calls := 0
		var output string
		got := finishWindowsInstall(tt.unattended, tt.err, func() error {
			calls++
			return errors.New("dialog failed")
		}, func(format string, args ...any) { output = fmt.Sprintf(format, args...) })
		if got != tt.err || calls > 1 || (calls == 1) != tt.opens || strings.Contains(output, HotkeySettingsCommand) != tt.opens {
			t.Errorf("unattended=%t err=%v: got %v, opens=%d, output=%q", tt.unattended, tt.err, got, calls, output)
		}
	}
}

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
