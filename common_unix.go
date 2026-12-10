//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mitchellh/go-ps"
)

const (
	FreqLeft     = 1046 // C6
	FreqRight    = 523  // C5
	BeepDuration = 100 * time.Millisecond
	debounceMs   = 150
)

var (
	exe string
	err error
)

func startTapSound(ctx context.Context, beep func(context.Context, uint)) (*tapSound, func()) {
	ctx, cancel := context.WithCancel(ctx)
	sound := &tapSound{queue: make(chan toneRequest, 1)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sound.play(ctx, beep)
	}()
	return sound, func() {
		cancel()
		<-done
	}
}

func resolveExe() (string, error) {
	path, err := os.Executable()
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err == nil {
		return path, nil
	}
	if lp, lookupErr := exec.LookPath(os.Args[0]); lookupErr == nil {
		if abs, absErr := filepath.Abs(lp); absErr == nil {
			return abs, nil
		}
		return lp, nil
	}
	if abs, absErr := filepath.Abs(os.Args[0]); absErr == nil {
		return abs, nil
	}
	return "", fmt.Errorf("Cannot locate executable: %w", err)
}

func startBackground() error {
	cmd := exec.Command(exe, "--background")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := startBackgroundProcess(cmd, runLog); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func stopTask() error {
	processes, err := ps.Processes()
	if err != nil {
		return fmt.Errorf("cannot list processes: %w", err)
	}

	found := false
	pid := os.Getpid()
	for _, p := range processes {
		if p == nil || p.Pid() == pid {
			continue
		}
		if strings.EqualFold(p.Executable(), filepath.Base(exe)) {
			found = true
			proc, err := os.FindProcess(p.Pid())
			if err != nil {
				return fmt.Errorf("cannot find background process %d: %w", p.Pid(), err)
			}

			err = proc.Kill()
			if err != nil {
				return fmt.Errorf("cannot stop background process %d: %w", p.Pid(), err)
			}

			fmt.Printf("Stopped background process %d.\n", p.Pid())
			time.Sleep(100 * time.Millisecond)
		}
	}

	if !found {
		fmt.Println("No background process is running.")
	}

	return nil
}

func stopInstalledTask() error {
	processes, err := ps.Processes()
	if err != nil {
		return fmt.Errorf("cannot list processes: %w", err)
	}
	var errs []error
	for _, p := range processes {
		if p == nil || p.Pid() == os.Getpid() || p.Executable() != filepath.Base(exe) {
			continue
		}
		if !isInstalledTask(p.Pid()) {
			continue
		}
		if err := syscall.Kill(p.Pid(), syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			errs = append(errs, fmt.Errorf("cannot stop background process %d: %w", p.Pid(), err))
		}
	}
	return errors.Join(errs...)
}
