//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	ps "github.com/mitchellh/go-ps"
	"golang.org/x/sys/windows"
)

const description = "ctlr Keyboard Layout Switcher"

func main() {
	args := os.Args[1:]
	err := run(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		var settingsErr hotkeySettingsError
		if errors.As(err, &settingsErr) {
			printManualSetup()
		}
	}
	if len(args) == 0 || (args[0] != "console" && args[0] != "--background" && args[0] != "--startup") {
		pauseConsole()
	}
	if err != nil {
		os.Exit(1)
	}
}

type hotkeySettingsError struct{ error }

func pauseConsole() {
	input, err := windows.GetStdHandle(windows.STD_INPUT_HANDLE)
	var mode uint32
	if err != nil || windows.GetConsoleMode(input, &mode) != nil {
		return
	}
	readInput := windows.NewLazySystemDLL("kernel32.dll").NewProc("ReadConsoleInputW")
	var record struct { // Win32 INPUT_RECORD, with only KEY_EVENT fields used.
		eventType uint16
		_         uint16
		keyDown   uint32
		_         [12]byte
	}
	var read uint32
	fmt.Print("Press Any Key to continue . . .")
	for {
		ok, _, _ := readInput.Call(uintptr(input), uintptr(unsafe.Pointer(&record)), 1, uintptr(unsafe.Pointer(&read)))
		if ok == 0 || (read == 1 && record.eventType == 1 && record.keyDown != 0) {
			break
		}
	}
	fmt.Println()
}

func run(args []string) error {
	var command string
	if len(args) > 0 {
		command = args[0]
	}
	if command == "--background" {
		return runSwitcher(false)
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("cannot locate executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	major, minor, build := windows.RtlGetNtVersionNumbers()
	fmt.Printf("%s %s %s Built with %s, Windows %d.%d.%d on %s\n",
		description, exe, strings.TrimSpace(VERSION), runtime.Version(), major, minor, build, runtime.GOARCH)

	stop := func() error {
		err := stopTask(filepath.Base(exe))
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) && !windows.GetCurrentProcessToken().IsElevated() {
			return fmt.Errorf("cannot stop the existing instance; run ctlr as administrator: %w", err)
		}
		return err
	}
	if command == "uninstall" {
		err, dialogErr := RemoveSwitcher(stop, func() error { return configureAutostart(exe, false) }, OpenHotkeySettings)
		fmt.Println("System keyboard shortcuts were left unchanged.")
		if err != nil {
			return fmt.Errorf("cannot complete ctlr removal: %w", err)
		}
		if dialogErr != nil {
			fmt.Fprintf(os.Stderr, "Warning: cannot open Advanced Key Settings: %v\n", dialogErr)
			fmt.Println("Open manually: " + HotkeySettingsCommand)
		}
		return nil
	}
	switch command {
	case "install":
		PrintActiveDirectHotkeys("before install")
	case "", "start", "console":
		PrintActiveDirectHotkeys("at startup")
	}
	if command == "install" {
		_, tips, err := ProfileLayouts(2)
		if err != nil {
			return hotkeySettingsError{fmt.Errorf("preflight: cannot read the layout order: %w", err)}
		}
		targets, err := LoadedLayouts(tips)
		if err != nil {
			return hotkeySettingsError{fmt.Errorf("preflight: cannot resolve the first two layouts: %w", err)}
		}
		results, err := Install(tips, [2]uintptr{targets[0], targets[1]})
		if err != nil {
			return hotkeySettingsError{fmt.Errorf("cannot install layout shortcuts: %w", err)}
		}
		for i, result := range results {
			h := result.Shortcut
			fmt.Printf("%d. %s (HKL 0x%X): ", i+1, tips[i], h.HKL)
			switch result.Status {
			case Kept:
				fmt.Printf("kept existing %s (slot 0x%X)\n", h.Shortcut(), h.Slot)
			case KeptUnusable:
				fmt.Printf("kept existing shortcut (slot 0x%X); warning: the shortcut is unsupported or conflicts\n", h.Slot)
			case Added:
				fmt.Printf("added %s (slot 0x%X)\n", h.Shortcut(), h.Slot)
			case NoSlot:
				fmt.Println("skipped: no free direct slot")
			case NoShortcut:
				fmt.Println("skipped: no free supported shortcut in the available system tables")
			}
		}
		if err := configureAutostart(exe, true); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: Startup setup failed; continuing with background launch: %v\n", err)
		}
	}
	if err := stop(); err != nil {
		return err
	}
	switch command {
	case "stop":
		return nil
	case "console":
		return runSwitcher(true)
	}

	if command != "install" {
		fmt.Println("Commands: install, start, uninstall, stop, console")
		fmt.Println("install adds missing direct shortcuts for the first two layouts, adds a Startup shortcut, and starts ctlr.")
		fmt.Println("uninstall stops ctlr, removes its Startup shortcut, and opens Advanced Key Settings without changing bindings.")
		fmt.Println("When switching from EnRu or c1c2, stop the old switcher and disable its autostart before running ctlr.")
		fmt.Println("start (or no command) starts ctlr in the background; stop ends it; console runs it in the foreground.")
	}
	cmd := exec.Command(exe, "--background")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, NoInheritHandles: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start in the background: %w", err)
	}
	defer cmd.Process.Release()
	fmt.Println("Started in the background.")
	if command == "install" {
		if err := OpenHotkeySettings(); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: cannot open Advanced Key Settings: %v\n", err)
			fmt.Println("Open manually: " + HotkeySettingsCommand)
		}
	}
	return nil
}

