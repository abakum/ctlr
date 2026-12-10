package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestParseIBusPreloadEngines(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   []string
	}{
		{"@as []\n", nil},
		{`['xkb:ca:multix:fra', 'xkb:ca:fr:fra', 'mozc-jp']`, []string{"xkb:ca:multix:fra", "xkb:ca:fr:fra", "mozc-jp"}},
		{`["mozc-jp", 'xkb:ca:fr:fra']`, []string{"mozc-jp", "xkb:ca:fr:fra"}},
	} {
		got, err := parseIBusPreloadEngines(tc.output)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseIBusPreloadEngines(%q) = %v, %v; want %v", tc.output, got, err, tc.want)
		}
	}
	for _, output := range []string{`['xkb:de::ger', '', 'mozc-jp']`, `['xkb:de::ger", 'mozc-jp']`, `['-x']`, `'mozc-jp'`} {
		if _, err := parseIBusPreloadEngines(output); err == nil {
			t.Errorf("accepted invalid list %q", output)
		}
	}
}

func TestParseXKBQuery(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   []xkbSource
	}{
		{"rules: evdev\nlayout: ca,ca,de\nvariant: ,multix,\n", []xkbSource{{"ca", ""}, {"ca", "multix"}, {"de", ""}}},
		{"layout: de,fr\nvariant: nodeadkeys\n", []xkbSource{{"de", "nodeadkeys"}, {"fr", ""}}},
		{"layout: fr\n", []xkbSource{{"fr", ""}}},
	} {
		got, err := parseXKBQuery(tc.output)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("parseXKBQuery(%q) = %v, %v; want %v", tc.output, got, err, tc.want)
		}
	}
	for _, output := range []string{"variant: foo", "layout: de,,fr", "layout: de\nlayout: fr", "layout: de\nvariant: ,oss", "layout: de\nvariant: -foo", "layout: de+fr", "Use defaults:\nlayout: us,ru"} {
		if _, err := parseXKBQuery(output); err == nil {
			t.Errorf("accepted invalid XKB query %q", output)
		}
	}
}

func TestXKBSwapCommand(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{"layout: us,ru", "setxkbmap -layout 'ru,us' -variant '' -option ''"},
		{"layout: us,ru,de\nvariant: intl,,nodeadkeys", "setxkbmap -layout 'ru,us,de' -variant ',intl,nodeadkeys' -option ''"},
		{"layout: us,us,de", ""},
		{"layout: us", ""},
	} {
		sources, err := parseXKBQuery(tc.query)
		if err != nil {
			t.Fatal(err)
		}
		if got := xkbSwapCommand(tc.query, sources); got != tc.want {
			t.Errorf("hint for %q = %q; want %q", tc.query, got, tc.want)
		}
	}
}

