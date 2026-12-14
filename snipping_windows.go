package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	wmHotkey         = 0x0312
	snippingHotkeyID = 1
	modShift         = 0x0004
	modWin           = 0x0008
)

var (
	registerHotKey   = user32.NewProc("RegisterHotKey")
	unregisterHotKey = user32.NewProc("UnregisterHotKey")
)

func supportsSnippingHotkey(major, minor, build uint32) bool {
	return major == 6 && minor >= 1 && minor <= 3 || major == 10 && minor == 0 && build < 17763
}

func allowsSnippingHotkey(value string, kind uint32, err error) bool {
	return errors.Is(err, registry.ErrNotExist) || (err == nil && kind == registry.SZ && !strings.ContainsAny(value, "Ss"))
}

func disabledHotkeys() (string, uint32, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`, registry.QUERY_VALUE)
	if err != nil {
		return "", 0, err
	}
	defer key.Close()
	return key.GetStringValue("DisabledHotkeys")
}

func snippingToolPath(logf func(string, ...any)) string {
	major, minor, build := windows.RtlGetNtVersionNumbers()
	if !supportsSnippingHotkey(major, minor, build) {
		if logf != nil {
			logf("Skipping Win+Shift+S registration: Windows %d.%d.%d is outside the Snipping Tool fallback range.\n", major, minor, build)
		}
		return ""
	}
	value, kind, err := disabledHotkeys()
	if !allowsSnippingHotkey(value, kind, err) {
		if logf != nil {
			switch {
			case err != nil:
				logf("Skipping Win+Shift+S registration: cannot read DisabledHotkeys: %v\n", err)
			case kind != registry.SZ:
				logf("Skipping Win+Shift+S registration: unexpected DisabledHotkeys registry type %d.\n", kind)
			default:
				logf("Skipping Win+Shift+S registration: DisabledHotkeys contains S.\n")
			}
		}
		return ""
	}
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		if logf != nil {
			logf("Skipping Win+Shift+S registration: GetSystemWindowsDirectory: %v\n", err)
		}
		return ""
	}
	system := "System32"
	if runtime.GOARCH == "386" {
		var wow64 bool
		if err := windows.IsWow64Process(windows.CurrentProcess(), &wow64); err != nil {
			if logf != nil {
				logf("Skipping Win+Shift+S registration: IsWow64Process: %v\n", err)
			}
			return ""
		}
		if wow64 {
			// Use the native System32 instead of the redirected SysWOW64.
			system = "Sysnative"
		}
	}
	return filepath.Join(dir, system, "SnippingTool.exe")
}

func tryRegisterSnippingHotkey(path string, logf func(string, ...any), register func() bool) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		if logf != nil {
			logf("Skipping Win+Shift+S registration: %v\n", err)
		}
		return false
	}
	if !info.Mode().IsRegular() {
		if logf != nil {
			logf("Skipping Win+Shift+S registration: %q is not a regular file.\n", path)
		}
		return false
	}
	return register()
}

func queueSnippingHotkey(requests chan<- struct{}, msg message) {
	if requests == nil || msg.hwnd != 0 || msg.id != wmHotkey || msg.wParam != snippingHotkeyID {
		return
	}
	select {
	case requests <- struct{}{}:
	default:
	}
}

func runSnippingTool(ctx context.Context, requests <-chan struct{}, path string, logf func(string, ...any)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-requests:
			if ctx.Err() != nil {
				return
			}
			cmd := exec.Command(path)
			cmd.SysProcAttr = &syscall.SysProcAttr{NoInheritHandles: true}
			if err := cmd.Start(); err == nil {
				_ = cmd.Process.Release()
			} else if logf != nil {
				logf("Cannot start SnippingTool.exe: %v\n", err)
			}
		}
	}
}
