//go:build linux || darwin

package main

import (
	"os"
	"path/filepath"
	"runtime"
)

func stateDir() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "ctlr"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Logs"), nil
	}
	return filepath.Join(home, ".local", "state", "ctlr"), nil
}
