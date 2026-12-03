package main

import (
	"context"
	"fmt"
	"os/exec"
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

func installKDEWaylandShortcuts() error {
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
		if len(keys) != 0 {
			fmt.Printf("KDE: %s already has a shortcut; leaving it unchanged.\n", layouts[i].Long)
			continue
		}
		key := int32(0x04000000 | ('1' + i)) // Qt::CTRL | Qt::Key_1/2.
		var free bool
		if err := accel.CallWithContext(ctx, iface+"isGlobalShortcutAvailable", 0, key, "").Store(&free); err != nil {
			return fmt.Errorf("check KDE Ctrl+%d: %w", i+1, err)
		}
		if !free {
			fmt.Printf("KDE: Ctrl+%d is already assigned; leaving it unchanged.\n", i+1)
			continue
		}
		if err := accel.CallWithContext(ctx, iface+"doRegister", 0, id).Err; err != nil {
			return fmt.Errorf("register KDE action for %s: %w", layouts[i].Long, err)
		}
		if err := accel.CallWithContext(ctx, iface+"setForeignShortcut", 0, id, []int32{key}).Err; err != nil {
			return fmt.Errorf("set KDE Ctrl+%d: %w", i+1, err)
		}
		if err := accel.CallWithContext(ctx, iface+"shortcut", 0, id).Store(&keys); err != nil {
			return fmt.Errorf("verify KDE Ctrl+%d: %w", i+1, err)
		}
		if len(keys) != 1 || keys[0] != key {
			return fmt.Errorf("KDE did not save Ctrl+%d for %s", i+1, layouts[i].Long)
		}
		changed = true
		fmt.Printf("KDE: assigned Ctrl+%d to %s.\n", i+1, layouts[i].Long)
	}
	if changed {
		return conn.Emit("/Layouts", "org.kde.keyboard.reloadConfig")
	}
	return nil
}
