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

	ps "github.com/mitchellh/go-ps"
	"golang.org/x/sys/windows"
)

const description = "ctlr Keyboard Layout Switcher"
const nonInteractiveFlag = "--non-interactive"

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "--startup" {
		// Release the task's console without spawning a separate process.
		windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call()
	}
	if len(args) == 0 || args[0] != "--background" {
		defer beginRun(args)()
	}
	command, nonInteractive, err := parseWindowsCommand(args)
	if err == nil {
		err = run(command, nonInteractive)
	}
	if err != nil {
		loge("%v", err)
		var settingsErr hotkeySettingsError
		if !nonInteractive && errors.As(err, &settingsErr) {
			printManualSetup()
		}
	}
	if !nonInteractive && command != "console" && command != "--background" && command != "--startup" {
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

func parseWindowsCommand(args []string) (command string, nonInteractive bool, err error) {
	if len(args) == 0 {
		return "", false, nil
	}
	command = args[0]
	for _, arg := range args {
		if arg == nonInteractiveFlag {
			if (command != "install" && command != "uninstall") || len(args) != 2 {
				return command, true, fmt.Errorf("use %s only as: ctlr install %s or ctlr uninstall %s", nonInteractiveFlag, nonInteractiveFlag, nonInteractiveFlag)
			}
			return command, true, nil
		}
	}
	return command, false, nil
}

func run(command string, nonInteractive bool) error {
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
		open := OpenHotkeySettings
		if nonInteractive {
			open = func() error { return nil }
		}
		err, dialogErr := RemoveSwitcher(stop, func() error { return configureAutostart(exe, false) }, open)
		fmt.Println("System keyboard shortcuts were left unchanged.")
		if err != nil {
			return fmt.Errorf("cannot complete ctlr removal: %w", err)
		}
		if dialogErr != nil {
			loge("Cannot open Advanced Key Settings: %v", dialogErr)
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
			if nonInteractive {
				return fmt.Errorf("Task Scheduler setup failed: %w", err)
			}
			loge("Task Scheduler setup failed; continuing with background launch: %v", err)
		}
	}
	if err := stop(); err != nil {
		return err
	}
	switch command {
	case "stop":
		return nil
	case "--startup":
		return runSwitcher(false)
	case "console":
		return runSwitcher(true)
	}

	if command != "install" {
		fmt.Println("Commands: install, start, uninstall, stop, console")
		fmt.Println("install adds missing direct shortcuts for the first two layouts, schedules ctlr at sign-in, and starts ctlr.")
		fmt.Println("uninstall stops ctlr, removes its scheduled task, and opens Advanced Key Settings without changing bindings.")
		fmt.Println("start (or no command) starts ctlr in the background; stop ends it; console runs it in the foreground.")
	}
	cmd := exec.Command(exe, "--background")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := startBackgroundProcess(cmd, runLog); err != nil {
		return err
	}
	defer cmd.Process.Release()
	fmt.Println("Started in the background.")
	if command == "install" && !nonInteractive {
		if err := OpenHotkeySettings(); err != nil {
			loge("Cannot open Advanced Key Settings: %v", err)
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
	self, parent := os.Getpid(), os.Getppid()
	for _, p := range processes {
		if p == nil || !isOtherInstance(p.Pid(), self, parent, p.Executable(), name) {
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

func isOtherInstance(pid, self, parent int, executable, name string) bool {
	if pid == self || pid == parent {
		return false
	}
	return strings.EqualFold(executable, name)
}

func printManualSetup() {
	fmt.Println("To change layout shortcuts manually, open Advanced Key Settings from Command Prompt:")
	fmt.Println("  " + HotkeySettingsCommand)
	fmt.Println("For an unassigned layout among the first two, select Change Key Sequence > Enable Key Sequence and choose an unused Ctrl+top-row digit.")
	fmt.Println("Leave other assignments, including 'Between input languages', unchanged. Click Apply and restart ctlr after changes.")
}
