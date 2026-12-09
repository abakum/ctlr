package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func darwinBindingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate binding configuration: %w", err)
	}
	return filepath.Join(dir, "ctlr", "bindings.json"), nil
}

func validDarwinBinding(slot int, code uint32) bool {
	switch slot {
	case 0:
		return code == leftCommandCode || code == leftCtrlCode
	case 1:
		return code == rightCommandCode || code == rightCtrlCode
	default:
		return false
	}
}

var defaultDarwinBindings = [2]uint32{leftCommandCode, rightCommandCode}

func loadDarwinBindings() ([2]uint32, error) {
	path, err := darwinBindingsPath()
	if err != nil {
		return defaultDarwinBindings, err
	}
	bindings, err := readDarwinBindings(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaultDarwinBindings, nil
	}
	return bindings, err
}

func readDarwinBindings(path string) ([2]uint32, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return defaultDarwinBindings, fmt.Errorf("read bindings: %w", err)
	}
	return parseDarwinBindings(path, data)
}

func parseDarwinBindings(path string, data []byte) ([2]uint32, error) {
	var codes []uint32
	if err := json.Unmarshal(data, &codes); err != nil {
		return defaultDarwinBindings, fmt.Errorf("invalid bindings in %s: %w", path, err)
	}
	if len(codes) != 2 || !validDarwinBinding(0, codes[0]) || !validDarwinBinding(1, codes[1]) {
		return defaultDarwinBindings, fmt.Errorf("invalid bindings in %s: expected a left and a right Control or Command key", path)
	}
	return [2]uint32{codes[0], codes[1]}, nil
}

func removeDefaultBindings() error {
	path, err := darwinBindingsPath()
	if err != nil {
		return err
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil
	}
	bindings, err := parseDarwinBindings(path, data)
	if err != nil || bindings != defaultDarwinBindings {
		return nil
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cannot remove default bindings %q: %w", path, err)
	}
	return nil
}

func saveDarwinBindings(ctx context.Context, path string, codes [2]uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validDarwinBinding(0, codes[0]) || !validDarwinBinding(1, codes[1]) {
		return errors.New("expected a left and a right Control or Command key")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".bindings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err := json.NewEncoder(f).Encode(codes); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func configureDarwinBindings(interactive bool) error {
	codes, err := loadDarwinBindings()
	if err != nil {
		return err
	}
	if !interactive {
		return nil
	}
	if _, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TIOCGETA); err != nil {
		return nil
	}
	if _, err := unix.IoctlGetTermios(int(os.Stdout.Fd()), unix.TIOCGETA); err != nil {
		return nil
	}

	input := bufio.NewReader(os.Stdin)
	names := darwinKeyNames(codes)
	var rebind bool
	for {
		if _, err := fmt.Fprintf(os.Stdout, "Current bindings: %s / %s\nPress Enter to keep them or type r to rebind: ", names[0], names[1]); err != nil {
			return err
		}
		line, err := input.ReadString('\n')
		if err != nil {
			return fmt.Errorf("binding setup canceled: %w", err)
		}
		choice := strings.ToLower(strings.TrimSpace(line))
		if choice == "" || choice == "r" {
			rebind = choice == "r"
			break
		}
	}
	if !rebind {
		return nil
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	codes, err = captureDarwinBindings(ctx, os.Stdout, listenCGEventTap, 20*time.Second)
	if err != nil {
		return err
	}
	path, err := darwinBindingsPath()
	if err != nil {
		return err
	}
	if err := saveDarwinBindings(ctx, path, codes); err != nil {
		return fmt.Errorf("save bindings: %w", err)
	}
	return nil
}

func captureDarwinBindings(ctx context.Context, out io.Writer, listen func(context.Context, chan<- darwinKeyEvent, chan<- struct{}) error, captureTimeout time.Duration) ([2]uint32, error) {
	const tapTimeout = 5 * time.Second
	var codes [2]uint32
	if err := ctx.Err(); err != nil {
		return codes, err
	}
	tapCtx, stopTap := context.WithCancel(ctx)
	defer stopTap()
	events := make(chan darwinKeyEvent, 64)
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- listen(tapCtx, events, ready) }()

	startup := time.NewTimer(tapTimeout)
	defer startup.Stop()
	select {
	case <-ctx.Done():
		return codes, ctx.Err()
	case <-startup.C:
		return codes, errors.New("timed out starting the macOS keyboard event tap")
	case err := <-done:
		if ctx.Err() != nil {
			return codes, ctx.Err()
		}
		return codes, fmt.Errorf("cannot start the macOS keyboard event tap: %w. Grant Accessibility and Input Monitoring access to ctlr or its terminal app as needed in System Settings > Privacy & Security, then rerun ctlr install", err)
	case <-ready:
	}

	var tap darwinTap
	for slot, side := range [2]string{"left", "right"} {
		if _, err := fmt.Fprintf(out, "Press and release the %s Control or Command key by itself (Ctrl+C cancels).\n", side); err != nil {
			return codes, err
		}
		wait, cancel := context.WithTimeout(ctx, captureTimeout)
		for codes[slot] == 0 && wait.Err() == nil {
			select {
			case <-wait.Done():
			case err := <-done:
				cancel()
				if ctx.Err() != nil {
					return codes, ctx.Err()
				}
				return codes, fmt.Errorf("macOS keyboard event tap stopped during binding setup: %w", err)
			case event := <-events:
				if code := tap.handle(event); validDarwinBinding(slot, code) {
					codes[slot] = code
				}
			}
		}
		waitErr := wait.Err()
		cancel()
		if waitErr != nil {
			return codes, fmt.Errorf("waiting for the %s key: %w", side, waitErr)
		}
	}

	// Confirm the tap did not fail before committing both bindings.
	stopTap()
	shutdown := time.NewTimer(tapTimeout)
	defer shutdown.Stop()
	select {
	case <-ctx.Done():
		return codes, ctx.Err()
	case <-shutdown.C:
		return codes, errors.New("timed out stopping the macOS keyboard event tap")
	case err := <-done:
		if err != nil {
			return codes, fmt.Errorf("macOS keyboard event tap: %w", err)
		}
		return codes, ctx.Err()
	}
}
