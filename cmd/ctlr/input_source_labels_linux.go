package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const inputSourceWaitDelay = 50 * time.Millisecond

var gnomeSourceTuple = regexp.MustCompile(`^\(\s*['"](xkb|ibus)['"]\s*,\s*['"]([A-Za-z0-9_][A-Za-z0-9_:+./@-]*)['"]\s*\)`)

// KDE's Qt LayoutNames D-Bus signature is (sss), in this field order.
type kdeLayoutNames struct {
	ShortName   string
	DisplayName string
	LongName    string
}

// inputSourceLabelBus opens an existing local bus without autolaunch. Bound the
// socket dial and authentication as well as D-Bus calls.
func inputSourceLabelBus(ctx context.Context) *dbus.Conn {
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if address == "" || address == "autolaunch:" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			dir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
		}
		address = "unix:path=" + dbus.EscapeBusAddressValue(filepath.Join(dir, "bus"))
	}
	deadline, _ := ctx.Deadline()
	var dialer net.Dialer
	for _, addr := range strings.Split(address, ";") {
		keys, ok := strings.CutPrefix(addr, "unix:")
		if !ok {
			continue
		}
		for _, key := range strings.Split(keys, ",") {
			kind, value, _ := strings.Cut(key, "=")
			if kind != "path" && kind != "abstract" {
				continue
			}
			name, err := dbus.UnescapeBusAddressValue(value)
			if err != nil || name == "" {
				continue
			}
			if kind == "abstract" {
				name = "@" + name
			}
			socket, err := dialer.DialContext(ctx, "unix", name)
			if err != nil {
				continue
			}
			_ = socket.SetDeadline(deadline)
			conn, err := dbus.ConnectUnix(socket.(*net.UnixConn), dbus.WithContext(ctx))
			if err == nil {
				return conn
			}
			_ = socket.Close()
		}
	}
	return nil
}

func parseGNOMEInputSources(output string) ([]string, bool) {
	list := strings.TrimSpace(output)
	list = strings.TrimSpace(strings.TrimPrefix(list, "@a(ss) "))
	if len(list) < 2 || list[0] != '[' || list[len(list)-1] != ']' {
		return nil, false
	}
	list = strings.TrimSpace(list[1 : len(list)-1])
	var labels []string
	for list != "" {
		match := gnomeSourceTuple.FindStringSubmatchIndex(list)
		if match == nil || list[match[2]-1] != list[match[3]] || list[match[4]-1] != list[match[5]] {
			return nil, false
		}
		labels = append(labels, list[match[4]:match[5]])
		list = strings.TrimSpace(list[match[1]:])
		if list == "" {
			break
		}
		if list[0] != ',' {
			return nil, false
		}
		list = strings.TrimSpace(list[1:])
		if list == "" {
			return nil, false
		}
	}
	return labels, true
}

func inputSourceLabels() [2]string {
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()
	labelsFor := func(count int, label func(int) string) (labels [2]string) {
		for i := range labels {
			if i < count {
				labels[i] = label(i)
			} else {
				labels[i] = "Not configured"
			}
		}
		return labels
	}
	stringsFor := func(labels []string) [2]string {
		return labelsFor(len(labels), func(i int) string { return labels[i] })
	}
	command := func(name string, args ...string) ([]byte, error) {
		queryCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		cmd := exec.CommandContext(queryCtx, name, args...)
		cmd.WaitDelay = inputSourceWaitDelay
		return cmd.Output()
	}

	kde, gnome := inputSourceDesktop()
	busCtx, cancelBus := context.WithTimeout(ctx, 250*time.Millisecond)
	if conn := inputSourceLabelBus(busCtx); conn != nil {
		defer conn.Close()
		obj := conn.Object("org.kde.keyboard", "/Layouts")
		var layouts []kdeLayoutNames
		err := obj.CallWithContext(busCtx, "org.kde.KeyboardLayouts.getLayoutsList", dbus.FlagNoAutoStart).Store(&layouts)
		if err == nil {
			cancelBus()
			return labelsFor(len(layouts), func(i int) string {
				layout := layouts[i]
				for _, name := range [...]string{layout.LongName, layout.DisplayName, layout.ShortName} {
					if name = strings.TrimSpace(name); name != "" {
						return name
					}
				}
				return ""
			})
		}
		for _, desktop := range []struct {
			service string
			present *bool
		}{{"org.gnome.Shell", &gnome}, {"org.kde.keyboard", &kde}} {
			if !*desktop.present {
				_ = conn.BusObject().CallWithContext(busCtx, "org.freedesktop.DBus.NameHasOwner", 0, desktop.service).Store(desktop.present)
			}
		}
	}
	cancelBus()
	if gnome {
		// The configured order is the best safe approximation: Shell can filter
		// unavailable sources at runtime, and its Eval API may be disabled.
		if output, err := command("gsettings", "get", "org.gnome.desktop.input-sources", "sources"); err == nil {
			if sources, ok := parseGNOMEInputSources(string(output)); ok {
				return stringsFor(sources)
			}
		}
		return [2]string{}
	}
	if kde {
		return [2]string{}
	}
	if output, err := command("gsettings", "get", "org.freedesktop.ibus.general", "preload-engines"); err == nil {
		if engines, err := parseIBusPreloadEngines(string(output)); err == nil && len(engines) > 0 {
			if _, err := command("ibus", "engine"); err == nil {
				return stringsFor(engines)
			}
		}
	}
	if sources, err := xkbInputSources(ctx); err == nil {
		return labelsFor(len(sources), func(i int) string {
			source := sources[i]
			if source.variant != "" {
				return source.layout + "+" + source.variant
			}
			return source.layout
		})
	}
	return [2]string{}
}
