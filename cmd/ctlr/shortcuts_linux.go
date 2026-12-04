package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/godbus/dbus/v5"
)

func installGNOMEWaylandShortcuts(ctx context.Context, api gnomeSourceAPI) error {
	const listKey = "/org/gnome/settings-daemon/plugins/media-keys/custom-keybindings"
	const base = listKey + "/"
	run := func(args ...string) (string, error) {
		query, cancel := context.WithTimeout(ctx, gnomeRequestTimeout)
		defer cancel()
		out, err := exec.CommandContext(query, "dconf", args...).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("dconf %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}
	current, err := run("read", listKey)
	if err != nil {
		return err
	}
	current = strings.TrimSpace(strings.TrimPrefix(current, "@as "))
	if current == "" {
		current = "[]"
	}
	if !regexp.MustCompile(`^\[(?:'/[a-zA-Z0-9_/-]+/'(?:, '/[a-zA-Z0-9_/-]+/')*)?\]$`).MatchString(current) {
		return fmt.Errorf("unexpected GNOME shortcut list: %s", current)
	}
	list := current[1 : len(current)-1]
	entries := strings.Split(list, ", ")
	occupied := make(map[string]bool)
	installed := make(map[string]string)
	for _, entry := range entries {
		if entry == "" {
			continue
		}
		binding, err := run("read", strings.Trim(entry, "'")+"binding")
		if err != nil {
			return err
		}
		binding = strings.ToLower(strings.Trim(binding, "'"))
		binding = strings.NewReplacer("<ctrl>", "<control>", "<primary>", "<control>").Replace(binding)
		occupied[binding] = true
		installed[strings.Trim(entry, "'")] = binding
	}
	for i := 0; i < 2; i++ {
		binding := fmt.Sprintf("<Control>%d", i+1)
		path := fmt.Sprintf("%sctlr-layout-%d/", base, i+1)
		if strings.Contains(list, "'"+path+"'") {
			fmt.Printf("GNOME: existing ctlr layout %d shortcut is %q; leaving it unchanged.\n", i+1, installed[path])
			continue
		}
		if occupied[strings.ToLower(binding)] {
			fmt.Printf("GNOME: Ctrl+%d is already assigned; leaving it unchanged.\n", i+1)
			continue
		}
		query, cancel := context.WithTimeout(ctx, gnomeRequestTimeout)
		var free bool
		err := api.obj.CallWithContext(query, api.iface+".ShortcutAvailable", dbus.FlagNoAutoStart, binding).Store(&free)
		cancel()
		if err != nil {
			return fmt.Errorf("check GNOME shortcut %s: %w (the updated bundled ctlr extension must be installed and loaded)", binding, err)
		}
		if !free {
			fmt.Printf("GNOME: Ctrl+%d is already assigned; leaving it unchanged.\n", i+1)
			continue
		}
		command := fmt.Sprintf("gdbus call --session --dest %s --object-path %s --method %s.setLayout %d", gnomeShell, ctlrSourcePath, ctlrSourceInterface, i)
		for _, setting := range [][2]string{{"name", fmt.Sprintf("ctlr: layout %d", i+1)}, {"binding", binding}, {"command", command}} {
			if _, err := run("write", path+setting[0], "'"+setting[1]+"'"); err != nil {
				return err
			}
		}
		if list != "" {
			list += ", "
		}
		list += "'" + path + "'"
		installed[path] = strings.ToLower(binding)
	}
	if updated := "[" + list + "]"; updated != current {
		_, err = run("write", listKey, updated)
		if err == nil {
			for i := 1; i <= 2; i++ {
				path := fmt.Sprintf("%sctlr-layout-%d/", base, i)
				if !strings.Contains(current, "'"+path+"'") && installed[path] != "" {
					fmt.Printf("GNOME: assigned Ctrl+%d to layout %d.\n", i, i)
				}
			}
		}
	}
	return err
}

func installKDEShortcuts() error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*gnomeRequestTimeout)
	defer cancel()
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		return fmt.Errorf("cannot connect to the KDE session bus")
	}
	defer conn.Close()
	var layouts []struct{ Short, Display, Long string }
	if err := conn.Object("org.kde.keyboard", "/Layouts").CallWithContext(ctx, "org.kde.KeyboardLayouts.getLayoutsList", dbus.FlagNoAutoStart).Store(&layouts); err != nil {
		return fmt.Errorf("list KDE keyboard layouts: %w", err)
	}
	if len(layouts) < 2 || layouts[0].Long == layouts[1].Long {
		return fmt.Errorf("KDE needs two distinct keyboard layouts for direct shortcuts")
	}
	const component = "KDE Keyboard Layout Switcher"
	const iface = "org.kde.KGlobalAccel."
	accel := conn.Object("org.kde.kglobalaccel", "/kglobalaccel")
	changed := false
	for i := 0; i < 2; i++ {
		name := "Switch keyboard layout to " + layouts[i].Long
		id := []string{component, name, component, name}
		var keys []int32
		if err := accel.CallWithContext(ctx, iface+"shortcut", 0, id).Store(&keys); err != nil {
			return fmt.Errorf("read KDE shortcut for %s: %w", layouts[i].Long, err)
		}
		key := int32(0x04000000 | ('1' + i)) // Qt::CTRL | Qt::Key_1/2.
		if err := installKDECommandShortcut(ctx, accel, i, key, id, keys, &changed); err != nil {
			return fmt.Errorf("install KDE Ctrl+%d: %w", i+1, err)
		}
	}
	if changed {
		fmt.Println("KDE: start a new graphical session to apply the shortcut changes.")
		scheduled, err := offerDisplayManagerRestart(context.Background(), bufio.NewReader(os.Stdin))
		if err != nil {
			fmt.Printf("KDE: %v\n", err)
		} else if scheduled {
			fmt.Println("KDE: display manager restart scheduled.")
		}
	}
	return nil
}

