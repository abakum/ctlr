package main

import (
	"context"
	"fmt"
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

func linuxSessionBusAddress() string {
	address := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if address == "" || address == "autolaunch:" {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			dir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
		}
		address = "unix:path=" + dbus.EscapeBusAddressValue(filepath.Join(dir, "bus"))
	}
	return address
}

// inputSourceLabelBus opens an existing local bus without autolaunch. Bound the
// socket dial and authentication as well as D-Bus calls.
func inputSourceLabelBus(ctx context.Context) *dbus.Conn {
	deadline, _ := ctx.Deadline()
	if limit := time.Now().Add(gnomeRequestTimeout); deadline.IsZero() || limit.Before(deadline) {
		deadline = limit
	}
	dialer := net.Dialer{Deadline: deadline}
	for _, addr := range strings.Split(linuxSessionBusAddress(), ";") {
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
				_ = socket.SetDeadline(time.Time{})
				return conn
			}
			_ = socket.Close()
		}
	}
	return nil
}

type gnomeInputSource struct{ kind, id string }

func parseGNOMEInputSources(output string) ([]gnomeInputSource, bool) {
	list := strings.TrimSpace(output)
	list = strings.TrimSpace(strings.TrimPrefix(list, "@a(ss) "))
	if len(list) < 2 || list[0] != '[' || list[len(list)-1] != ']' {
		return nil, false
	}
	list = strings.TrimSpace(list[1 : len(list)-1])
	var sources []gnomeInputSource
	for list != "" {
		match := gnomeSourceTuple.FindStringSubmatchIndex(list)
		if match == nil || list[match[2]-1] != list[match[3]] || list[match[4]-1] != list[match[5]] {
			return nil, false
		}
		sources = append(sources, gnomeInputSource{list[match[2]:match[3]], list[match[4]:match[5]]})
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
	return sources, true
}

func gnomeSwapCommand(sources []gnomeInputSource) string {
	if len(sources) < 2 || sources[0] == sources[1] {
		return ""
	}
	// The parser only accepts shell-safe characters in source types and IDs.
	tuples := make([]string, len(sources))
	for i, source := range sources {
		tuples[i] = fmt.Sprintf("('%s', '%s')", source.kind, source.id)
	}
	tuples[0], tuples[1] = tuples[1], tuples[0]
	return `gsettings set org.gnome.desktop.input-sources sources "[` + strings.Join(tuples, ", ") + `]"`
}

func xkbSwapCommand(output string, sources []xkbSource) string {
	if len(sources) < 2 || sources[0] == sources[1] {
		return ""
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
	fields := make(map[string]string)
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch key = strings.TrimSpace(key); key {
		case "rules", "model", "options":
			if _, exists := fields[key]; exists {
				return ""
			}
			fields[key] = strings.TrimSpace(value)
		}
	}
	args := []string{"setxkbmap"}
	for _, key := range []string{"rules", "model"} {
		if value := fields[key]; value != "" {
			if !xkbName.MatchString(value) {
				return ""
			}
			args = append(args, "-"+key, quote(value))
		}
	}
	layouts, variants := make([]string, len(sources)), make([]string, len(sources))
	for i, source := range sources {
		layouts[i], variants[i] = source.layout, source.variant
	}
	layouts[0], layouts[1] = layouts[1], layouts[0]
	variants[0], variants[1] = variants[1], variants[0]
	args = append(args, "-layout", quote(strings.Join(layouts, ",")),
		"-variant", quote(strings.TrimRight(strings.Join(variants, ","), ",")), "-option", "''")
	if options := fields["options"]; options != "" {
		if strings.HasPrefix(options, "-") {
			return ""
		}
		args = append(args, "-option", quote(options))
	}
	return strings.Join(args, " ")
}

func kdeSwapCommand(layouts []kdeLayoutNames) string {
	if len(layouts) < 2 || isWaylandSession() || os.Getenv("DISPLAY") == "" {
		return ""
	}
	// kcm_keyboard owns layout ordering, variants and labels. Open the module
	// rather than replacing KDE's X11 keymap with a temporary setxkbmap order.
	for _, shell := range []string{"kcmshell6", "kcmshell5"} {
		if _, err := exec.LookPath(shell); err == nil {
			return shell + " kcm_keyboard"
		}
	}
	return ""
}

func inputSourceLabels(install bool) ([2]string, string) {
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
			}), kdeSwapCommand(layouts)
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
		queryCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		if sources, err := configuredGNOMESources(queryCtx); err == nil {
			return labelsFor(len(sources), func(i int) string { return sources[i].id }), gnomeSwapCommand(sources)
		}
		return [2]string{}, ""
	}
	if kde {
		return [2]string{}, ""
	}
	if output, err := command("gsettings", "get", "org.freedesktop.ibus.general", "preload-engines"); err == nil {
		if engines, err := parseIBusPreloadEngines(string(output)); err == nil && len(engines) > 0 {
			if _, err := command("ibus", "engine"); err == nil {
				return stringsFor(engines), ""
			}
		}
	}
	output, err := queryXKB(ctx, !install && xkbSnapshot != nil)
	if err != nil {
		return [2]string{}, ""
	}
	sources := xkbSnapshot
	if install || sources == nil {
		sources, err = parseXKBQuery(output)
	}
	if err == nil {
		var hint string
		if install {
			hint = xkbSwapCommand(output, sources)
		}
		return labelsFor(len(sources), func(i int) string {
			source := sources[i]
			if source.variant != "" {
				return source.layout + "+" + source.variant
			}
			return source.layout
		}), hint
	}
	return [2]string{}, ""
}
