package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"
)

const otherGNOMEShortcut = gnomeShortcutListKey + "/custom0/"

func fakeDconf(t *testing.T, list string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "dconf.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"" + log + "\"\n" +
		"if [ \"$1 $2\" = 'read " + gnomeShortcutListKey + "' ]; then printf '%s\\n' \"" + list + "\"; fi\n"
	if err := os.WriteFile(filepath.Join(dir, "dconf"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return log
}

func dconfCalls(t *testing.T, log string) []string {
	t.Helper()
	data, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestUninstallGNOMEShortcuts(t *testing.T) {
	listKey := "read " + gnomeShortcutListKey
	for _, tc := range []struct {
		name, list string
		want       []string
	}{
		{name: "removes ctlr entries and keeps others", list: "['" + gnomeShortcutPath(0) + "', '" + otherGNOMEShortcut + "', '" + gnomeShortcutPath(1) + "']",
			want: []string{listKey, "write " + gnomeShortcutListKey + " ['" + otherGNOMEShortcut + "']", "reset -f " + gnomeShortcutPath(0), "reset -f " + gnomeShortcutPath(1)}},
		{name: "removes the last entries", list: "['" + gnomeShortcutPath(1) + "']",
			want: []string{listKey, "reset " + gnomeShortcutListKey, "reset -f " + gnomeShortcutPath(1)}},
		{name: "no ctlr entries", list: "['" + otherGNOMEShortcut + "']", want: []string{listKey}},
		{name: "unset list", want: []string{listKey}},
		{name: "empty typed list", list: "@as ()", want: []string{listKey}},
		{name: "unparsable list", list: "not-a-list", want: []string{listKey}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := fakeDconf(t, tc.list)
			if err := uninstallGNOMEShortcuts(context.Background()); err != nil {
				t.Fatalf("uninstall: %v", err)
			}
			if got := dconfCalls(t, log); strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("dconf calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
}

func TestUninstallGNOMEShortcutsWithoutDconf(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := uninstallGNOMEShortcuts(context.Background()); err != nil {
		t.Fatalf("uninstall without dconf: %v", err)
	}
}

func TestUninstallKDEShortcuts(t *testing.T) {
	conn := testSessionBus(t)
	if _, err := conn.RequestName("org.kde.kglobalaccel", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	registered := map[string]bool{kdeShortcutID(0)[0]: true}
	var unregistered []string
	methods := map[string]interface{}{
		"shortcut": func(id []string) ([]int32, *dbus.Error) {
			mu.Lock()
			defer mu.Unlock()
			if registered[id[0]] {
				return []int32{int32(0x04000000 | '1')}, nil
			}
			return nil, nil
		},
		"unregister": func(component, unique string) (bool, *dbus.Error) {
			mu.Lock()
			defer mu.Unlock()
			unregistered = append(unregistered, component+" "+unique)
			deleted := registered[component]
			delete(registered, component)
			return deleted, nil
		},
	}
	if err := conn.ExportMethodTable(methods, "/kglobalaccel", "org.kde.KGlobalAccel"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("KDE_FULL_SESSION", "true")
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME") // KDE must still win.
	dir, err := kdeShortcutDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	paths := []string{filepath.Join(dir, kdeShortcutID(0)[0]), filepath.Join(dir, kdeShortcutID(1)[0])}
	for _, path := range paths {
		if err := os.WriteFile(path, []byte("[Desktop Entry]\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := uninstallKDEShortcuts(); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if strings.Join(unregistered, ",") != "ctlr-layout-1.desktop _launch" {
		t.Fatalf("unregistered %q; want only the registered ctlr action", unregistered)
	}
	for _, path := range paths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", path, err)
		}
	}
	if err := uninstallKDEShortcuts(); err != nil {
		t.Fatalf("second uninstall: %v", err)
	}
	if len(unregistered) != 1 {
		t.Fatalf("second uninstall made %d unregister calls; want none", len(unregistered)-1)
	}
}

func TestUninstallKDEShortcutsOutsideKDE(t *testing.T) {
	for _, name := range []string{"XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION", "KDE_FULL_SESSION"} {
		t.Setenv(name, "")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/ctlr-test-bus")
	dir, err := kdeShortcutDir()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, kdeShortcutID(0)[0])
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[Desktop Entry]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := uninstallKDEShortcuts(); err != nil {
		t.Fatalf("uninstall outside KDE: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file removed outside KDE: %v", err)
	}
}
