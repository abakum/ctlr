package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const gnomeShortcutListKey = "/org/gnome/settings-daemon/plugins/media-keys/custom-keybindings"

const gnomeShortcutBase = gnomeShortcutListKey + "/"

var gnomeShortcutList = regexp.MustCompile(`^\[(?:'/[a-zA-Z0-9_/-]+/'(?:, '/[a-zA-Z0-9_/-]+/')*)?\]$`)

// gnomeShortcutPath is the dconf directory of the ctlr shortcut for a layout index.
func gnomeShortcutPath(index int) string {
	return fmt.Sprintf("%sctlr-layout-%d/", gnomeShortcutBase, index+1)
}

func dconfRun(ctx context.Context) func(args ...string) (string, error) {
	address := linuxSessionBusAddress()
	return func(args ...string) (string, error) {
		query, cancel := context.WithTimeout(ctx, gnomeRequestTimeout)
		defer cancel()
		cmd := exec.CommandContext(query, "dconf", args...)
		cmd.Env = append(cmd.Environ(), "DBUS_SESSION_BUS_ADDRESS="+address)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("dconf %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out)), nil
	}
}

// gnomeShortcutEntries returns the paths listed under gnomeShortcutListKey.
func gnomeShortcutEntries(output string) ([]string, bool) {
	output = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(output), "@as "))
	if output == "" || output == "()" {
		return nil, true
	}
	if !gnomeShortcutList.MatchString(output) {
		return nil, false
	}
	entries := strings.Split(output[1:len(output)-1], ", ")
	return entries, true
}

// gdbusBusArg prefers an explicit standard bus address over --session
// because the desktop's shortcut launcher may not inherit
// DBUS_SESSION_BUS_ADDRESS.
func gdbusBusArg() string {
	address := fmt.Sprintf("unix:path=/run/user/%d/bus", os.Getuid())
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == address {
		return "--address " + address
	}
	return "--session"
}

func installGNOMEShortcuts(ctx context.Context, api gnomeSourceAPI) error {
	return installGNOMEShortcutsAttempt(ctx, api, nil)
}

func installGNOMEShortcutsAttempt(ctx context.Context, api gnomeSourceAPI, attempt *installAttempt) error {
	const listKey = gnomeShortcutListKey
	run := dconfRun(ctx)
	output, err := run("read", listKey)
	if err != nil {
		return err
	}
	entries, ok := gnomeShortcutEntries(output)
	if !ok {
		return fmt.Errorf("unexpected GNOME shortcut list: %s", output)
	}
	current := "[" + strings.Join(entries, ", ") + "]"
	list := current[1 : len(current)-1]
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
	var available []int
	for i := 0; i < 2; i++ {
		binding := fmt.Sprintf("<Control>%d", i+1)
		path := gnomeShortcutPath(i)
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
			return fmt.Errorf("check GNOME shortcut %s: %w", binding, err)
		}
		if !free {
			fmt.Printf("GNOME: Ctrl+%d is already assigned; leaving it unchanged.\n", i+1)
			continue
		}
		available = append(available, i)
	}
	var created []*gnomeShortcutChange
	for _, i := range available {
		binding := fmt.Sprintf("<Control>%d", i+1)
		path := gnomeShortcutPath(i)
		command := fmt.Sprintf("gdbus call %s --dest %s --object-path %s --method %s.setLayout %d", gdbusBusArg(), gnomeShell, ctlrSourcePath, ctlrSourceInterface, i)
		var change *gnomeShortcutChange
		if attempt != nil {
			keys, err := run("list", path)
			if err != nil {
				return err
			}
			if keys != "" {
				fmt.Printf("GNOME: existing layout %d shortcut data is not registered; leaving it unchanged.\n", i+1)
				continue
			}
			change = &gnomeShortcutChange{path: path, settings: make(map[string]string), hadList: output != ""}
			created = append(created, change)
			attempt.undo(func() error { return change.rollback(dconfRun(context.Background())) })
		}
		for _, setting := range [][2]string{{"name", fmt.Sprintf("ctlr: layout %d", i+1)}, {"binding", binding}, {"command", command}} {
			value := "'" + setting[1] + "'"
			if _, err := run("write", path+setting[0], value); err != nil {
				attempt.keep(fmt.Sprintf("GNOME did not confirm writing %s%s", path, setting[0]))
				return err
			}
			if change != nil {
				change.settings[setting[0]] = value
			}
		}
		if list != "" {
			list += ", "
		}
		list += "'" + path + "'"
		installed[path] = strings.ToLower(binding)
	}
	if updated := "[" + list + "]"; updated != current {
		if attempt != nil {
			latest, err := run("read", listKey)
			if err != nil {
				return err
			}
			if latest != output {
				return errors.New("GNOME shortcut list changed during setup; retry installation")
			}
		}
		_, err = run("write", listKey, updated)
		if err == nil {
			for _, change := range created {
				change.listed = true
			}
			for i := 1; i <= 2; i++ {
				path := gnomeShortcutPath(i)
				if !strings.Contains(current, "'"+path+"'") && installed[path] != "" {
					fmt.Printf("GNOME: assigned Ctrl+%d to layout %d.\n", i, i)
				}
			}
		}
	}
	return err
}

