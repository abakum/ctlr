package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
			if err := uninstallGNOMEShortcuts(context.Background(), false); err != nil {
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
	if err := uninstallGNOMEShortcuts(context.Background(), false); err != nil {
		t.Fatalf("uninstall without dconf: %v", err)
	}
	if err := uninstallGNOMEShortcuts(context.Background(), true); err == nil {
		t.Fatal("unattended uninstall ignored missing dconf")
	}
}

func TestUnattendedUninstallRejectsInvalidGNOMEShortcutList(t *testing.T) {
	log := fakeDconf(t, "not-a-list")
	if err := uninstallGNOMEShortcuts(context.Background(), true); err == nil {
		t.Fatal("unattended uninstall ignored invalid dconf output")
	}
	if got := dconfCalls(t, log); len(got) != 1 || got[0] != "read "+gnomeShortcutListKey {
		t.Fatalf("unexpected dconf calls: %v", got)
	}
}

func TestFinishGNOMEShortcuts(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		ready, checkError, canceled, allBusy bool
	}{
		{name: "extension not ready"},
		{name: "availability check fails", ready: true, checkError: true},
		{name: "one free shortcut", ready: true},
		{name: "both occupied", ready: true, allBusy: true},
		{name: "uninstall cancels", ready: true, canceled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := testSessionBus(t)
			if _, err := conn.RequestName(gnomeShell, dbus.NameFlagDoNotQueue); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("XDG_CONFIG_HOME", dir)
			t.Setenv("XDG_DATA_HOME", dir)
			t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
			t.Setenv("KDE_FULL_SESSION", "")
			var probes atomic.Int32
			methods := map[string]interface{}{
				"setLayout": func(_ uint32) (bool, *dbus.Error) {
					probes.Add(1)
					if !tc.ready {
						return false, dbus.NewError("test.NotReady", nil)
					}
					return false, nil
				},
				"ShortcutAvailable": func(binding string) (bool, *dbus.Error) {
					if binding == "<Control>2" && tc.checkError {
						return false, dbus.NewError("test.CheckFailed", nil)
					}
					return binding == "<Control>1" && !tc.allBusy, nil
				},
			}
			if err := conn.ExportMethodTable(methods, ctlrSourcePath, ctlrSourceInterface); err != nil {
				t.Fatal(err)
			}
			log := fakeDconf(t, "@as []")
			if err := setGNOMEShortcutsPending(true); err != nil {
				t.Fatal(err)
			}
			if tc.canceled {
				if err := removeAutostart(false); err != nil {
					t.Fatal(err)
				}
			}
			timeout := 2 * time.Second
			if !tc.ready {
				timeout = 100 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			wantErr := !tc.ready || tc.checkError
			if err := finishGNOMEShortcuts(ctx); (err != nil) != wantErr {
				t.Fatalf("finish setup: %v; want error: %t", err, wantErr)
			}
			path, err := gnomeShortcutsPendingPath()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); (wantErr && err != nil) || (!wantErr && !os.IsNotExist(err)) {
				t.Fatalf("pending marker: %v; want present: %t", err, wantErr)
			}
			calls := strings.Join(dconfCalls(t, log), "\n")
			wantWrite := !wantErr && !tc.allBusy && !tc.canceled
			if strings.Contains(calls, "write "+gnomeShortcutListKey+" ['"+gnomeShortcutPath(0)+"']") != wantWrite ||
				strings.Contains(calls, "write "+gnomeShortcutPath(1)) || (!wantWrite && strings.Contains(calls, "write ")) {
				t.Fatalf("unexpected dconf calls: %s", calls)
			}
			if !wantErr {
				before := probes.Load()
				if err := finishGNOMEShortcuts(ctx); err != nil || probes.Load() != before || (tc.canceled && before != 0) {
					t.Fatalf("unexpected retry: %v, probes before=%d after=%d", err, before, probes.Load())
				}
			}
		})
	}
}

func TestInstallOffersRestartOnlyAfterSuccess(t *testing.T) {
	failure := errors.New("cannot write file")
	for _, tc := range []struct {
		name                     string
		prepareErr, autostartErr error
		want                     string
	}{
		{name: "deferred request fails", prepareErr: failure, want: "prepare"},
		{name: "autostart fails", autostartErr: failure, want: "prepare,autostart"},
		{name: "success", want: "prepare,autostart,restart"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			prepareErr, autostartErr := install(func() (func(), error) {
				calls = append(calls, "prepare")
				return func() { calls = append(calls, "restart") }, tc.prepareErr
			}, func() error {
				calls = append(calls, "autostart")
				return tc.autostartErr
			})
			if prepareErr != tc.prepareErr || autostartErr != tc.autostartErr || strings.Join(calls, ",") != tc.want {
				t.Fatalf("install: prepare=%v, autostart=%v, calls=%v; want %s", prepareErr, autostartErr, calls, tc.want)
			}
		})
	}
}

func TestUninstallKDEShortcuts(t *testing.T) {
	conn := testSessionBus(t)
	if _, err := conn.RequestName("org.kde.kglobalaccel", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	registered := map[string][]int32{kdeShortcutID(0)[0]: {0x04000000 | '1'}, kdeShortcutID(1)[0]: nil}
	var unregistered []string
	methods := map[string]interface{}{
		"unregister": func(component, unique string) (bool, *dbus.Error) {
			mu.Lock()
			defer mu.Unlock()
			_, deleted := registered[component]
			if deleted && unique == "_launch" {
				unregistered = append(unregistered, component+" "+unique)
			} else {
				return false, nil
			}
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
	if err := uninstallKDEShortcuts(false); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	mu.Lock()
	got := strings.Join(unregistered, ",")
	mu.Unlock()
	if got != "ctlr-layout-1.desktop _launch,ctlr-layout-2.desktop _launch" {
		t.Fatalf("unregistered %q; want both ctlr actions", got)
	}
	for _, path := range paths {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", path, err)
		}
	}
	if err := uninstallKDEShortcuts(false); err != nil {
		t.Fatalf("second uninstall: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(unregistered) != 2 {
		t.Fatalf("second uninstall removed another action: %q", unregistered)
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
	if err := uninstallKDEShortcuts(false); err != nil {
		t.Fatalf("uninstall outside KDE: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file not removed outside KDE: %v", err)
	}
	if err := uninstallKDEShortcuts(false); err != nil {
		t.Fatalf("second uninstall outside KDE: %v", err)
	}
}
