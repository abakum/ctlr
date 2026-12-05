package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/godbus/dbus/v5"
)

var (
	// GSettings prints a GVariant string array. Accept plain engine IDs only;
	// do not guess when an entry uses unsupported syntax or escaping.
	ibusEngineID = regexp.MustCompile(`^['"]([A-Za-z0-9_][A-Za-z0-9_:+./@-]*)['"]$`)
	xkbName      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)

	errIBusSourceMissing = errors.New("no IBus engine configured at the requested position")
)

func inputSourceDesktop() (kde, gnome bool) {
	kde = strings.EqualFold(os.Getenv("KDE_FULL_SESSION"), "true")
	for _, key := range []string{"XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION"} {
		for _, desktop := range strings.Split(strings.ToLower(os.Getenv(key)), ":") {
			kde = kde || strings.HasPrefix(desktop, "kde") || strings.HasPrefix(desktop, "plasma")
			gnome = gnome || strings.Contains(desktop, "gnome")
		}
	}
	return kde, gnome
}

func desktopManagesInputSources() bool {
	if kde, gnome := inputSourceDesktop(); kde || gnome {
		return true
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return false
	}
	defer conn.Close()
	for _, service := range []string{"org.gnome.Shell", "org.kde.keyboard"} {
		var owned bool
		if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, service).Store(&owned); err == nil && owned {
			return true
		}
	}
	return false
}

func parseIBusPreloadEngines(output string) ([]string, error) {
	list := strings.TrimSpace(output)
	list = strings.TrimSpace(strings.TrimPrefix(list, "@as "))
	if len(list) < 2 || list[0] != '[' || list[len(list)-1] != ']' {
		return nil, fmt.Errorf("invalid IBus preload-engines list")
	}
	list = strings.TrimSpace(list[1 : len(list)-1])
	if list == "" {
		return nil, nil
	}
	entries := strings.Split(list, ",")
	for i, entry := range entries {
		match := ibusEngineID.FindStringSubmatch(strings.TrimSpace(entry))
		if match == nil || match[0][0] != match[0][len(match[0])-1] {
			return nil, fmt.Errorf("invalid IBus preload-engines entry at position %d", i+1)
		}
		entries[i] = match[1]
	}
	return entries, nil
}

func switchLayoutIBus(group uint) error {
	if desktopManagesInputSources() {
		return fmt.Errorf("standalone IBus configuration is not used on KDE or GNOME")
	}
	output, err := exec.Command("gsettings", "get", "org.freedesktop.ibus.general", "preload-engines").Output()
	if err != nil {
		return fmt.Errorf("read IBus preload-engines: %w", err)
	}
	engines, err := parseIBusPreloadEngines(string(output))
	if err != nil {
		return err
	}
	if len(engines) == 0 {
		return fmt.Errorf("no engines configured in IBus preload-engines")
	}
	if group >= uint(len(engines)) {
		// A stale configuration without a running IBus must not block X11.
		if err := exec.Command("ibus", "engine").Run(); err != nil {
			return fmt.Errorf("query current IBus engine: %w", err)
		}
		return errIBusSourceMissing
	}
	if err := exec.Command("ibus", "engine", engines[group]).Run(); err != nil {
		return fmt.Errorf("ibus engine %s: %w", engines[group], err)
	}
	return nil
}

type xkbSource struct {
	layout  string
	variant string
}

func parseXKBQuery(output string) ([]xkbSource, error) {
	query := strings.ToLower(output)
	if strings.Contains(query, "use defaults:") || strings.Contains(query, "couldn't interpret _xkb_rules_names") {
		return nil, fmt.Errorf("the X server did not report its configured XKB layouts")
	}
	var layouts, variants string
	var haveLayout, haveVariant bool
	for _, line := range strings.Split(output, "\n") {
		key, value, _ := strings.Cut(line, ":")
		switch strings.TrimSpace(key) {
		case "layout":
			if haveLayout {
				return nil, fmt.Errorf("multiple layout fields in setxkbmap query")
			}
			layouts, haveLayout = strings.TrimSpace(value), true
		case "variant":
			if haveVariant {
				return nil, fmt.Errorf("multiple variant fields in setxkbmap query")
			}
			variants, haveVariant = strings.TrimSpace(value), true
		}
	}
	if !haveLayout || layouts == "" {
		return nil, fmt.Errorf("no configured layouts in setxkbmap query")
	}
	layoutList := strings.Split(layouts, ",")
	variantList := strings.Split(variants, ",")
	if len(variantList) > len(layoutList) {
		return nil, fmt.Errorf("more XKB variants than layouts")
	}
	sources := make([]xkbSource, len(layoutList))
	for i, layout := range layoutList {
		source := &sources[i]
		source.layout = strings.TrimSpace(layout)
		if i < len(variantList) {
			source.variant = strings.TrimSpace(variantList[i])
		}
		if !xkbName.MatchString(source.layout) || (source.variant != "" && !xkbName.MatchString(source.variant)) {
			return nil, fmt.Errorf("invalid XKB layout or variant at position %d", i+1)
		}
	}
	return sources, nil
}

var xkbSnapshot []xkbSource

func xkbInputSources(ctx context.Context) ([]xkbSource, error) {
	output, err := queryXKB(ctx, xkbSnapshot != nil)
	if err != nil {
		return nil, err
	}
	if xkbSnapshot != nil {
		return xkbSnapshot, nil
	}
	return parseXKBQuery(output)
}

func isWaylandSession() bool {
	return strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") || os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("WAYLAND_SOCKET") != ""
}

func queryXKB(ctx context.Context, cached bool) (string, error) {
	if isWaylandSession() {
		return "", fmt.Errorf("setxkbmap is not used on Wayland")
	}
	if os.Getenv("DISPLAY") == "" {
		return "", fmt.Errorf("DISPLAY is not set")
	}
	if cached {
		return "", nil
	}
	cmd := exec.CommandContext(ctx, "setxkbmap", "-verbose", "4", "-query")
	cmd.WaitDelay = inputSourceWaitDelay
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	output, err := cmd.CombinedOutput()
	query := strings.ToLower(string(output))
	if strings.Contains(query, "xwayland") {
		return "", fmt.Errorf("setxkbmap is not used on Xwayland")
	}
	if err != nil {
		return "", fmt.Errorf("query X11 layout: %w", err)
	}
	return string(output), nil
}

func switchLayoutSetxkbmap(group uint) error {
	sources, err := xkbInputSources(context.Background())
	if err != nil {
		return err
	}
	if group >= uint(len(sources)) {
		return fmt.Errorf("no X11 layout configured at position %d", group+1)
	}
	source := sources[group]
	if err := exec.Command("setxkbmap", "-layout", source.layout, "-variant", source.variant).Run(); err != nil {
		return fmt.Errorf("setxkbmap layout %q variant %q: %w", source.layout, source.variant, err)
	}
	// The successful replacement removed the original group list from the server.
	xkbSnapshot = sources
	return nil
}
