package main

import (
	"archive/zip"
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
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
	gnomeSourcePath       = "/raiden_fumo/InputSources"
	gnomeSourceInterface  = "raiden_fumo.InputSources"
	ctlrSourcePath        = "/io/github/abakum/ctlr/InputSources"
	ctlrSourceInterface   = "io.github.abakum.ctlr.InputSources"
	gnomeRequestTimeout   = 750 * time.Millisecond
	gnomeLogoutHint       = "Save your work and run `gnome-session-quit --logout` as your desktop user. Confirm the logout, log back in, and rerun ctlr install. Opening a new terminal is not enough."
)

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

func (api gnomeSourceAPI) list(ctx context.Context) ([]string, error) {
	var list string
	if err := api.obj.CallWithContext(ctx, api.iface+".List", dbus.FlagNoAutoStart).Store(&list); err != nil {
		return nil, err
	}
	if strings.TrimSpace(list) == "" {
		return nil, nil
	}
	sources := strings.Split(list, ",")
	for i := range sources {
		sources[i] = strings.TrimSpace(sources[i])
		if sources[i] == "" {
			return nil, errors.New("malformed list from the GNOME input source extension")
		}
	}
	return sources, nil
}

func findGNOMEAPI(ctx context.Context, thirdParty, bundled gnomeSourceAPI) (gnomeSourceAPI, []string, error) {
	probe, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	ids, err := thirdParty.list(probe)
	cancel()
	if err == nil {
		return thirdParty, ids, nil
	}
	ids, err = bundled.list(ctx)
	return bundled, ids, err
}

func selectGNOMESource(ctx context.Context, api gnomeSourceAPI, sources, available []string, group uint) error {
	if group >= uint(len(sources)) {
		return fmt.Errorf("no GNOME input source configured at position %d", group+1)
	}
	id := sources[group]
	for _, ids := range [][]string{sources, available} {
		count := 0
		for _, source := range ids {
			if source == id {
				count++
			}
		}
		if count != 1 {
			return fmt.Errorf("GNOME input source %q is missing or ambiguous", id)
		}
	}
	var selected bool
	var detail string
	if err := api.obj.CallWithContext(ctx, api.iface+".Set", dbus.FlagNoAutoStart, id).Store(&selected, &detail); err != nil {
		return fmt.Errorf("select GNOME input source %q: %w", id, err)
	}
	if !selected {
		return fmt.Errorf("GNOME rejected input source %q: %s", id, detail)
	}
	var active string
	if err := api.obj.CallWithContext(ctx, api.iface+".Get", dbus.FlagNoAutoStart).Store(&active); err != nil {
		return fmt.Errorf("verify GNOME input source %q: %w", id, err)
	}
	if active != id {
		return fmt.Errorf("GNOME reports %q active instead of %q", active, id)
	}
	return nil
}

func switchLayoutGNOME(group uint) error {
	ctx, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
	defer cancel()
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		return errors.New("cannot reach the GNOME session bus")
	}
	defer conn.Close()
	sources, err := configuredGNOMESources(ctx)
	if err != nil {
		return err
	}
	api, available, err := findGNOMEAPI(ctx, gnomeSourceAPI{conn.Object(gnomeShell, gnomeSourcePath), gnomeSourceInterface}, gnomeSourceAPI{conn.Object(gnomeShell, ctlrSourcePath), ctlrSourceInterface})
	if err != nil {
		fallbackCtx, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
		defer cancel()
		if fallbackErr := switchGNOMEX11Fallback(fallbackCtx, sources, group); fallbackErr != nil {
			return fmt.Errorf("GNOME input source extension unavailable; run ctlr install: %w (X11 fallback: %v)", err, fallbackErr)
		}
		if switchMethod != "GNOME X11 fallback" {
			log.Print("Using X11 fallback; the GNOME indicator may not update. Run ctlr install to configure the extension.")
			switchMethod = "GNOME X11 fallback"
		}
		return nil
	}
	ids := make([]string, len(sources))
	for i, source := range sources {
		ids[i] = source.id
	}
	if err := selectGNOMESource(ctx, api, ids, available, group); err != nil {
		return err
	}
	if switchMethod != "GNOME input source extension" {
		switchMethod = "GNOME input source extension"
		log.Printf("Layout switching method: %s", switchMethod)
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

func prepareInstall() error {
	ctx, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
	gnome, err := detectGNOME(ctx)
	cancel()
	if err != nil || !gnome {
		return err
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		return errors.New("cannot connect to the GNOME session bus")
	}
	defer conn.Close()
	return prepareGNOMEExtension(ctx, gnomeSourceAPI{conn.Object(gnomeShell, gnomeSourcePath), gnomeSourceInterface}, gnomeSourceAPI{conn.Object(gnomeShell, ctlrSourcePath), ctlrSourceInterface}, conn.Object(gnomeShell, gnomeExtensionPath), func(action string) bool {
		if _, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS); err != nil {
			return false
		}
		fmt.Printf("%s the ctlr GNOME extension? [y/N] ", action)
		response, err := bufio.NewReader(os.Stdin).ReadString('\n')
		response = strings.ToLower(strings.TrimSpace(response))
		return err == nil && (response == "y" || response == "yes")
	})
}

