package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckBackgroundStartSkipsXWayland(t *testing.T) {
	oldExe := exe
	t.Cleanup(func() { exe = oldExe })
	exe = filepath.Join(t.TempDir(), "missing-ctlr")
	t.Setenv("DISPLAY", ":0")
	t.Setenv("WAYLAND_SOCKET", "")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if err := checkBackgroundStart(); err != nil {
		t.Fatalf("Wayland should skip X11 probe: %v", err)
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	if err := checkBackgroundStart(); err == nil || !strings.Contains(err.Error(), "cannot run X11 display check") {
		t.Fatalf("X11 should attempt the probe: %v", err)
	}
}

func TestCheckX11Display(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"success", "exit 0", ""},
		{"connection failed", "printf 'xcb diagnostic' >&2; exit 1", "check DISPLAY and X11 authorization"},
		{"timeout", "exec /bin/sleep 10", "timed out connecting to the X11 display"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := filepath.Join(t.TempDir(), "probe")
			if err := os.WriteFile(script, []byte("#!/bin/sh\n[ \"$1\" = --probe-x11 ] || exit 2\n"+tc.body+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			timeout := 2 * time.Second
			if tc.name == "timeout" {
				timeout = 50 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			err := checkX11Display(ctx, script)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestResolveDesktopSession(t *testing.T) {
	for _, session := range []string{"wayland", "x11", "tty", ""} {
		t.Run(session, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			t.Setenv("DISPLAY", ":0")
			t.Setenv("XDG_SESSION_TYPE", "")
			t.Setenv("WAYLAND_DISPLAY", "")
			t.Setenv("WAYLAND_SOCKET", "")
			if session != "" {
				if err := os.WriteFile(filepath.Join(dir, "loginctl"), []byte("#!/bin/sh\n[ \"$*\" = 'show-session self --property=Type --value' ] || exit 2\nprintf '%s\\n' '"+session+"'\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := resolveDesktopSession(); err != nil {
				t.Fatal(err)
			}
			if want := session != "wayland"; usesX11Capture() != want {
				t.Errorf("usesX11Capture = %t, want %t", usesX11Capture(), want)
			}
		})
	}
}
