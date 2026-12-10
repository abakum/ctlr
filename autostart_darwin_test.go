package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestInstallDarwinAutostart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	previousExe := exe
	t.Cleanup(func() { exe = previousExe })
	exe = "/opt/Tools & Utilities/ctlr"
	if err := installAutostart(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "Library", "LaunchAgents", "github.abakum.ctlr.plist")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	plist := strings.Join(strings.Fields(string(data)), " ")
	for _, want := range []string{
		"<key>Label</key> <string>github.abakum.ctlr</string>",
		"<key>ProgramArguments</key> <array> <string>/opt/Tools &amp; Utilities/ctlr</string> <string>--startup</string> </array>",
		"<key>RunAtLoad</key> <true/>",
		"<key>KeepAlive</key> <false/>",
		"<key>LimitLoadToSessionType</key> <string>Aqua</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("plist missing %q:\n%s", want, data)
		}
	}
}

func TestRemoveLaunchAgent(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command string
		hasFile bool
		foreign bool
		wantErr string
	}{
		{"loaded", "exit 0", true, false, ""},
		{"agent absent", "exit 3", true, false, ""},
		{"agent and plist absent", "exit 3", false, false, ""},
		{"bootout denied", "printf 'Operation not permitted' >&2; exit 1", true, false, "Operation not permitted"},
		{"foreign agent", "", true, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			path := filepath.Join(home, "Library", "LaunchAgents", "github.abakum.ctlr.plist")
			if tc.hasFile {
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				content := launchAgentPlist()
				if tc.foreign {
					content = "foreign agent"
				}
				if err := os.WriteFile(path, []byte(content), 0644); err != nil {
					t.Fatal(err)
				}
			}
			called := false
			err := removeLaunchAgent(func(args ...string) ([]byte, error) {
				called = true
				want := []string{"bootout", fmt.Sprintf("gui/%d/github.abakum.ctlr", os.Getuid())}
				if !reflect.DeepEqual(args, want) {
					t.Fatalf("launchctl arguments: got %v, want %v", args, want)
				}
				if tc.hasFile {
					if _, err := os.Stat(path); err != nil {
						t.Fatalf("plist missing before bootout: %v", err)
					}
				}
				return exec.Command("/bin/sh", "-c", tc.command).CombinedOutput()
			}, true)
			if called == tc.foreign {
				t.Fatalf("bootout was called: %t; foreign agent: %t", called, tc.foreign)
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got error %v, want %q", err, tc.wantErr)
			}
			if _, err := os.Stat(path); tc.foreign && err != nil || !tc.foreign && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("plist not removed: %v", err)
			}
		})
	}
}
