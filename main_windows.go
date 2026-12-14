//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	ps "github.com/mitchellh/go-ps"
	"golang.org/x/sys/windows"
)

const nonInteractiveFlag = "--non-interactive"

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "--startup" {
		// Release the task's console without spawning a separate process.
		windows.NewLazySystemDLL("kernel32.dll").NewProc("FreeConsole").Call()
	}
	var exe, version string
	var resolveErr error
	if len(args) == 0 || args[0] != "--background" {
		exe, resolveErr = os.Executable()
		if resolveErr != nil {
			exe = ""
		} else if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		version = versionInfo(exe)
		defer beginRun(args, version)()
	}
	command, nonInteractive, err := parseWindowsCommand(args)
	if err == nil {
		switch {
		case command == "--background":
			err = runSwitcher(false)
		case resolveErr != nil:
			err = fmt.Errorf("cannot locate executable: %w", resolveErr)
		default:
			fmt.Println(Description, version)
			err = run(exe, command, nonInteractive)
		}
	}
	if err != nil {
		loge("%v", err)
	}
	if !nonInteractive && command != "console" && command != "--background" && command != "--startup" {
		pauseConsole()
	}
	if err != nil {
		os.Exit(1)
	}
}

type hotkeySettingsError struct{ error }

func (e hotkeySettingsError) Unwrap() error { return e.error }

func installLog(format string, args ...any) {
	logo(format, args...)
	if runLog != nil {
		fmt.Fprintf(runLog, format+"\n", args...)
	}
}

func finishWindowsInstall(nonInteractive bool, err error, open func() error, report func(string, ...any)) error {
	var settingsErr hotkeySettingsError
	if !nonInteractive && (err == nil || errors.As(err, &settingsErr)) {
		if openErr := open(); openErr != nil {
			report("Cannot open Advanced Key Settings: %v. Open manually: %s", openErr, HotkeySettingsCommand)
		}
	}
	return err
}

func runWindowsInstall(preflight, shortcuts, autostart, stop, launch func() error, report func(string, ...any)) error {
	if err := preflight(); err != nil {
		report("layout shortcuts: skipped: %v", err)
		report("Task Scheduler: skipped: install preflight failed")
		report("background launch: skipped: install preflight failed")
		return err
	}
	step := func(stage string, action func() error) error {
		if err := action(); err != nil {
			report("%s: failed: %v", stage, err)
			return fmt.Errorf("%s: %w", stage, err)
		}
		report("%s: completed", stage)
		return nil
	}
	shortcutErr := step("layout shortcuts", shortcuts)
	taskErr := step("Task Scheduler", autostart)
	setupErr := errors.Join(shortcutErr, taskErr)
	if err := stop(); err != nil {
		report("background launch: skipped: cannot stop the existing instance: %v", err)
		return errors.Join(setupErr, err)
	}
	return errors.Join(setupErr, step("background launch", launch))
}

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

func run(exe, command string, nonInteractive bool) error {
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
	launch := func() error {
		cmd := exec.Command(exe, "--background")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		if err := startBackgroundProcess(cmd, runLog); err != nil {
			return err
		}
		installLog("Started background process (PID %d).", cmd.Process.Pid)
		_ = cmd.Process.Release()
		return nil
	}
	if command == "install" {
		var tips []string
		var targets []uintptr
		preflight := func() error {
			if err := CheckInteractiveUser(); err != nil {
				return fmt.Errorf("cannot verify interactive account: %w", err)
			}
			var err error
			_, tips, err = ProfileLayouts(2)
			if err != nil {
				return hotkeySettingsError{fmt.Errorf("cannot read the layout order: %w", err)}
			}
			targets, err = LoadedLayouts(tips)
			if err != nil {
				return hotkeySettingsError{fmt.Errorf("cannot resolve the first two layouts (%q): %w", tips, err)}
			}
			installLog("Install targets: %s (HKL 0x%X), %s (HKL 0x%X)", tips[0], targets[0], tips[1], targets[1])
			return nil
		}
		shortcuts := func() error {
			return installWindowsShortcuts(tips, [2]uintptr{targets[0], targets[1]})
		}
		err := runWindowsInstall(preflight, shortcuts, func() error { return configureAutostart(exe, true) }, stop, launch, installLog)
		return finishWindowsInstall(nonInteractive, err, OpenHotkeySettings, installLog)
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

	fmt.Println("Commands: install, start, uninstall, stop, console")
	fmt.Println("install adds missing direct shortcuts for the first two layouts, schedules ctlr at sign-in, and starts ctlr.")
	fmt.Println("uninstall stops ctlr, removes its scheduled task, and opens Advanced Key Settings without changing bindings.")
	fmt.Println("start (or no command) starts ctlr in the background; stop ends it; console runs it in the foreground.")
	return launch()
}

func installWindowsShortcuts(tips []string, targets [2]uintptr) error {
	results, err := Install(tips, targets)
	if err != nil {
		return hotkeySettingsError{fmt.Errorf("cannot install layout shortcuts: %w", err)}
	}
	for i, result := range results {
		h := result.Shortcut
		var detail string
		switch result.Status {
		case Kept:
			detail = fmt.Sprintf("kept existing %s (slot 0x%X)", h.Shortcut(), h.Slot)
		case KeptUnusable:
			detail = fmt.Sprintf("kept existing shortcut (slot 0x%X); the shortcut is unsupported or conflicts", h.Slot)
		case KeptDisputed:
			detail = fmt.Sprintf("kept disputed assignment (slot 0x%X); did not add a duplicate", h.Slot)
		case Added:
			detail = fmt.Sprintf("added %s (slot 0x%X)", h.Shortcut(), h.Slot)
		case NoSlot:
			detail = "skipped: no free direct slot"
		case NoShortcut:
			detail = "skipped: no free supported shortcut in the available system tables"
		}
		installLog("%d. %s (HKL 0x%X): %s", i+1, tips[i], targets[i], detail)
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
