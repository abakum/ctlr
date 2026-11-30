//go:build linux || darwin

package main

import (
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
	Description  = "ctlr Keyboard Layout Switcher"
	debounceMs   = 150
)

var (
	exe string
	err error
)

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