type gnomeShortcutChange struct {
	path     string
	settings map[string]string
	hadList  bool
	listed   bool
}

func (c gnomeShortcutChange) rollback(run func(...string) (string, error)) error {
	// Do not remove a path another writer has populated or modified.
	keys, err := run("list", c.path)
	if err != nil {
		return err
	}
	if keys != "" {
		for _, key := range strings.Split(keys, "\n") {
			want, owned := c.settings[key]
			if !owned {
				return fmt.Errorf("leaving GNOME shortcut %s: found an untracked key %s", c.path, key)
			}
			if value, err := run("read", c.path+key); err != nil {
				return err
			} else if value != want {
				return fmt.Errorf("leaving GNOME shortcut %s: its %s changed", c.path, key)
			}
		}
	}
	output, err := run("read", gnomeShortcutListKey)
	if err != nil {
		return err
	}
	entries, ok := gnomeShortcutEntries(output)
	if !ok {
		return fmt.Errorf("unexpected GNOME shortcut list: %s", output)
	}
	entry := "'" + c.path + "'"
	if position := slices.Index(entries, entry); position != -1 {
		if !c.listed || keys == "" || len(strings.Split(keys, "\n")) != len(c.settings) || slices.Contains(entries[position+1:], entry) {
			return fmt.Errorf("leaving GNOME shortcut %s: cannot verify it is unchanged", c.path)
		}
		kept := slices.Delete(entries, position, position+1)
		switch {
		case len(kept) > 0:
			_, err = run("write", gnomeShortcutListKey, "["+strings.Join(kept, ", ")+"]")
		case c.hadList:
			_, err = run("write", gnomeShortcutListKey, "@as []")
		default:
			_, err = run("reset", gnomeShortcutListKey)
		}
		if err != nil {
			return err
		}
	}
	if keys != "" {
		for _, key := range strings.Split(keys, "\n") {
			// Reset only the keys we wrote, never the entire directory.
			if _, err := run("reset", c.path+key); err != nil {
				return err
			}
		}
	}
	return nil
}

func gnomeShortcutsPendingPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ctlr", "gnome-shortcuts-pending"), nil
}

func setGNOMEShortcutsPending(pending bool) error {
	return setGNOMEShortcutsPendingAttempt(pending, nil)
}

func setGNOMEShortcutsPendingAttempt(pending bool, attempt *installAttempt) error {
	path, err := gnomeShortcutsPendingPath()
	if err != nil {
		return err
	}
	if !pending {
		if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if attempt != nil {
		file, err := createInstallFile(path, "", 0600)
		attempt.undo(file.remove)
		return err
	}
	return os.WriteFile(path, nil, 0600)
}

func finishStartupInstall() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := finishGNOMEShortcuts(ctx); err != nil {
		loge("Cannot finish GNOME shortcut setup (will retry on next login): %v", err)
	}
}

func finishGNOMEShortcuts(ctx context.Context) error {
	if kde, _ := inputSourceDesktop(); kde {
		return nil
	}
	path, err := gnomeShortcutsPendingPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		return errors.New("cannot connect to the GNOME session bus")
	}
	defer conn.Close()
	api := gnomeSourceAPI{conn.Object(gnomeShell, ctlrSourcePath), ctlrSourceInterface}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		query, cancel := context.WithTimeout(ctx, gnomeRequestTimeout)
		err := api.probe(query)
		cancel()
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("GNOME extension did not become available: %w", err)
		case <-ticker.C:
		}
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := installGNOMEShortcuts(ctx, api); err != nil {
		return err
	}
	return setGNOMEShortcutsPending(false)
}

