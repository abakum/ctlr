//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func stateDir() (string, error) {
	dir := os.Getenv("LocalAppData")
	if dir == "" {
		return "", fmt.Errorf("LocalAppData is not set")
	}
	return filepath.Join(dir, "ctlr"), nil
}