func prepareGNOMEExtension(ctx context.Context, thirdParty, bundled gnomeSourceAPI, extensions dbus.BusObject, confirm func(string) bool) error {
	query, cancel := context.WithTimeout(ctx, gnomeRequestTimeout)
	_, _, probeErr := findGNOMEAPI(query, thirdParty, bundled)
	cancel()
	if probeErr == nil {
		return nil
	}
	query, cancel = context.WithTimeout(ctx, gnomeRequestTimeout)
	defer cancel()
	var enabled dbus.Variant
	if err := extensions.CallWithContext(query, "org.freedesktop.DBus.Properties.Get", 0, gnomeExtensionService, "UserExtensionsEnabled").Store(&enabled); err != nil {
		return fmt.Errorf("check GNOME extension settings: %w", err)
	}
	allowed, ok := enabled.Value().(bool)
	if !ok {
		return fmt.Errorf("GNOME returned user extension status of type %T, expected boolean", enabled.Value())
	}
	if !allowed {
		return errors.New(`GNOME user extensions are disabled. Enable them in the Extensions app or run as your desktop user:
  gdbus call --session --dest org.gnome.Shell \
    --object-path /org/gnome/Shell \
    --method org.freedesktop.DBus.Properties.Set \
    org.gnome.Shell.Extensions UserExtensionsEnabled '<true>'
This may re-enable other previously enabled extensions. Then rerun ctlr install.`)
	}
	var info map[string]dbus.Variant
	if err := extensions.CallWithContext(query, gnomeExtensionService+".GetExtensionInfo", 0, gnomeExtensionID).Store(&info); err != nil {
		return fmt.Errorf("check GNOME extension status: %w", err)
	}
	newInstall := len(info) == 0
	action := "Enable"
	var major string
	if newInstall {
		var version dbus.Variant
		if err := extensions.CallWithContext(query, "org.freedesktop.DBus.Properties.Get", 0, gnomeExtensionService, "ShellVersion").Store(&version); err != nil {
			return fmt.Errorf("read GNOME Shell version: %w", err)
		}
		shellVersion, _ := version.Value().(string)
		major, _, _ = strings.Cut(shellVersion, ".")
		if major != "43" && major != "45" && major != "48" {
			return fmt.Errorf("the bundled extension supports GNOME Shell 43, 45, and 48, not %q; install and enable a compatible Input source D-Bus interface extension", shellVersion)
		}
		dir, err := gnomeExtensionDir()
		if err != nil {
			return err
		}
		if _, err := os.Lstat(dir); err == nil {
			return fmt.Errorf("the ctlr GNOME extension already exists at %q, but GNOME Shell has not loaded it. %s", dir, gnomeLogoutHint)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("check local GNOME extension directory: %w", err)
		}
		action = "Install and enable"
	} else {
		state, _ := info["state"].Value().(float64)
		if state == 4 { // OUT_OF_DATE.
			return errors.New("the installed ctlr extension is incompatible with this GNOME Shell; run ctlr uninstall, then ctlr install to select the matching bundle")
		}
		if state != 2 && state != 6 { // DISABLED or INITIALIZED in GNOME Shell 43.
			detail, _ := info["error"].Value().(string)
			return fmt.Errorf("installed GNOME extension API is unavailable (state %g, error %q); check the Extensions app: %w", state, detail, probeErr)
		}
	}
	cancel()
	if !confirm(action) {
		return errors.New("GNOME extension setup was not confirmed; rerun ctlr install in an interactive terminal")
	}
	if newInstall {
		if err := installGNOMEBundle(ctx, major); err != nil {
			return err
		}
	}
	query, cancel = context.WithTimeout(ctx, gnomeRequestTimeout)
	var success bool
	err := extensions.CallWithContext(query, gnomeExtensionService+".EnableExtension", 0, gnomeExtensionID).Store(&success)
	cancel()
	if err != nil || !success {
		if newInstall {
			return errors.New("the ctlr GNOME extension was installed but could not be enabled. " + gnomeLogoutHint)
		}
		if err != nil {
			return fmt.Errorf("enable the ctlr GNOME extension: %w", err)
		}
		return errors.New("GNOME could not enable the ctlr extension; check the Extensions app")
	}
	query, cancel = context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		if _, err := bundled.list(query); err == nil {
			return nil
		} else {
			probeErr = err
		}
		select {
		case <-query.Done():
			return fmt.Errorf("GNOME input source extension did not become available: %w", probeErr)
		case <-time.After(100 * time.Millisecond):
		}
	}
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