func uninstallGNOMEShortcuts(ctx context.Context, strict bool) error {
	if _, err := exec.LookPath("dconf"); err != nil {
		if strict {
			return err
		}
		return nil
	}
	run := dconfRun(ctx)
	output, err := run("read", gnomeShortcutListKey)
	if err != nil {
		if strict {
			return err
		}
		return nil
	}
	entries, ok := gnomeShortcutEntries(output)
	if !ok {
		if strict {
			return fmt.Errorf("unexpected GNOME shortcut list: %s", output)
		}
		return nil
	}
	ctlr := map[string]bool{gnomeShortcutPath(0): true, gnomeShortcutPath(1): true}
	var kept, removed []string
	for _, entry := range entries {
		if entry == "" {
			continue
		}
		if path := strings.Trim(entry, "'"); ctlr[path] {
			removed = append(removed, path)
		} else {
			kept = append(kept, entry)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	if strict {
		// Keep the list as a retry record until all shortcut data is gone.
		for _, path := range removed {
			if _, err := run("reset", "-f", path); err != nil {
				return err
			}
		}
	}
	if len(kept) == 0 {
		// dconf cannot infer the type of an empty array literal.
		_, err = run("reset", gnomeShortcutListKey)
	} else {
		_, err = run("write", gnomeShortcutListKey, "["+strings.Join(kept, ", ")+"]")
	}
	if err != nil {
		return err
	}
	var errs []error
	if !strict {
		for _, path := range removed {
			if _, err := run("reset", "-f", path); err != nil {
				errs = append(errs, err)
			}
		}
	}
	fmt.Printf("GNOME: removed %d ctlr layout shortcut(s).\n", len(removed))
	return errors.Join(errs...)
}

// kdeShortcutDir returns the user directory of command shortcuts for KGlobalAccel.
func kdeShortcutDir() (string, error) {
	dataDir := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataDir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dataDir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataDir, "kglobalaccel"), nil
}

// kdeShortcutID identifies the ctlr command shortcut for a layout index in KGlobalAccel.
func kdeShortcutID(index int) []string {
	name := fmt.Sprintf("ctlr: layout %d", index+1)
	file := fmt.Sprintf("ctlr-layout-%d.desktop", index+1)
	return []string{file, "_launch", name, name}
}

func installKDEShortcuts(attempt *installAttempt) error {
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
	const service = "org.kde.kglobalaccel"
	owner := service
	if attempt != nil {
		// The rollback reconnects with a fresh deadline; do not send it to a
		// replacement KDE service if the original owner has gone away.
		if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, service).Store(&owner); err != nil {
			return err
		}
	}
	accel := conn.Object(owner, "/kglobalaccel")
	for i := 0; i < 2; i++ {
		name := "Switch keyboard layout to " + layouts[i].Long
		id := []string{component, name, component, name}
		var keys []int32
		if err := accel.CallWithContext(ctx, "org.kde.KGlobalAccel.shortcut", 0, id).Store(&keys); err != nil {
			return fmt.Errorf("read KDE shortcut for %s: %w", layouts[i].Long, err)
		}
		key := int32(0x04000000 | ('1' + i)) // Qt::CTRL | Qt::Key_1/2.
		if err := installKDECommandShortcut(ctx, accel, i, key, id, keys, attempt); err != nil {
			return fmt.Errorf("install KDE Ctrl+%d: %w", i+1, err)
		}
	}
	return nil
}

