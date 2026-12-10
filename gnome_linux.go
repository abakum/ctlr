package main

import (
	"archive/zip"
	"bufio"
	"context"
	"embed"
	"encoding/json"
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
	"golang.org/x/sys/unix"
)

const (
	gnomeShell            = "org.gnome.Shell"
	gnomeExtensionID      = "ctlr@abakum.github.com"
	gnomeExtensionService = "org.gnome.Shell.Extensions"
	gnomeExtensionPath    = "/org/gnome/Shell"
	ctlrSourcePath        = "/io/github/abakum/ctlr/InputSources"
	ctlrSourceInterface   = "io.github.abakum.ctlr.InputSources"
	gnomeRequestTimeout   = 750 * time.Millisecond
	gnomeLogoutHint       = "GNOME Shell must load the extension in a new graphical session. If you can log in again locally, save your work, run `gnome-session-quit --logout`, and log back in. If you are connected over RDP, logging out will disconnect you and GNOME desktop sharing cannot log you back in. With GDM automatic login and verified backup access, schedule a reboot instead. Restarting GDM also disconnects RDP and may start an Xorg session instead of Wayland."
)

var displayManagerUnit = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]*\.service$`)

//go:embed gnome-extension/metadata.json gnome-extension/extension*.js
var gnomeBundle embed.FS

type gnomeSourceAPI struct {
	obj   dbus.BusObject
	iface string
}

func detectGNOME(ctx context.Context) (bool, error) {
	_, expected := inputSourceDesktop()
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		if expected {
			return true, errors.New("cannot reach the GNOME session bus; run ctlr as your desktop user in the active graphical session")
		}
		return false, nil
	}
	defer conn.Close()
	var owned bool
	err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, gnomeShell).Store(&owned)
	if expected && (err != nil || !owned) {
		return true, errors.New("GNOME Shell is not reachable; run ctlr as your desktop user in the active graphical session")
	}
	return owned, nil
}

func configuredGNOMESources(ctx context.Context) ([]gnomeInputSource, error) {
	cmd := exec.CommandContext(ctx, "gsettings", "get", "org.gnome.desktop.input-sources", "sources")
	cmd.WaitDelay = inputSourceWaitDelay
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("read GNOME input sources: %w", err)
	}
	sources, ok := parseGNOMEInputSources(string(out))
	if !ok {
		return nil, errors.New("invalid GNOME input source configuration")
	}
	return sources, nil
}

func (api gnomeSourceAPI) probe(ctx context.Context) error {
	var selected bool
	if err := api.obj.CallWithContext(ctx, api.iface+".setLayout", dbus.FlagNoAutoStart, ^uint32(0)).Store(&selected); err != nil {
		return err
	}
	if selected {
		return errors.New("GNOME extension accepted an invalid layout index")
	}
	return nil
}

func switchLayoutGNOME(group uint) error {
	if group > uint(^uint32(0)) {
		return fmt.Errorf("GNOME input source index %d is out of range", group)
	}
	ctx, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
	defer cancel()
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		return errors.New("cannot reach the GNOME session bus")
	}
	defer conn.Close()
	bundled := gnomeSourceAPI{conn.Object(gnomeShell, ctlrSourcePath), ctlrSourceInterface}
	var selected bool
	err := bundled.obj.CallWithContext(ctx, bundled.iface+".setLayout", dbus.FlagNoAutoStart, uint32(group)).Store(&selected)
	if err == nil {
		if !selected {
			return fmt.Errorf("GNOME rejected input source index %d", group)
		}
		if switchMethod != "GNOME input source extension" {
			switchMethod = "GNOME input source extension"
			logSwitchMethod()
		}
		return nil
	}
	var busErr dbus.Error
	if !errors.As(err, &busErr) {
		return fmt.Errorf("select GNOME input source index %d: %w", group, err)
	}
	switch busErr.Name {
	case "org.freedesktop.DBus.Error.UnknownMethod", "org.freedesktop.DBus.Error.UnknownObject",
		"org.freedesktop.DBus.Error.UnknownInterface", "org.freedesktop.DBus.Error.NameHasNoOwner", "org.freedesktop.DBus.Error.ServiceUnknown":
	default:
		return fmt.Errorf("select GNOME input source index %d: %w", group, err)
	}
	fallbackCtx, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
	defer cancel()
	sources, fallbackErr := configuredGNOMESources(fallbackCtx)
	if fallbackErr == nil {
		fallbackErr = switchGNOMEX11Fallback(fallbackCtx, sources, group)
	}
	if fallbackErr != nil {
		return fmt.Errorf("GNOME input source extension unavailable; run ctlr install: %w (X11 fallback: %v)", err, fallbackErr)
	}
	if switchMethod != "GNOME X11 fallback" {
		logo("Using X11 fallback; the GNOME indicator may not update. Run ctlr install to configure the extension.")
		switchMethod = "GNOME X11 fallback"
	}
	return nil
}

func switchGNOMEX11Fallback(ctx context.Context, sources []gnomeInputSource, group uint) error {
	if !strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "x11") {
		return errors.New("requires a GNOME X11 session")
	}
	if group >= uint(len(sources)) || sources[group].kind != "xkb" {
		return fmt.Errorf("no XKB source configured at position %d", group+1)
	}
	layout, variant, hasVariant := strings.Cut(sources[group].id, "+")
	if !xkbName.MatchString(layout) || (hasVariant && !xkbName.MatchString(variant)) {
		return fmt.Errorf("invalid XKB source %q", sources[group].id)
	}
	// Check for Xwayland without using the server's layout list as configuration.
	if _, err := queryXKB(ctx, false); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "setxkbmap", "-layout", layout, "-variant", variant)
	cmd.WaitDelay = inputSourceWaitDelay
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("setxkbmap layout %q variant %q: %w", layout, variant, err)
	}
	return nil
}

func prepareInstall(interactive bool) (func(), error) {
	return prepareInstallAttempt(interactive, nil)
}

func prepareInstallAttempt(interactive bool, attempt *installAttempt) (func(), error) {
	kde, _ := inputSourceDesktop()
	if kde {
		return nil, installKDEShortcuts(attempt)
	}
	ctx, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
	gnome, err := detectGNOME(ctx)
	cancel()
	if err != nil || !gnome {
		return nil, err
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		return nil, errors.New("cannot connect to the GNOME session bus")
	}
	defer conn.Close()
	bundled := gnomeSourceAPI{conn.Object(gnomeShell, ctlrSourcePath), ctlrSourceInterface}
	reload, err := prepareGNOMEExtension(ctx, bundled, conn.Object(gnomeShell, gnomeExtensionPath), attempt)
	if err != nil {
		return nil, err
	}
	if !reload {
		if err := installGNOMEShortcutsAttempt(ctx, bundled, attempt); err != nil {
			return nil, err
		}
		return nil, setGNOMEShortcutsPending(false)
	}
	if err := setGNOMEShortcutsPendingAttempt(true, attempt); err != nil {
		return nil, err
	}
	return func() {
		fmt.Println(gnomeLogoutHint)
		fmt.Println("Autostart is configured. Shortcuts will be checked after you log in again; no rerun is needed.")
		if !interactive {
			return
		}
		scheduled, restartErr := offerDisplayManagerRestart(context.Background(), bufio.NewReader(os.Stdin))
		if restartErr != nil {
			fmt.Printf("Cannot restart the display manager: %v\n", restartErr)
		}
		if scheduled {
			fmt.Println("Display manager restart scheduled; ctlr starts with the new session.")
		}
	}, nil
}

func offerDisplayManagerRestart(ctx context.Context, input *bufio.Reader) (bool, error) {
	if _, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS); err != nil {
		return false, nil
	}
	fmt.Println("This closes graphical sessions and terminates all sessions of your user, including RDP and SSH. Save your work. If remote, verify automatic login and backup access first.")
	fmt.Print("Restart the display manager now? [y/N] ")
	answer, err := input.ReadString('\n')
	answer = strings.TrimSpace(answer)
	if err != nil || (!strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes")) {
		return false, nil
	}
	cmd, err := displayManagerRestartCommand(ctx)
	if err != nil {
		return false, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return false, fmt.Errorf("schedule display manager restart: %w", err)
	}
	return true, nil
}

func displayManagerRestartCommand(ctx context.Context) (*exec.Cmd, error) {
	const alias = "display-manager.service"
	if err := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", alias).Run(); err != nil {
		return nil, fmt.Errorf("no active %s; start a new graphical session manually: %w", alias, err)
	}
	out, err := exec.CommandContext(ctx, "systemctl", "show", "--property=Id", "--value", alias).Output()
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", alias, err)
	}
	unit := strings.TrimSpace(string(out))
	if unit == alias || !displayManagerUnit.MatchString(unit) {
		return nil, fmt.Errorf("cannot resolve %s to a concrete service (got %q)", alias, unit)
	}
	// Use the invoking UID, not the root user of the transient service. Always
	// try to bring the display manager back even if logind reports an error.
	script := fmt.Sprintf("systemctl stop %s || exit; loginctl terminate-user %d; sleep 2; systemctl start %s", unit, os.Getuid(), unit)
	return exec.CommandContext(ctx, "sudo", "systemd-run", "--unit=restart", "--collect", "--on-active=5s", "/bin/bash", "-c", script), nil
}

// prepareGNOMEExtension makes the ctlr extension available. reload reports
// that GNOME Shell must load it in a new graphical session; the caller
// continues installing because shortcuts and autostart survive a restart.
func prepareGNOMEExtension(ctx context.Context, bundled gnomeSourceAPI, extensions dbus.BusObject, attempt *installAttempt) (reload bool, err error) {
	query, cancel := context.WithTimeout(ctx, gnomeRequestTimeout)
	probeErr := bundled.probe(query)
	cancel()
	if probeErr == nil {
		return false, nil
	}
	query, cancel = context.WithTimeout(ctx, gnomeRequestTimeout)
	defer cancel()
	var enabled dbus.Variant
	if err := extensions.CallWithContext(query, "org.freedesktop.DBus.Properties.Get", 0, gnomeExtensionService, "UserExtensionsEnabled").Store(&enabled); err != nil {
		return false, fmt.Errorf("check GNOME extension settings: %w", err)
	}
	allowed, ok := enabled.Value().(bool)
	if !ok {
		return false, fmt.Errorf("GNOME returned user extension status of type %T, expected boolean", enabled.Value())
	}
	if !allowed {
		return false, errors.New(`GNOME user extensions are disabled. Enable them in the Extensions app or run as your desktop user:
  gdbus call --session --dest org.gnome.Shell \
    --object-path /org/gnome/Shell \
    --method org.freedesktop.DBus.Properties.Set \
    org.gnome.Shell.Extensions UserExtensionsEnabled '<true>'