func TestSwitchLayoutIBus(t *testing.T) {
	logPath := linuxInputTestCommands(t)
	for _, name := range []string{"XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION", "KDE_FULL_SESSION"} {
		t.Setenv(name, "")
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/ctlr-test-bus")
	linuxInputTestCommand(t, "gsettings", `
[ "$*" = 'get org.freedesktop.ibus.general preload-engines' ] || exit 1
printf '%s\n' "$TEST_ENGINES"
`)
	linuxInputTestCommand(t, "ibus", `
[ "$1" = engine ] || exit 1
[ "$#" != 2 ] || printf '%s\n' "$2" >> "$TEST_COMMAND_LOG"
`)
	t.Setenv("TEST_ENGINES", `['xkb:ca:multix:fra', 'xkb:ca:fr:fra', 'mozc-jp']`)
	for _, group := range []uint{0, 1} {
		if err := switchLayoutIBus(group); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TEST_ENGINES", `['xkb:ca:fr:fra', 'xkb:ca:multix:fra']`)
	if err := switchLayoutIBus(0); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_ENGINES", `['xkb:ca:fr:fra']`)
	if err := switchLayoutIBus(1); !errors.Is(err, errIBusSourceMissing) {
		t.Fatalf("missing second engine: %v", err)
	}
	for _, desktop := range []string{"ubuntu:GNOME", "KDE", "plasmawayland"} {
		t.Setenv("XDG_CURRENT_DESKTOP", desktop)
		if err := switchLayoutIBus(0); err == nil || !strings.Contains(err.Error(), "not used on KDE or GNOME") {
			t.Errorf("desktop %q: %v", desktop, err)
		}
	}
	assertLinuxInputCommandLog(t, logPath, "xkb:ca:multix:fra\nxkb:ca:fr:fra\nxkb:ca:fr:fra\n")
}

func TestSwitchLayoutSetxkbmap(t *testing.T) {
	logPath := linuxInputTestCommands(t)
	t.Setenv("DISPLAY", ":99")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("WAYLAND_SOCKET", "")
	t.Cleanup(func() { xkbSnapshot = nil })
	linuxInputTestCommand(t, "setxkbmap", `
case "$*" in
    '-verbose 4 -query')
        printf 'query\n' >> "$TEST_COMMAND_LOG"
        printf '%s\n' "$TEST_QUERY"
        printf '%s\n' "$TEST_QUERY_WARNING" >&2
        ;;
    *)
        [ "$#" = 4 ] && [ "$1" = -layout ] && [ "$3" = -variant ] || exit 1
        printf '%s:%s\n' "$2" "$4" >> "$TEST_COMMAND_LOG"
        ;;
esac
`)
	t.Setenv("TEST_QUERY", "layout: ca,ca,de\nvariant: ,multix,nodeadkeys")
	t.Setenv("TEST_QUERY_WARNING", "WARNING: Running setxkbmap against an XWayland server")
	if err := switchLayoutSetxkbmap(0); err == nil || !strings.Contains(err.Error(), "Xwayland") {
		t.Fatalf("Xwayland display: %v", err)
	}
	t.Setenv("TEST_QUERY_WARNING", "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if err := switchLayoutSetxkbmap(0); err == nil || !strings.Contains(err.Error(), "Wayland") {
		t.Fatalf("Wayland session: %v", err)
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	if err := switchLayoutSetxkbmap(0); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_QUERY", "layout: ca") // setxkbmap has replaced the server map.
	for _, group := range []uint{1, 0} {
		if err := switchLayoutSetxkbmap(group); err != nil {
			t.Fatal(err)
		}
	}
	xkbSnapshot = nil // Simulate restarting from a single-layout server map.
	if err := switchLayoutSetxkbmap(1); err == nil || !strings.Contains(err.Error(), "position 2") {
		t.Fatalf("missing second layout: %v", err)
	}
	assertLinuxInputCommandLog(t, logPath, "query\nquery\nca:\nca:multix\nca:\nquery\n")
}

func testSessionBus(t *testing.T) *dbus.Conn {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon unavailable")
	}
	processCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	cmd := exec.CommandContext(processCtx, daemon, "--session", "--nofork", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})
	address, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))
	conn := inputSourceLabelBus(processCtx)
	if conn == nil {
		t.Fatal("connect to test session bus")
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestInputSourceLabelsKDE(t *testing.T) {
	conn := testSessionBus(t)
	const service = "org.kde.keyboard"
	if _, err := conn.RequestName(service, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	const iface = "org.kde.KeyboardLayouts"
	path := dbus.ObjectPath("/Layouts")
	getLayoutsList := func() ([]struct{ Short, Display, Long string }, *dbus.Error) {
		return []struct{ Short, Display, Long string }{{"ca", "", "French (Canada)"}, {"ca", "alt", ""}, {"us", "", "English (US)"}}, nil
	}
	if err := conn.ExportMethodTable(map[string]interface{}{"getLayoutsList": getLayoutsList}, path, iface); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME") // KDE must still win.
	linuxInputTestCommands(t)
	t.Setenv("DISPLAY", ":99")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("WAYLAND_SOCKET", "")
	linuxInputTestCommand(t, "setxkbmap", `
printf 'unexpected XKB query\n' >> "$TEST_COMMAND_LOG"
exit 1
`)
	linuxInputTestCommand(t, "kcmshell5", `
printf 'unexpected KDE settings launch\n' >> "$TEST_COMMAND_LOG"
exit 1
`)
	for _, install := range []bool{false, true} {
		if got, hint := inputSourceLabels(install); got != [2]string{"French (Canada)", "alt"} || hint != "kcmshell5 kcm_keyboard" {
			t.Fatalf("install=%v: unexpected KDE labels %q or hint %q", install, got, hint)
		}
	}
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if got, hint := inputSourceLabels(false); got != [2]string{"French (Canada)", "alt"} || hint != "" {
		t.Fatalf("unexpected Wayland hint %q", hint)
	}
	if log, err := os.ReadFile(os.Getenv("TEST_COMMAND_LOG")); !os.IsNotExist(err) {
		t.Fatalf("unexpected command execution: %q, %v", log, err)
	}
}

func TestKDESwapCommand(t *testing.T) {
	linuxInputTestCommands(t)
	t.Setenv("DISPLAY", ":99")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("WAYLAND_SOCKET", "")
	layouts := []kdeLayoutNames{{ShortName: "ca"}, {ShortName: "ca", DisplayName: "alt"}}
	if got := kdeSwapCommand(layouts); got != "" {
		t.Fatalf("hint without KDE settings executable = %q", got)
	}
	linuxInputTestCommand(t, "kcmshell5", `exit 1`)
	linuxInputTestCommand(t, "kcmshell6", `exit 1`)
	if got := kdeSwapCommand(layouts); got != "kcmshell6 kcm_keyboard" {
		t.Fatalf("preferred KDE settings command = %q", got)
	}
	for _, count := range []int{0, 1} {
		if got := kdeSwapCommand(layouts[:count]); got != "" {
			t.Fatalf("hint for %d layouts = %q", count, got)
		}
	}
	for _, env := range []struct{ name, value string }{
		{"XDG_SESSION_TYPE", "wayland"},
		{"WAYLAND_DISPLAY", "wayland-0"},
		{"WAYLAND_SOCKET", "3"},
		{"DISPLAY", ""},
	} {
		t.Run(env.name, func(t *testing.T) {
			t.Setenv(env.name, env.value)
			if got := kdeSwapCommand(layouts); got != "" {
				t.Fatalf("hint with %s=%q = %q", env.name, env.value, got)
			}
		})
	}
}

func TestInputSourceLabelsFallbacks(t *testing.T) {
	logPath := linuxInputTestCommands(t)
	for _, name := range []string{"XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION", "KDE_FULL_SESSION", "WAYLAND_DISPLAY", "WAYLAND_SOCKET"} {
		t.Setenv(name, "")
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/ctlr-test-bus")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("DISPLAY", ":99")
	linuxInputTestCommand(t, "gsettings", `
case "$*" in
    'get org.gnome.desktop.input-sources sources') printf 'gnome\n' >> "$TEST_COMMAND_LOG"; printf '%s\n' "$TEST_GNOME" ;;
    'get org.freedesktop.ibus.general preload-engines') printf 'ibus config\n' >> "$TEST_COMMAND_LOG"; printf '%s\n' "$TEST_ENGINES" ;;
    *) exit 1 ;;
esac
`)
	linuxInputTestCommand(t, "ibus", `
[ "$*" = 'engine' ] || exit 1
printf 'ibus query\n' >> "$TEST_COMMAND_LOG"
[ "$TEST_IBUS_ACTIVE" = 'yes' ]
`)
	linuxInputTestCommand(t, "setxkbmap", `
[ "$*" = '-verbose 4 -query' ] || exit 1
printf 'xkb query\n' >> "$TEST_COMMAND_LOG"
printf '%s\n' "$TEST_QUERY"
`)
	check := func(want [2]string, hints ...string) {
		t.Helper()
		got, hint := inputSourceLabels(true)
		if got != want {
			t.Fatalf("inputSourceLabels() = %q; want %q", got, want)
		}
		wantHint := ""
		if len(hints) > 0 {
			wantHint = hints[0]
		}
		if hint != wantHint {
			t.Fatalf("swap hint = %q; want %q", hint, wantHint)
		}
	}
	t.Setenv("TEST_ENGINES", `['xkb:ca:fr:fra']`)
	t.Setenv("TEST_IBUS_ACTIVE", "yes")
	t.Setenv("TEST_QUERY", "layout: us,us\nvariant: ,dvorak")
	t.Setenv("XDG_CURRENT_DESKTOP", "ubuntu:GNOME")
	t.Setenv("TEST_GNOME", `[('ibus', 'mozc-jp'), ("xkb", "us+dvorak"), ('xkb', 'ca')]`)
	check([2]string{"mozc-jp", "us+dvorak"}, `gsettings set org.gnome.desktop.input-sources sources "[('xkb', 'us+dvorak'), ('ibus', 'mozc-jp'), ('xkb', 'ca')]"`)
	t.Setenv("TEST_GNOME", `[('xkb', 'ru'), ('xkb', 'us')]`)
	check([2]string{"ru", "us"}, `gsettings set org.gnome.desktop.input-sources sources "[('xkb', 'us'), ('xkb', 'ru')]"`)
	t.Setenv("TEST_GNOME", `[('xkb', 'us')]`)
	check([2]string{"us", "Not configured"})
	t.Setenv("TEST_GNOME", `@a(ss) []`)
	check([2]string{"Not configured", "Not configured"})
	t.Setenv("TEST_GNOME", `[('xkb', 'us"), ('xkb', 'de')]`)
	check([2]string{})
	t.Setenv("XDG_CURRENT_DESKTOP", "plasmawayland")
	check([2]string{})
	t.Setenv("XDG_CURRENT_DESKTOP", "")
	check([2]string{"xkb:ca:fr:fra", "Not configured"})
	t.Setenv("TEST_IBUS_ACTIVE", "no")
	check([2]string{"us", "us+dvorak"}, "setxkbmap -layout 'us,us' -variant 'dvorak' -option ''")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	check([2]string{})
	assertLinuxInputCommandLog(t, logPath, "gnome\ngnome\ngnome\ngnome\ngnome\nibus config\nibus query\nibus config\nibus query\nxkb query\nibus config\nibus query\n")
}

func TestInputSourceLabelsBusTimeout(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "bus")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+dbus.EscapeBusAddressValue(socket))
	t.Setenv("KDE_FULL_SESSION", "true")
	started := time.Now()
	if got, _ := inputSourceLabels(false); got != [2]string{} {
		t.Fatalf("labels from unresponsive bus = %q; want unknown", got)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("unresponsive bus took %v; want bounded lookup", elapsed)
	}
}

func linuxInputTestCommands(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	logPath := filepath.Join(dir, "args")
	t.Setenv("TEST_COMMAND_LOG", logPath)
	return logPath
}

func linuxInputTestCommand(t *testing.T, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), name), []byte("#!/bin/sh\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
}

func assertLinuxInputCommandLog(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("command log = %q, %v; want %q", got, err, want)
	}
}