func stopTask(name string) error {
	processes, err := ps.Processes()
	if err != nil {
		return fmt.Errorf("cannot list processes: %w", err)
	}
	found := false
	for _, p := range processes {
		if p == nil || p.Pid() == os.Getpid() || !strings.EqualFold(p.Executable(), name) {
			continue
		}
		proc, err := os.FindProcess(p.Pid())
		if err != nil {
			return fmt.Errorf("cannot find process %d: %w", p.Pid(), err)
		}
		err = proc.Kill()
		proc.Release()
		if err != nil {
			return fmt.Errorf("cannot stop process %d: %w", p.Pid(), err)
		}
		found = true
		fmt.Printf("Stopped process %d.\n", p.Pid())
	}
	if !found {
		fmt.Println("No other ctlr instance is running.")
	}
	return nil
}

func configureAutostart(exe string, install bool) error {
	var flags uint32
	if install {
		flags = windows.KF_FLAG_CREATE
	}
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Startup, flags)
	if err != nil {
		if !install && (errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND)) {
			return nil
		}
		return fmt.Errorf("cannot locate the Startup folder: %w", err)
	}
	path := filepath.Join(dir, "ctlr.lnk")
	if install {
		if err := createStartupShortcut(path, exe); err != nil {
			return fmt.Errorf("cannot create Startup shortcut %q: %w", path, err)
		}
		fmt.Printf("Installed Startup shortcut: %s\n", path)
		return nil
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("cannot remove Startup shortcut: %w", err)
	}
	fmt.Printf("Startup shortcut removed: %s\n", path)
	return nil
}

func createStartupShortcut(path, exe string) error {
	// COM initialization and the shortcut objects belong to this OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		var status *ole.OleError
		if !errors.As(err, &status) || status.Code() != 1 { // S_FALSE also requires CoUninitialize.
			return shortcutError("CoInitializeEx", err)
		}
	}
	defer ole.CoUninitialize()
	object, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return shortcutError("create WScript.Shell", err)
	}
	defer object.Release()
	shell, err := object.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return shortcutError("query WScript.Shell IDispatch", err)
	}
	defer shell.Release()
	result, err := oleutil.CallMethod(shell, "CreateShortcut", path)
	if err != nil {
		return shortcutError("CreateShortcut", err)
	}
	defer result.Clear()
	link := result.ToIDispatch()
	if link == nil {
		return errors.New("CreateShortcut returned no shortcut object")
	}
	for _, property := range []struct {
		name  string
		value any
	}{
		{"TargetPath", exe}, {"Arguments", "--startup"}, {"Description", description},
		{"IconLocation", exe + ",0"}, {"WindowStyle", int32(7)},
	} {
		value, err := oleutil.PutProperty(link, property.name, property.value)
		if err != nil {
			return shortcutError("set "+property.name, err)
		}
		_ = value.Clear()
	}
	saved, err := oleutil.CallMethod(link, "Save")
	if err != nil {
		return shortcutError("Save", err)
	}
	_ = saved.Clear()
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("Save returned success, but the shortcut could not be verified: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("Save returned success, but the shortcut is not a nonempty file")
	}
	return nil
}

func shortcutError(operation string, err error) error {
	var status *ole.OleError
	if errors.As(err, &status) {
		return fmt.Errorf("%s (HRESULT 0x%08X): %w", operation, uint32(status.Code()), err)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func printManualSetup() {
	fmt.Println("To change layout shortcuts manually, open Advanced Key Settings from Command Prompt:")
	fmt.Println("  " + HotkeySettingsCommand)
	fmt.Println("For an unassigned layout among the first two, select Change Key Sequence > Enable Key Sequence and choose an unused Ctrl+top-row digit.")
	fmt.Println("Leave other assignments, including 'Between input languages', unchanged. Click Apply and restart ctlr after changes.")
}