This may re-enable other previously enabled extensions. Then rerun ctlr install.`)
	}
	var info map[string]dbus.Variant
	if err := extensions.CallWithContext(query, gnomeExtensionService+".GetExtensionInfo", 0, gnomeExtensionID).Store(&info); err != nil {
		return false, fmt.Errorf("check GNOME extension status: %w", err)
	}
	newInstall := len(info) == 0
	dirPresent := false
	var major string
	if newInstall {
		var version dbus.Variant
		if err := extensions.CallWithContext(query, "org.freedesktop.DBus.Properties.Get", 0, gnomeExtensionService, "ShellVersion").Store(&version); err != nil {
			return false, fmt.Errorf("read GNOME Shell version: %w", err)
		}
		shellVersion, _ := version.Value().(string)
		major, _, _ = strings.Cut(shellVersion, ".")
		if major != "43" && major != "45" && major != "48" {
			return false, fmt.Errorf("the bundled extension supports GNOME Shell 43, 45, and 48, not %q", shellVersion)
		}
		dir, err := gnomeExtensionDir()
		if err != nil {
			return false, err
		}
		if _, err := os.Lstat(dir); err == nil {
			// Already on disk, but Shell has not loaded it yet.
			dirPresent = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("check local GNOME extension directory: %w", err)
		}
	} else {
		state, _ := info["state"].Value().(float64)
		if state == 4 { // OUT_OF_DATE.
			return false, errors.New("the installed ctlr extension is incompatible with this GNOME Shell; run ctlr uninstall, then ctlr install to select the matching bundle")
		}
		if state == 1 {
			return false, fmt.Errorf("the loaded ctlr extension lacks the current API; run ctlr uninstall, then ctlr install: %w", probeErr)
		}
		if state != 2 && state != 6 { // DISABLED or INITIALIZED in GNOME Shell 43.
			detail, _ := info["error"].Value().(string)
			return false, fmt.Errorf("installed GNOME extension API is unavailable (state %g, error %q); check the Extensions app: %w", state, detail, probeErr)
		}
	}
	cancel()
	if newInstall && !dirPresent {
		// The external installer does not return an identity for what it created.
		attempt.keep("the GNOME extension installer may have left a bundle on disk")
		if err := installGNOMEBundle(ctx, major); err != nil {
			return false, err
		}
	}
	query, cancel = context.WithTimeout(ctx, gnomeRequestTimeout)
	var success bool
	// Shell owns this shared state. Disabling the extension could undo an
	// earlier or concurrent enable rather than this attempt's change.
	attempt.keep("the GNOME extension's enablement may have changed")
	err = extensions.CallWithContext(query, gnomeExtensionService+".EnableExtension", 0, gnomeExtensionID).Store(&success)
	cancel()
	if err != nil || !success {
		if !newInstall {
			if err != nil {
				return false, fmt.Errorf("enable the ctlr GNOME extension: %w", err)
			}
			return false, errors.New("GNOME could not enable the ctlr extension; check the Extensions app")
		}
		// Shell does not know the freshly installed extension yet. Record it
		// in the enabled list so the next session loads it automatically.
		if listErr := setGNOMEExtensionEnabledOnDisk(ctx, true); listErr != nil {
			return false, fmt.Errorf("the ctlr GNOME extension was installed but could not be enabled: %w", listErr)
		}
		return true, nil
	}
	query, cancel = context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		if err := bundled.probe(query); err == nil {
			return false, nil
		} else {
			probeErr = err
		}
		select {
		case <-query.Done():
			return false, fmt.Errorf("GNOME input source extension did not become available: %w", probeErr)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func setGNOMEExtensionEnabledOnDisk(ctx context.Context, enable bool) error {
	const schema = "org.gnome.shell"
	keys := []string{"enabled-extensions"}
	if enable {
		// GNOME gives the disabled list priority over the enabled list.
		keys = append(keys, "disabled-extensions")
	}
	updates := make(map[string]string)
	for _, key := range keys {
		query, cancel := context.WithTimeout(ctx, gnomeRequestTimeout)
		out, err := exec.CommandContext(query, "gsettings", "get", schema, key).Output()
		cancel()
		if err != nil {
			return fmt.Errorf("gsettings get %s %s: %w", schema, key, err)
		}
		value := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "@as "))
		array, err := dbus.ParseVariant(value, dbus.SignatureOf([]string{}))
		entries, ok := array.Value().([]string)
		if err != nil || !ok || !strings.HasPrefix(value, "[") || !strings.HasSuffix(value, "]") {
			return fmt.Errorf("invalid GNOME %s list: %q", key, out)
		}
		hasID := slices.Contains(entries, gnomeExtensionID)
		wantID := enable && key == "enabled-extensions"
		if hasID == wantID {
			continue
		}
		if wantID {
			entries = append(entries, gnomeExtensionID)
		} else {
			entries = slices.DeleteFunc(entries, func(id string) bool { return id == gnomeExtensionID })
		}
		updates[key] = dbus.MakeVariant(entries).String()
	}
	for _, key := range keys {
		if value, ok := updates[key]; ok {
			query, cancel := context.WithTimeout(ctx, gnomeRequestTimeout)
			out, err := exec.CommandContext(query, "gsettings", "set", schema, key, value).CombinedOutput()
			cancel()
			if err != nil {
				return fmt.Errorf("gsettings set %s %s: %w: %s", schema, key, err, strings.TrimSpace(string(out)))
			}
		}
	}
	return nil
}

func gnomeExtensionDir() (string, error) {
	dataDir := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dataDir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("locate installed GNOME extension: %w", err)
		}
		dataDir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataDir, "gnome-shell", "extensions", gnomeExtensionID), nil
}

func uninstallGNOMEExtension() error {
	dir, err := gnomeExtensionDir()
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		return errors.New("cannot reach the session bus; rerun ctlr uninstall from the GNOME desktop")
	}
	defer conn.Close()
	var owned bool
	if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, gnomeShell).Store(&owned); err != nil {
		return err
	}
	if owned {
		obj := conn.Object(gnomeShell, gnomeExtensionPath)
		var info map[string]dbus.Variant
		if err := obj.CallWithContext(ctx, gnomeExtensionService+".GetExtensionInfo", 0, gnomeExtensionID).Store(&info); err != nil {
			return err
		}
		if len(info) != 0 {
			kind, _ := info["type"].Value().(float64)
			path, _ := info["path"].Value().(string)
			if kind != 2 || filepath.Clean(path) != dir {
				return fmt.Errorf("refusing to uninstall a GNOME extension outside the ctlr user directory %q", dir)
			}
			var removed bool
			if err := obj.CallWithContext(ctx, gnomeExtensionService+".UninstallExtension", 0, gnomeExtensionID).Store(&removed); err != nil {
				return err
			}
			if !removed {
				return errors.New("GNOME Shell refused to uninstall the ctlr extension")
			}
			return nil
		}
	}
	// The ZIP can be on disk before Shell discovers it.
	if err := setGNOMEExtensionEnabledOnDisk(ctx, false); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

func installGNOMEBundle(ctx context.Context, major string) error {
	dir, err := os.MkdirTemp("", "ctlr-gnome-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "ctlr.shell-extension.zip")
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	archive := zip.NewWriter(file)
	if err := writeGNOMEBundle(archive, major); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gnome-extensions", "install", path)
	cmd.WaitDelay = inputSourceWaitDelay
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("install local GNOME extension: %w: %s. If the extension is already installed: %s", err, strings.TrimSpace(string(out)), gnomeLogoutHint)
	}
	return nil
}

func writeGNOMEBundle(archive *zip.Writer, major string) error {
	for _, name := range []string{"metadata.json", "extension.js"} {
		source := name
		if name == "extension.js" && (major == "45" || major == "48") {
			source = "extension-45.js"
		}
		data, err := gnomeBundle.ReadFile("gnome-extension/" + source)
		if err != nil {
			return err
		}
		if name == "metadata.json" {
			var meta map[string]json.RawMessage
			if err := json.Unmarshal(data, &meta); err != nil {
				return err
			}
			meta["shell-version"], _ = json.Marshal([]string{major})
			data, err = json.Marshal(meta)
			if err != nil {
				return err
			}
		}
		entry, err := archive.Create(name)
		if err != nil {
			return err
		}
		if _, err := entry.Write(data); err != nil {
			return err
		}
	}
	return archive.Close()
}