func installKDECommandShortcut(ctx context.Context, accel dbus.BusObject, index int, key int32, nativeID []string, nativeKeys []int32, changed *bool) error {
	const iface = "org.kde.KGlobalAccel."
	name := fmt.Sprintf("ctlr: layout %d", index+1)
	filename := fmt.Sprintf("ctlr-layout-%d.desktop", index+1)
	id := []string{filename, "_launch", name, name}
	call := func(method string, args ...any) *dbus.Call {
		return accel.CallWithContext(ctx, iface+method, 0, args...)
	}
	var keys []int32
	if err := call("shortcut", id).Store(&keys); err != nil {
		return err
	}
	existing := len(keys) != 0
	var free bool
	if !existing {
		if err := call("isGlobalShortcutAvailable", key, "").Store(&free); err != nil {
			return err
		}
		if !free && (len(nativeKeys) != 1 || nativeKeys[0] != key) {
			fmt.Printf("KDE: Ctrl+%d is already assigned; leaving it unchanged.\n", index+1)
			return nil
		}
	}
	dataDir := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataDir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dataDir = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(dataDir, "kglobalaccel")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	path := filepath.Join(dir, filename)
	busArg := "--session"
	// KDE's launcher may not inherit DBUS_SESSION_BUS_ADDRESS.
	address := fmt.Sprintf("unix:path=/run/user/%d/bus", os.Getuid())
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == address {
		busArg = "--address " + address
	}
	entry := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=%s\nExec=gdbus call %s --dest org.kde.keyboard --object-path /Layouts --method org.kde.KeyboardLayouts.setLayout %d\nStartupNotify=false\n", name, busArg, index)
	previous, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	if string(previous) != entry {
		if err := os.WriteFile(path, []byte(entry), 0644); err != nil {
			return err
		}
		*changed = true
	}
	if existing {
		return nil
	}
	if err := call("doRegister", id).Err; err != nil {
		return err
	}
	if !free {
		if err := call("setForeignShortcut", nativeID, []int32{}).Err; err != nil {
			return err
		}
	}
	// SetPresent | NoAutoloading activates the desktop action and replaces its empty binding.
	err := call("setShortcut", id, []int32{key}, uint32(2|4)).Store(&keys)
	if err == nil && (len(keys) != 1 || keys[0] != key) {
		err = fmt.Errorf("KDE did not assign the command shortcut")
	}
	if err != nil {
		if !free {
			rollback, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
			defer cancel()
			if restoreErr := accel.CallWithContext(rollback, iface+"setForeignShortcut", 0, nativeID, nativeKeys).Err; restoreErr != nil {
				return fmt.Errorf("%w; restoring the native KDE shortcut: %v", err, restoreErr)
			}
		}
		return err
	}
	fmt.Printf("KDE: assigned Ctrl+%d to %s (D-Bus command).\n", index+1, name)
	*changed = true
	return nil
}
