//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--probe-x11" {
		if err := probeX11Display(); err != nil {
			os.Exit(1)
		}
		return
	}
	nonInteractive, err := parseUnixLifecycleFlag(os.Args[1:])
	uninstalling := len(os.Args) > 1 && os.Args[1] == "uninstall"
	if err == nil && (nonInteractive || uninstalling) {
		if uninstalling {
			err = runUnixUninstall()
		} else {
			err = runUnattendedInstall()
		}
	}
	if err != nil {
		loge("%v", err)
		os.Exit(1)
	}
	if nonInteractive || uninstalling {
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--background" {
		startConsole(context.Background(), false)
		return
	}
	exe, err = resolveExe()
	version := versionInfo(exe)
	defer beginRun(os.Args[1:], version)()
	if err != nil {
		loge("%v", err)
		os.Exit(1)
	}
	fmt.Println(Description, version)

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--startup":
			if err := stopTask(); err != nil {
				loge("Cannot stop: %v", err)
			}
			go finishStartupInstall()
			startConsole(context.Background(), false)
			return
		case "install":
			prepareErr, autostartErr := install(func() (func(), error) { return prepareInstall(true) }, installAutostart)
			if prepareErr != nil {
				loge("Cannot prepare installation: %v", prepareErr)
				os.Exit(1)
			}
			if autostartErr != nil {
				loge("Cannot configure autostart: %v", autostartErr)
			}
			fallthrough
		case "start":
		case "stop":
			if err := stopTask(); err != nil {
				loge("Cannot stop: %v", err)
			}
			return
		case "console":
			if err := stopTask(); err != nil {
				loge("Cannot stop: %v", err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			startConsole(ctx, true)
			return
		}
	}

	printUsage()
	if err := stopTask(); err != nil {
		loge("Cannot stop: %v", err)
	}
	if err := startBackground(); err != nil {
		loge("%v", err)
		os.Exit(1)
	}

	fmt.Println("Started in the background.")
	printInputSourceLabels(inputSourceKeyNames(), len(os.Args) > 1 && os.Args[1] == "install")
}

func parseUnixLifecycleFlag(args []string) (bool, error) {
	const flag = "--non-interactive"
	for _, arg := range args {
		if arg == flag {
			if len(args) == 2 && args[1] == flag && (args[0] == "install" || args[0] == "uninstall") {
				return true, nil
			}
			return false, fmt.Errorf("use %s only as: ctlr install %s or ctlr uninstall %s", flag, flag, flag)
		}
	}
	return false, nil
}

func runUnattendedInstall() error {
	if os.Geteuid() == 0 || !desktopSession() {
		return errors.New("cannot install: rerun from your graphical session without sudo")
	}
	if err := resolveDesktopSession(); err != nil {
		return err
	}
	path, err := resolveExe()
	version := versionInfo(path)
	defer beginRun(os.Args[1:], version)()
	if err != nil {
		// Log before the deferred close; main reports other install errors.
		loge("%v", err)
		os.Exit(1)
	}
	exe = path
	fmt.Println(Description, version)
	return runUnixInstall(registerUnattendedInstall, checkBackgroundStart, stopInstalledTask, startBackground)
}

func runUnixUninstall() error {
	if os.Geteuid() == 0 || !desktopSession() {
		return errors.New("cannot uninstall: rerun from your graphical session without sudo")
	}
	path, err := resolveExe()
	if err != nil {
		return err
	}
	exe = path
	fmt.Println(Description, versionInfo(exe))
	return uninstallUnix(func() error { return removeAutostart(true) }, stopInstalledTask, removeRunLog, removeDefaultBindings)
}

func uninstallUnix(remove, stop func() error, clean ...func() error) error {
	if err := errors.Join(remove(), stop()); err != nil {
		return err
	}
	for _, cleanup := range clean {
		if err := cleanup(); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: %v\n", err)
		}
	}
	return nil
}

func runUnixInstall(register, probe, stop, start func() error) error {
	if err := register(); err != nil {
		return err
	}
	if err := probe(); err != nil {
		return fmt.Errorf("autostart is configured; the switcher was not started in this session: %w. Rerun ctlr install from your graphical terminal without sudo", err)
	}
	if err := stop(); err != nil {
		return fmt.Errorf("autostart is configured; the switcher was not restarted: %w", err)
	}
	if err := start(); err != nil {
		return fmt.Errorf("autostart is configured; the switcher was not started: %w", err)
	}
	fmt.Println("Started in the background.")
	return nil
}

func install(prepare func() (func(), error), autostart func() error) (prepareErr, autostartErr error) {
	afterInstall, err := prepare()
	if err != nil {
		return err, nil
	}
	if err := autostart(); err != nil {
		return nil, err
	}
	if afterInstall != nil {
		afterInstall()
	}
	return nil, nil
}

func printInputSourceLabels(keys [2]string, install bool) {
	labels, swapCommand := inputSourceLabels(install)
	if labels[0] == "" {
		labels[0] = "First input source"
	}
	if labels[1] == "" {
		labels[1] = "Second input source"
	}
	width := len(keys[0])
	if len(keys[1]) > width {
		width = len(keys[1])
	}
	for i, key := range keys {
		fmt.Printf("%-*s -> %s\n", width, key, labels[i])
	}
	if runtime.GOOS == "darwin" {
		fmt.Println("Open System Settings > Keyboard > Text Input > Edit,\nthen put the desired input sources in the first two positions.")
	}
	if swapCommand != "" {
		if strings.HasPrefix(swapCommand, "kcmshell") {
			fmt.Printf("To swap the first two input sources, open KDE Keyboard settings,\nreorder the first two entries in Layouts, then click Apply:\n  %s\n", swapCommand)
		} else if strings.HasPrefix(swapCommand, "setxkbmap ") {
			fmt.Printf("To swap the first two input sources for this X11 session, run:\n  %s\n", swapCommand)
		} else {
			fmt.Printf("To swap the first two input sources, run:\n  %s\n", swapCommand)
		}
	}
}
