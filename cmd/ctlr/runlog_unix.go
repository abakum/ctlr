//go:build linux || darwin

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func removeRunLog() error {
	path, err := backgroundLogPath()
	if err != nil {
		return fmt.Errorf("cannot locate ctlr run log: %w", err)
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("not removing ctlr run log %q: not a regular file", path)
	}
	if err == nil {
		err = os.Remove(path)
	}
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("cannot remove ctlr run log %q: %w", path, err)
	}
	return nil
}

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
