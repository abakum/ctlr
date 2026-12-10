package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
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

func TestUnattendedRegistrationRollsBackOnAutostartConflict(t *testing.T) {
	conn := testSessionBus(t)
	if _, err := conn.RequestName(gnomeShell, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	t.Setenv("KDE_FULL_SESSION", "")
	t.Setenv("XDG_SESSION_DESKTOP", "")
	t.Setenv("DESKTOP_SESSION", "")
	if err := conn.ExportMethodTable(map[string]interface{}{
		"setLayout":         func(uint32) (bool, *dbus.Error) { return false, nil },
		"ShortcutAvailable": func(binding string) (bool, *dbus.Error) { return binding == "<Control>1", nil },
	}, ctlrSourcePath, ctlrSourceInterface); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".config", "autostart", "ctlr.desktop")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("foreign entry"), 0644); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("CTLR_TEST_DCONF", data)
	t.Setenv("CTLR_TEST_LIST", gnomeShortcutListKey)
	t.Setenv("CTLR_TEST_SHORTCUT", gnomeShortcutPath(0))
	linuxInputTestCommand(t, "dconf", `
case "$2" in
    "$CTLR_TEST_LIST") key=list ;;
    "$CTLR_TEST_SHORTCUT"name) key=name ;;
    "$CTLR_TEST_SHORTCUT"binding) key=binding ;;
    "$CTLR_TEST_SHORTCUT"command) key=command ;;
    "$CTLR_TEST_SHORTCUT") key=shortcut ;;
    *) exit 1 ;;
esac
file="$CTLR_TEST_DCONF/$key"
case "$1" in
    read) if [ -f "$file" ]; then IFS= read -r value < "$file"; printf '%s\n' "$value"; fi ;;
    write) printf '%s\n' "$3" > "$file" ;;
    list) for name in name binding command; do if [ -f "$CTLR_TEST_DCONF/$name" ]; then printf '%s\n' "$name"; fi; done ;;
    reset) /bin/rm -f "$file" ;;
    *) exit 1 ;;
esac
`)
	if err := registerUnattendedInstall(); err == nil || !strings.Contains(err.Error(), "refusing to overwrite") || strings.Contains(err.Error(), "incomplete setup") {
		t.Fatalf("registration error: %v", err)
	}
	if entries, err := os.ReadDir(data); err != nil || len(entries) != 0 {
		t.Fatalf("shortcut changes were not rolled back: %v, %v", entries, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "foreign entry" {
		t.Fatalf("foreign autostart entry = %q, %v", data, err)
	}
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

func TestUnattendedAutostartConflictAndRemoval(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/ctlr-test-bus")
	path := filepath.Join(home, ".config", "autostart", "ctlr.desktop")
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other entry"), 0644); err != nil {
		t.Fatal(err)
	}
	var attempt installAttempt
	if err := installAutostartAttempt(&attempt); err == nil {
		t.Fatal("unattended setup accepted a foreign entry")
	}
	if err := removeAutostart(true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "other entry" {
		t.Fatalf("foreign entry = %q, %v", data, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := installAutostartAttempt(&attempt); err != nil {
		t.Fatal(err)
	}
	if err := removeAutostart(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected owned entry to be removed, stat = %v", err)
	}
}
