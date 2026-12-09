package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAutostartUsesStartup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	previousExe := exe
	t.Cleanup(func() { exe = previousExe })
	exe = "/opt/ctlr tools/ctlr"

	if err := installAutostart(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "autostart", "ctlr.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	const want = `Exec="/opt/ctlr tools/ctlr" --startup`
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "Exec=") {
			if line != want {
				t.Fatalf("got %q, want %q", line, want)
			}
			return
		}
	}
	t.Fatalf("no Exec entry in ctlr.desktop:\n%s", data)
}

func TestDesktopSession(t *testing.T) {
	for _, name := range []string{"DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "SSH_CONNECTION", "SSH_TTY", "KDE_FULL_SESSION", "XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION"} {
		t.Setenv(name, "")
	}
	if desktopSession() {
		t.Fatal("accepted launch without display environment")
	}
	t.Setenv("DISPLAY", ":0")
	if !desktopSession() {
		t.Fatal("rejected X11 desktop")
	}
	t.Setenv("SSH_CONNECTION", "test")
	if desktopSession() {
		t.Fatal("accepted SSH with a forwarded display")
	}
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/ctlr-test-bus")
	if desktopSession() {
		t.Fatal("accepted GNOME without a reachable session bus")
	}
	testSessionBus(t)
	if !desktopSession() {
		t.Fatal("rejected GNOME with a reachable session bus")
	}
}

func TestRemoveAbsentAutostart(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/ctlr-test-bus")
	for _, name := range []string{"KDE_FULL_SESSION", "XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION"} {
		t.Setenv(name, "")
	}
	for i := 0; i < 2; i++ {
		if err := removeAutostart(true); err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
}
