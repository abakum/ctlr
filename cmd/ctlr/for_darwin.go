//go:build darwin

package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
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
		fmt.Println(err)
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

func listenKeyboards(ctx context.Context, keys [2]uint32) error {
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
				log.Printf("Cannot select %s: %v", name, err)
			} else {
				log.Printf("Selected %s", name)
			}
			break
		}
	}
}

func prepareInstall() error { return configureDarwinBindings() }

func inputSourceKeyNames() [2]string {
	keys, err := loadDarwinBindings()
	if err != nil {
		return [2]string{"Left key", "Right key"}
	}
	return darwinKeyNames(keys)
}

func installAutostart() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("could not determine HOME: %v", err)
	}
	launchAgentsDir := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(launchAgentsDir, 0755); err != nil {
		return fmt.Errorf("could not create the LaunchAgents directory: %v", err)
	}

	plistPath := filepath.Join(launchAgentsDir, plistName)
	var escapedExe strings.Builder
	_ = xml.EscapeText(&escapedExe, []byte(exe))
	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>%s</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>start</string>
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

	if err := os.WriteFile(plistPath, []byte(content), 0644); err != nil {
		return fmt.Errorf("could not create plist: %v", err)
	}

	fmt.Printf("Autostart installed: %s\n", plistPath)
	fmt.Println("To apply, run: launchctl load " + plistPath)
	return nil
}

func removeAutostart() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("could not determine HOME: %v", err)
	}
	plistPath := filepath.Join(home, "Library", "LaunchAgents", plistName)
	err = os.Remove(plistPath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("could not remove plist: %v", err)
	}
	fmt.Printf("Autostart removed: %s\n", plistPath)
	return nil
}

func startBackground() {
	cmd := exec.Command(exe, "console")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil

	if err := cmd.Start(); err != nil {
		fmt.Printf("Could not start in the background: %v\n", err)
		os.Exit(1)
	}
}

func startConsole(ctx context.Context) {
	keys, err := loadDarwinBindings()
	if err != nil {
		log.Fatalf("Cannot load key bindings: %v", err)
	}
	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	fmt.Println("Running in the console (CGEventTap)")
	printInputSourceLabels(darwinKeyNames(keys))
	fmt.Println("Press Ctrl+C to stop")
	fmt.Println("Permission required: System Settings → Privacy & Security → Accessibility")

	if err := listenKeyboards(ctx, keys); err != nil {
		log.Fatalf("Cannot listen for key taps: %v", err)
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
