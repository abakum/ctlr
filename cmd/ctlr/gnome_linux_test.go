package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestGNOMEX11FallbackUntilExtensionResponds(t *testing.T) {
	conn := testSessionBus(t)
	if _, err := conn.RequestName(gnomeShell, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("DISPLAY", ":99")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("WAYLAND_SOCKET", "")
	for name, script := range map[string]string{
		"gsettings": "#!/bin/sh\nprintf \"[('xkb', 'us'), ('xkb', 'ru+phonetic')]\\n\"\n",
		"setxkbmap": "#!/bin/sh\nif [ \"$*\" = '-verbose 4 -query' ]; then printf 'layout: us\\n'; else printf '%s' \"$*\" > \"$X11_TEST_MARKER\"; fi\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	marker := filepath.Join(dir, "x11-called")
	t.Setenv("X11_TEST_MARKER", marker)
	previous, previousMethod := switchLayoutFunc, switchMethod
	switchLayoutFunc = nil
	t.Cleanup(func() { switchLayoutFunc, switchMethod = previous, previousMethod })
	if err := switchLayout(1); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != "-layout ru -variant phonetic" {
		t.Fatalf("X11 fallback args = %q, %v", got, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if err := switchLayout(1); err == nil || !strings.Contains(err.Error(), "Wayland") {
		t.Fatalf("fallback on Wayland: %v", err)
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	var reject atomic.Bool
	methods := map[string]interface{}{
		"List": func() (string, *dbus.Error) { return "us, ru+phonetic", nil },
		"Set":  func(id string) (bool, string, *dbus.Error) { return id == "us" && !reject.Load(), "test", nil },
		"Get":  func() (string, *dbus.Error) { return "us", nil },
	}
	if err := conn.ExportMethodTable(methods, ctlrSourcePath, ctlrSourceInterface); err != nil {
		t.Fatal(err)
	}
	if err := switchLayout(0); err != nil || switchMethod != "GNOME input source extension" {
		t.Fatalf("extension did not take over: %v (method %q)", err, switchMethod)
	}
	reject.Store(true)
	if err := switchLayout(0); err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("unexpected result after extension refusal: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("X11 fallback was invoked: %v", err)
	}
}

func TestSelectGNOMESource(t *testing.T) {
	for _, tc := range []struct {
		name, list, active, want, failure string
		configured                        []string
		group                             uint
		reject                            bool
	}{
		{name: "configured order", configured: []string{"ru", "us", "de"}, list: "us, de, ru", want: "ru", active: "ru"},
		{name: "reordered", configured: []string{"us", "ru"}, list: "ru, us", want: "us", active: "us"},
		{name: "variant", configured: []string{"ru", "us+dvorak"}, list: "us+dvorak, ru", group: 1, want: "us+dvorak", active: "us+dvorak"},
		{name: "absent position", configured: []string{"ru"}, group: 1, failure: "position 2"},
		{name: "absent ID", configured: []string{"ru"}, list: "us", failure: "missing or ambiguous"},
		{name: "duplicate configured ID", configured: []string{"ru", "ru"}, list: "ru", failure: "missing or ambiguous"},
		{name: "duplicate runtime ID", configured: []string{"ru"}, list: "ru, ru", failure: "missing or ambiguous"},
		{name: "rejected", configured: []string{"ru"}, list: "ru", want: "ru", reject: true, failure: "rejected"},
		{name: "not activated", configured: []string{"ru"}, list: "ru, us", want: "ru", active: "us", failure: "instead of"},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			conn := testSessionBus(t)
			var sent atomic.Value
			methods := map[string]interface{}{
				"List": func() (string, *dbus.Error) { return tc.list, nil },
				"Set":  func(id string) (bool, string, *dbus.Error) { sent.Store(id); return !tc.reject, "test", nil },
				"Get":  func() (string, *dbus.Error) { return tc.active, nil },
			}
			if err := conn.ExportMethodTable(methods, gnomeSourcePath, gnomeSourceInterface); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			api := gnomeSourceAPI{conn.Object(conn.Names()[0], gnomeSourcePath), gnomeSourceInterface}
			available, err := api.list(ctx)
			if err != nil {
				t.Fatal(err)
			}
			err = selectGNOMESource(ctx, api, tc.configured, available, tc.group)
			if (tc.failure == "" && err != nil) || (tc.failure != "" && (err == nil || !strings.Contains(err.Error(), tc.failure))) {
				t.Fatalf("error = %v, want %q", err, tc.failure)
			}
			got, _ := sent.Load().(string)
			if got != tc.want {
				t.Fatalf("Set(%q), want %q", got, tc.want)
			}
		})
	}
}

func TestPrepareGNOMEExtension(t *testing.T) {
	for _, tc := range []struct {
		name, version, action, failure                             string
		state                                                      float64
		thirdReady, bundledReady, disabled, consent, notDiscovered bool
		installedOnDisk                                            bool
	}{
		{name: "third-party working", thirdReady: true},
		{name: "both working", thirdReady: true, bundledReady: true},
		{name: "bundled working", bundledReady: true},
		{name: "install", version: "43.9", consent: true, action: "Install and enable"},
		{name: "install GNOME 45", version: "45.0", consent: true, action: "Install and enable"},
		{name: "install GNOME 48", version: "48.0", consent: true, action: "Install and enable"},
		{name: "decline install", version: "43.9", action: "Install and enable", failure: "not confirmed"},
		{name: "needs fresh session", version: "43.9", consent: true, action: "Install and enable", notDiscovered: true, failure: "gnome-session-quit --logout"},
		{name: "already installed but not discovered", version: "43.9", installedOnDisk: true, failure: "gnome-session-quit --logout"},
		{name: "unsupported Shell", version: "46.0", failure: "supports GNOME Shell 43, 45, and 48"},
		{name: "enable", state: 2, consent: true, action: "Enable"},
		{name: "decline enable", state: 2, action: "Enable", failure: "not confirmed"},
		{name: "incompatible", state: 4, failure: "run ctlr uninstall, then ctlr install"},
		{name: "broken", state: 3, failure: "state 3"},
		{name: "user extensions off", disabled: true, failure: "UserExtensionsEnabled '<true>'"},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			conn := testSessionBus(t)
			dir := t.TempDir()
			t.Setenv("XDG_DATA_HOME", dir)
			if tc.installedOnDisk {
				if err := os.MkdirAll(filepath.Join(dir, "gnome-shell", "extensions", gnomeExtensionID), 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", dir)
			marker := filepath.Join(dir, "installed")
			t.Setenv("CTLR_TEST_INSTALL_MARKER", marker)
			if err := os.WriteFile(filepath.Join(dir, "gnome-extensions"), []byte("#!/bin/sh\n[ \"$#\" = 2 ] && [ \"$1\" = install ] && [ -s \"$2\" ] && printf installed > \"$CTLR_TEST_INSTALL_MARKER\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			var ready atomic.Bool
			ready.Store(tc.bundledReady)
			var enabled atomic.Bool
			var prompt string
			export := func(path dbus.ObjectPath, iface string, methods map[string]interface{}) {
				t.Helper()
				if err := conn.ExportMethodTable(methods, path, iface); err != nil {
					t.Fatal(err)
				}
			}
			export(gnomeSourcePath, gnomeSourceInterface, map[string]interface{}{
				"List": func() (string, *dbus.Error) {
					if !tc.thirdReady {
						return "", dbus.NewError("test.NotReady", nil)
					}
					return "ru, us", nil
				},
			})
			export(ctlrSourcePath, ctlrSourceInterface, map[string]interface{}{
				"List": func() (string, *dbus.Error) {
					if !ready.Load() {
						return "", dbus.NewError("test.NotReady", nil)
					}
					return "ru, us", nil
				},
			})
			export(gnomeExtensionPath, "org.freedesktop.DBus.Properties", map[string]interface{}{
				"Get": func(_, property string) (dbus.Variant, *dbus.Error) {
					if property == "ShellVersion" {
						return dbus.MakeVariant(tc.version), nil
					}
					return dbus.MakeVariant(!tc.disabled), nil
				},
			})
			export(gnomeExtensionPath, gnomeExtensionService, map[string]interface{}{
				"GetExtensionInfo": func(_ string) (map[string]dbus.Variant, *dbus.Error) {
					info := make(map[string]dbus.Variant)
					if tc.state != 0 {
						info["state"] = dbus.MakeVariant(tc.state)
					}
					return info, nil
				},
				"EnableExtension": func(id string) (bool, *dbus.Error) {
					if id != gnomeExtensionID {
						return false, dbus.NewError("test.WrongUUID", nil)
					}
					enabled.Store(true)
					ready.Store(!tc.notDiscovered)
					return !tc.notDiscovered, nil
				},
			})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			name := conn.Names()[0]
			thirdParty := gnomeSourceAPI{conn.Object(name, gnomeSourcePath), gnomeSourceInterface}
			bundled := gnomeSourceAPI{conn.Object(name, ctlrSourcePath), ctlrSourceInterface}
			if tc.thirdReady || tc.bundledReady {
				want := ctlrSourceInterface
				if tc.thirdReady {
					want = gnomeSourceInterface
				}
				if api, _, err := findGNOMEAPI(ctx, thirdParty, bundled); err != nil || api.iface != want {
					t.Fatalf("selected API = %q, err = %v; want %q", api.iface, err, want)
				}
			}
			err := prepareGNOMEExtension(ctx, thirdParty, bundled, conn.Object(name, gnomeExtensionPath), func(action string) bool { prompt = action; return tc.consent })
			if (tc.failure == "" && err != nil) || (tc.failure != "" && (err == nil || !strings.Contains(err.Error(), tc.failure))) {
				t.Fatalf("error = %v, want %q", err, tc.failure)
			}
			if prompt != tc.action || enabled.Load() != tc.consent {
				t.Fatalf("prompt = %q, want %q; enable called = %v", prompt, tc.action, enabled.Load())
			}
			_, statErr := os.Stat(marker)
			if (statErr == nil) != (tc.consent && tc.state == 0) {
				t.Fatalf("local installer marker: %v", statErr)
			}
		})
	}
}

func TestGNOMEBundle(t *testing.T) {
	for _, version := range []string{"43", "45", "48"} {
		t.Run(version, func(t *testing.T) { assertGNOMEBundle(t, version) })
	}
}

func assertGNOMEBundle(t *testing.T, version string) {
	t.Helper()
	var data bytes.Buffer
	if err := writeGNOMEBundle(zip.NewWriter(&data), version); err != nil {
		t.Fatal(err)
	}
	bundle, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.File) != 2 || bundle.File[0].Name != "metadata.json" || bundle.File[1].Name != "extension.js" {
		t.Fatal("unexpected bundle entries")
	}
	metadata, err := bundle.Open("metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	defer metadata.Close()
	var meta struct {
		UUID     string   `json:"uuid"`
		Versions []string `json:"shell-version"`
	}
	if err := json.NewDecoder(metadata).Decode(&meta); err != nil {
		t.Fatal(err)
	}
	if meta.UUID != gnomeExtensionID || len(meta.Versions) != 1 || meta.Versions[0] != version {
		t.Fatalf("unexpected metadata: %+v", meta)
	}
	script, err := bundle.Open("extension.js")
	if err != nil {
		t.Fatal(err)
	}
	defer script.Close()
	source := new(bytes.Buffer)
	if _, err := source.ReadFrom(script); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(source.String(), "export default class") != (version != "43") {
		t.Fatalf("wrong script format for GNOME %s", version)
	}
}

func TestUninstallGNOMEExtension(t *testing.T) {
	for _, mode := range []string{"absent", "undiscovered", "loaded", "system"} {
		t.Run(mode, func(t *testing.T) {
			conn := testSessionBus(t)
			if _, err := conn.RequestName(gnomeShell, dbus.NameFlagDoNotQueue); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_DATA_HOME", t.TempDir())
			dir, err := gnomeExtensionDir()
			if err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(filepath.Dir(dir), "input-source-dbus-interface@raiden_fumo")
			if err := os.MkdirAll(other, 0700); err != nil {
				t.Fatal(err)
			}
			if mode != "absent" {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			var calls atomic.Int32
			methods := map[string]interface{}{
				"GetExtensionInfo": func(uuid string) (map[string]dbus.Variant, *dbus.Error) {
					if uuid != gnomeExtensionID {
						return nil, dbus.NewError("test.WrongUUID", nil)
					}
					info := make(map[string]dbus.Variant)
					if mode == "loaded" || mode == "system" {
						kind := 2.0
						if mode == "system" {
							kind = 1.0
						}
						info["type"] = dbus.MakeVariant(kind)
						info["path"] = dbus.MakeVariant(dir)
					}
					return info, nil
				},
				"UninstallExtension": func(uuid string) (bool, *dbus.Error) {
					calls.Add(1)
					return uuid == gnomeExtensionID && os.Remove(dir) == nil, nil
				},
			}
			if err := conn.ExportMethodTable(methods, gnomeExtensionPath, gnomeExtensionService); err != nil {
				t.Fatal(err)
			}
			if err := uninstallGNOMEExtension(); (err != nil) != (mode == "system") {
				t.Fatalf("uninstall: %v", err)
			}
			if (calls.Load() == 1) != (mode == "loaded") {
				t.Fatalf("unexpected uninstall calls: %d", calls.Load())
			}
			if _, err := os.Stat(dir); (mode == "system" && err != nil) || (mode != "system" && !os.IsNotExist(err)) {
				t.Fatalf("unexpected ctlr directory status: %v", err)
			}
			if _, err := os.Stat(other); err != nil {
				t.Fatalf("third-party extension was touched: %v", err)
			}
		})
	}
}