func installKDECommandShortcut(ctx context.Context, accel dbus.BusObject, index int, key int32, nativeID []string, nativeKeys []int32, attempt *installAttempt) error {
	const iface = "org.kde.KGlobalAccel."
	id := kdeShortcutID(index)
	name := id[2]
	call := func(method string, args ...any) *dbus.Call {
		return accel.CallWithContext(ctx, iface+method, 0, args...)
	}
	var keys []int32
	if err := call("shortcut", id).Store(&keys); err != nil {
		return err
	}
	existing := len(keys) != 0
	if attempt != nil && !existing {
		var actions [][]string
		if err := call("allActionsForComponent", id).Store(&actions); err != nil {
			return err
		}
		for _, action := range actions {
			if len(action) >= 2 && action[0] == id[0] && action[1] == id[1] {
				existing = true // Includes registered actions with no binding.
				break
			}
		}
	}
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
	dir, err := kdeShortcutDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	path := filepath.Join(dir, id[0])
	entry := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=%s\nExec=gdbus call %s --dest org.kde.keyboard --object-path /Layouts --method org.kde.KeyboardLayouts.setLayout %d\nStartupNotify=false\n", name, gdbusBusArg(), index)
	var file *installFile
	rollbackFile := true
	if attempt != nil {
		file, err = createInstallFile(path, entry, 0644)
		attempt.undo(func() error {
			if rollbackFile {
				return file.remove()
			}
			return nil
		})
		if err != nil {
			return err
		}
	} else if previous, err := os.ReadFile(path); err != nil && !os.IsNotExist(err) {
		return err
	} else if string(previous) != entry {
		if err := os.WriteFile(path, []byte(entry), 0644); err != nil {
			return err
		}
	}
	if existing {
		return nil
	}
	if err := call("doRegister", id).Err; err != nil {
		rollbackFile = false
		attempt.keep(fmt.Sprintf("KDE action %s may still be registered", id[0]))
		return err
	}
	var expected []int32
	uncertain := false
	if file != nil {
		attempt.undo(func() error {
			rollbackFile = false
			if uncertain {
				return fmt.Errorf("leaving KDE action %s: could not confirm its binding", id[0])
			}
			if err := file.unchanged(); err != nil {
				return fmt.Errorf("leaving KDE action %s: %w", id[0], err)
			}
			if err := rollbackKDECommandShortcut(accel.Destination(), id, expected); err != nil {
				return err
			}
			rollbackFile = true
			return nil
		})
	} else {
		attempt.keep(fmt.Sprintf("leaving KDE action %s: its command file already existed", id[0]))
	}
	if !free {
		if err := call("setForeignShortcut", nativeID, []int32{}).Err; err != nil {
			attempt.keep(fmt.Sprintf("the native KDE Ctrl+%d assignment may have changed", index+1))
			return err
		}
	}
	// SetPresent | NoAutoloading activates the desktop action and replaces its empty binding.
	err = call("setShortcut", id, []int32{key}, uint32(2|4)).Store(&keys)
	uncertain = err != nil
	expected = keys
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
	if !free {
		attempt.keep(fmt.Sprintf("the previous native KDE Ctrl+%d assignment was removed", index+1))
	}
	fmt.Printf("KDE: assigned Ctrl+%d to %s (D-Bus command).\n", index+1, name)
	return nil
}

func rollbackKDECommandShortcut(owner string, id []string, expected []int32) error {
	ctx, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
	defer cancel()
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		return errors.New("cannot reconnect to KDE to undo the shortcut registration")
	}
	defer conn.Close()
	accel := conn.Object(owner, "/kglobalaccel")
	var current []int32
	if err := accel.CallWithContext(ctx, "org.kde.KGlobalAccel.shortcut", dbus.FlagNoAutoStart, id).Store(&current); err != nil {
		return err
	}
	if !slices.Equal(current, expected) {
		return fmt.Errorf("leaving KDE action %s: its binding changed", id[0])
	}
	return accel.CallWithContext(ctx, "org.kde.KGlobalAccel.unregister", dbus.FlagNoAutoStart, id[0], id[1]).Err
}

// uninstallKDEShortcuts unregisters the ctlr command shortcuts and removes their desktop files.
func uninstallKDEShortcuts(strict bool) error {
	dir, err := kdeShortcutDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*gnomeRequestTimeout)
	defer cancel()
	var errs []error
	var serviceAvailable bool
	if conn := inputSourceLabelBus(ctx); conn != nil {
		const service = "org.kde.kglobalaccel"
		var running bool
		if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, service).Store(&running); err != nil {
			errs = append(errs, fmt.Errorf("check KDE shortcut service: %w", err))
		} else if running {
			serviceAvailable = true
			accel := conn.Object(service, "/kglobalaccel")
			for i := 0; i < 2; i++ {
				id := kdeShortcutID(i)
				if err := accel.CallWithContext(ctx, "org.kde.KGlobalAccel.unregister", dbus.FlagNoAutoStart, id[0], id[1]).Err; err != nil {
					errs = append(errs, fmt.Errorf("unregister KDE layout %d: %w", i+1, err))
				}
			}
		}
		conn.Close()
	} else if strict {
		return errors.New("cannot connect to the KDE session bus")
	}
	if strict && len(errs) != 0 {
		return errors.Join(errs...)
	}
	for i := 0; i < 2; i++ {
		id := kdeShortcutID(i)
		path := filepath.Join(dir, id[0])
		if strict && !serviceAvailable {
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				return errors.New("cannot unregister ctlr shortcuts: KDE shortcut service is unavailable")
			}
			continue
		}
		err := os.Remove(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		fmt.Printf("KDE: removed shortcut file %s.\n", id[0])
	}
	return errors.Join(errs...)
}
