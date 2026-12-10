//go:build darwin

package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	launchAgentLabel = "github.abakum.ctlr"
	plistName        = launchAgentLabel + ".plist"
)

func resolveExe() string {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		if lp, err := exec.LookPath(os.Args[0]); err == nil {
			return lp
		} else if abs, err := filepath.Abs(os.Args[0]); err == nil {
			return abs
		}
		loge("Cannot locate executable: %v", err)
		os.Exit(1)
	}
	return exe
}

func printVersionInfo() {
	s := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		s = "Built with " + info.GoVersion
	}
	fmt.Println(Description, exe, VERSION, s, runtime.GOOS+"/"+runtime.GOARCH)
}

func playBeep(freq uint) {
	wavPath, err := generateWAVFile(freq, int(BeepDuration.Milliseconds()))
	if err != nil {
		fmt.Print("\a")
		return
	}
	defer os.Remove(wavPath)

	if _, err := exec.LookPath("afplay"); err == nil {
		cmd := exec.Command("afplay", wavPath)
		if err := cmd.Run(); err == nil {
			return
		}
	}

	fmt.Print("\a")
}

func listenKeyboards(ctx context.Context, keys [2]uint32, interactive bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	inbox := make(chan darwinKeyEvent, 64)
	ready := make(chan struct{})
	tapDone := make(chan error, 1)
	go func() { tapDone <- listenCGEventTap(ctx, inbox, ready) }()
	startup := time.NewTimer(5 * time.Second)
	defer startup.Stop()
	select {
	case <-ready:
	case err := <-tapDone:
		return err
	case <-ctx.Done():
		return nil
	case <-startup.C:
		return fmt.Errorf("timed out starting the macOS event tap")
	}
	var tap darwinTap
	logSwitchError := retryLog(interactive)

	for {
		var ev darwinKeyEvent
		select {
		case <-ctx.Done():
			return <-tapDone
		case err := <-tapDone:
			return err
		case ev = <-inbox:
		}

		key := tap.handle(ev)
		for i, bound := range keys {
			if key != bound {
				continue
			}
			playBeep([2]uint{FreqLeft, FreqRight}[i])
			name := [2]string{"first input source", "second input source"}[i]
			if err := switchLayout(uint(i)); err != nil {
				logSwitchError("Cannot select %s: %v", name, err)
			} else {
				logo("Selected %s", name)
			}
			break
		}
	}
}

func prepareInstall(interactive bool) (func(), error) {
	return prepareInstallAttempt(interactive, nil)
}

func prepareInstallAttempt(interactive bool, _ *installAttempt) (func(), error) {
	return nil, configureDarwinBindings(interactive)
}

func checkBackgroundStart() error { return nil }

func resolveDesktopSession() error { return nil }

func probeX11Display() error { return errors.New("X11 display check is only available on Linux") }

func isInstalledTask(pid int) bool {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	return err == nil && int(info.Eproc.Ucred.Uid) == os.Geteuid() && installedTaskPath(pid) == exe
}

func finishStartupInstall() {}

func inputSourceKeyNames() [2]string {
	keys, err := loadDarwinBindings()
	if err != nil {
		return [2]string{"Left key", "Right key"}
	}
	return darwinKeyNames(keys)
}

func installAutostart() error {
	return installAutostartAttempt(nil)
}

func installAutostartAttempt(attempt *installAttempt) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("could not determine HOME: %v", err)
	}
	launchAgentsDir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(launchAgentsDir, 0755); err != nil {
		return fmt.Errorf("could not create the LaunchAgents directory: %v", err)
	}

	plistPath := filepath.Join(launchAgentsDir, plistName)
	content := launchAgentPlist()
	if attempt != nil {
		file, err := createInstallFile(plistPath, content, 0644)
		attempt.undo(file.remove)
		if err != nil {
			return fmt.Errorf("could not create plist: %w", err)
		}
	} else if err := os.WriteFile(plistPath, []byte(content), 0644); err != nil {
		return fmt.Errorf("could not create plist: %w", err)
	}

	fmt.Printf("Autostart installed: %s\n", plistPath)
	fmt.Println("Sign out and back in to verify autostart.")
	return nil
}

func launchAgentPlist() string {
	var escapedExe strings.Builder
	_ = xml.EscapeText(&escapedExe, []byte(exe))
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>%s</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>--startup</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <false/>
    <key>LimitLoadToSessionType</key>
    <string>Aqua</string>
</dict>
</plist>
`, launchAgentLabel, escapedExe.String())
}

func removeAutostart(strict bool) error {
	return removeLaunchAgent(func(args ...string) ([]byte, error) {
		return exec.Command("/bin/launchctl", args...).CombinedOutput()
	}, strict)
}

func removeLaunchAgent(launchctl func(...string) ([]byte, error), strict bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("could not determine HOME: %v", err)
	}
	plistPath := filepath.Join(home, "Library", "LaunchAgents", plistName)
	if strict {
		remove, err := canRemoveAutostartFile(plistPath, launchAgentPlist())
		if err != nil || !remove {
			return err
		}
	}
	target := fmt.Sprintf("gui/%d/%s", os.Getuid(), launchAgentLabel)
	var bootoutErr error
	if output, err := launchctl("bootout", target); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != int(syscall.ESRCH) {
			bootoutErr = fmt.Errorf("launchctl bootout %s: %w", target, err)
			if detail := strings.TrimSpace(string(output)); detail != "" {
				bootoutErr = fmt.Errorf("%w: %s", bootoutErr, detail)
			}
		}
	}
	if err := os.Remove(plistPath); err != nil && !os.IsNotExist(err) {
		return errors.Join(bootoutErr, fmt.Errorf("could not remove plist: %w", err))
	}
	if bootoutErr == nil {
		fmt.Printf("Autostart removed: %s\n", plistPath)
	}
	return bootoutErr
}

func startConsole(ctx context.Context, interactive bool) {
	keys, err := loadDarwinBindings()
	if err != nil {
		loge("Cannot load key bindings: %v", err)
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if interactive {
		fmt.Println("Running in the console (CGEventTap)")
		printInputSourceLabels(darwinKeyNames(keys), false)
		fmt.Println("Press Ctrl+C to stop")
		fmt.Println("Permission required: System Settings → Privacy & Security → Accessibility")
	}

	if err := listenKeyboards(ctx, keys, interactive); err != nil {
		loge("Cannot listen for key taps: %v", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println("Available commands: install, start, uninstall, stop, console")
	fmt.Println("start: stop the running instance and start in the background")
	fmt.Println("install: optionally configure tap keys, enable autostart, and restart in the background")
	fmt.Println("uninstall: disable autostart and stop the running instance")
	fmt.Println("With no command or an unrecognized command, stop the running instance and start in the background")
	fmt.Println("console: run in the console for debugging")
}
