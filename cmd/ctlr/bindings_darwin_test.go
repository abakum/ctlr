package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRemoveDefaultBindings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	path, err := darwinBindingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := removeDefaultBindings(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("missing bindings were created: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		data string
		keep bool
	}{{"[ 55,\n 54 ]", false}, {"[59,54]", true}, {"[55,54] trailing data", true}} {
		if err := os.WriteFile(path, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := removeDefaultBindings(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if tc.keep && (err != nil || string(data) != tc.data) || !tc.keep && !os.IsNotExist(err) {
			t.Fatalf("bindings %q: got %q, %v; keep = %t", tc.data, data, err, tc.keep)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".other", []byte("[55,54]"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".other", path); err != nil {
		t.Fatal(err)
	}
	if err := removeDefaultBindings(); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(path); err != nil || target != path+".other" {
		t.Fatalf("symlink changed: %q, %v", target, err)
	}
}

func TestDarwinBindingPersistence(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	defaults := [2]uint32{leftCommandCode, rightCommandCode}
	if got, err := loadDarwinBindings(); got != defaults || err != nil {
		t.Fatalf("missing file: got %v, %v; want defaults %v", got, err, defaults)
	}
	path, err := darwinBindingsPath()
	if err != nil {
		t.Fatal(err)
	}
	saved := [2]uint32{leftCtrlCode, rightCommandCode}
	if err := saveDarwinBindings(context.Background(), path, saved); err != nil {
		t.Fatal(err)
	}
	if got, err := loadDarwinBindings(); got != saved || err != nil {
		t.Fatalf("saved file: got %v, %v; want %v", got, err, saved)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode&0077 != 0 {
		t.Fatalf("saved file is accessible to other users: %o", mode)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := saveDarwinBindings(ctx, path, defaults); !errors.Is(err, context.Canceled) {
		t.Fatalf("saving after cancellation: got %v", err)
	}
	if err := saveDarwinBindings(context.Background(), path, [2]uint32{leftCtrlCode, 0}); err == nil {
		t.Fatal("accepted a partial pair")
	}
	if got, err := loadDarwinBindings(); got != saved || err != nil {
		t.Fatalf("file after rejected saves: got %v, %v; want %v", got, err, saved)
	}
	for _, payload := range []string{`null`, `[55]`, `[55,54,62]`, `[54,55]`, `[55,54]a`} {
		if err := os.WriteFile(path, []byte(payload), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := loadDarwinBindings(); got != defaults || err == nil {
			t.Errorf("malformed file %s: got %v, %v; want defaults and an error", payload, got, err)
		}
	}
}

func TestConfigureDarwinBindingsWithoutTerminal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	input, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	stdin := os.Stdin
	os.Stdin = input
	defer func() { os.Stdin = stdin }()

	if err := configureDarwinBindings(true); err != nil {
		t.Fatalf("noninteractive install failed: %v", err)
	}
	path, err := darwinBindingsPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("noninteractive install should not write defaults: %v", err)
	}
}

func TestCaptureDarwinBindings(t *testing.T) {
	t.Run("rejects chords decoded from Quartz flags", func(t *testing.T) {
		listen := func(ctx context.Context, inbox chan<- darwinKeyEvent, ready chan<- struct{}) error {
			var decoder darwinEventTap
			close(ready)
			for _, ev := range []darwinTestTransition{
				{leftCommandCode, darwinTestLeftCommand | darwinTestRightCommand},
				{rightCommandCode, darwinTestLeftCommand},
				{leftCommandCode, 0},
				{leftCtrlCode, darwinTestLeftCtrl | darwinTestCapsLock},
				{leftCtrlCode, darwinTestCapsLock},
				{rightCtrlCode, darwinTestRightCtrl | darwinTestLeftCommand},
				{leftCommandCode, darwinTestRightCtrl},
				{rightCtrlCode, 0},
				{rightCommandCode, darwinTestRightCommand},
				{rightCommandCode, 0},
			} {
				select {
				case <-ctx.Done():
					return nil
				case inbox <- decoder.modifierEvent(ev.key, ev.flags):
				}
			}
			<-ctx.Done()
			return nil
		}
		want := [2]uint32{leftCtrlCode, rightCommandCode}
		if got, err := captureDarwinBindings(context.Background(), io.Discard, listen, time.Second); got != want || err != nil {
			t.Fatalf("got %v, %v; want %v", got, err, want)
		}
	})
	t.Run("stream loss rejects buffered bindings", func(t *testing.T) {
		lost := errors.New("tap disabled")
		listen := func(_ context.Context, inbox chan<- darwinKeyEvent, ready chan<- struct{}) error {
			close(ready)
			inbox <- darwinKeyEvent{keycode: leftCtrlCode, pressed: true}
			inbox <- darwinKeyEvent{keycode: leftCtrlCode}
			inbox <- darwinKeyEvent{keycode: rightCtrlCode, pressed: true}
			inbox <- darwinKeyEvent{keycode: rightCtrlCode}
			return lost
		}
		if _, err := captureDarwinBindings(context.Background(), io.Discard, listen, time.Second); !errors.Is(err, lost) {
			t.Fatalf("got %v; want stream loss", err)
		}
	})
	t.Run("standalone matching sides", func(t *testing.T) {
		listen := func(ctx context.Context, inbox chan<- darwinKeyEvent, ready chan<- struct{}) error {
			close(ready)
			for _, event := range []darwinKeyEvent{
				{keycode: rightCtrlCode, pressed: true}, {keycode: rightCtrlCode},
				{keycode: leftCommandCode, pressed: true}, {keycode: 1, pressed: true}, {keycode: leftCommandCode},
				{keycode: leftCtrlCode, pressed: true}, {keycode: leftCtrlCode},
				{keycode: rightCommandCode, pressed: true}, {keycode: rightCommandCode},
			} {
				inbox <- event
			}
			<-ctx.Done()
			return nil
		}
		want := [2]uint32{leftCtrlCode, rightCommandCode}
		if got, err := captureDarwinBindings(context.Background(), io.Discard, listen, time.Second); got != want || err != nil {
			t.Fatalf("got %v, %v; want %v", got, err, want)
		}
	})
	t.Run("keep still checks tap permission", func(t *testing.T) {
		listen := func(context.Context, chan<- darwinKeyEvent, chan<- struct{}) error {
			return errors.New("permission denied")
		}
		if _, err := captureDarwinBindings(context.Background(), io.Discard, listen, time.Second); err == nil || !strings.Contains(err.Error(), "System Settings") {
			t.Fatalf("missing permission instructions: %v", err)
		}
	})
	t.Run("incomplete capture times out", func(t *testing.T) {
		listen := func(ctx context.Context, inbox chan<- darwinKeyEvent, ready chan<- struct{}) error {
			close(ready)
			inbox <- darwinKeyEvent{keycode: leftCommandCode, pressed: true}
			inbox <- darwinKeyEvent{keycode: leftCommandCode}
			<-ctx.Done()
			return nil
		}
		if _, err := captureDarwinBindings(context.Background(), io.Discard, listen, 20*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got %v; want timeout", err)
		}
	})
}
