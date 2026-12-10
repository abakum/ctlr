//go:build linux || darwin

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type installAttempt []func() error

func (a *installAttempt) undo(fn func() error) {
	if a != nil && fn != nil {
		*a = append(*a, fn)
	}
}

func (a *installAttempt) keep(detail string) {
	a.undo(func() error { return errors.New(detail) })
}

func (a installAttempt) rollback(err error) error {
	for i := len(a) - 1; i >= 0; i-- {
		if undoErr := a[i](); undoErr != nil {
			err = errors.Join(err, fmt.Errorf("incomplete setup: %w", undoErr))
		}
	}
	return err
}

func registerUnattendedInstall() error {
	var attempt installAttempt
	afterInstall, err := prepareInstallAttempt(false, &attempt)
	if err != nil {
		return attempt.rollback(fmt.Errorf("cannot prepare installation: %w", err))
	}
	if err := installAutostartAttempt(&attempt); err != nil {
		return attempt.rollback(fmt.Errorf("cannot configure autostart: %w", err))
	}
	if afterInstall != nil {
		afterInstall()
	}
	return nil
}

// createInstallFile publishes a complete file without replacing another entry.
// A nil result means an identical regular file was already present.
func createInstallFile(path, contents string, mode os.FileMode) (_ *installFile, err error) {
	f, err := os.CreateTemp(filepath.Dir(path), ".ctlr-*")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	defer func() {
		if removeErr := os.Remove(f.Name()); removeErr != nil {
			err = errors.Join(err, removeErr)
		}
	}()
	if _, err := f.WriteString(contents); err != nil {
		return nil, err
	}
	if err := f.Chmod(mode); err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if err := os.Link(f.Name(), path); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if current, err := os.Lstat(path); err == nil && current.Mode().IsRegular() && current.Size() == int64(len(contents)) {
			if same, _ := matchesInstallFile(path, contents, current); same {
				return nil, nil
			}
		}
		return nil, fmt.Errorf("refusing to overwrite existing entry %s: %w", path, err)
	}
	return &installFile{path, contents, info}, nil
}

type installFile struct {
	path, contents string
	info           os.FileInfo
}

func (f *installFile) unchanged() error {
	same, err := matchesInstallFile(f.path, f.contents, f.info)
	if err != nil {
		return err
	}
	if !same {
		return fmt.Errorf("leaving %s in place: cannot verify it is unchanged", f.path)
	}
	return nil
}

func (f *installFile) remove() error {
	if f == nil {
		return nil
	}
	err := f.unchanged()
	if err == nil {
		err = os.Remove(f.path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func matchesInstallFile(path, contents string, original os.FileInfo) (bool, error) {
	// Read through a descriptor opened without following a replaced symlink
	// or blocking on a named pipe substituted for the regular file.
	check := func() (bool, error) {
		info, err := os.Lstat(path)
		if err != nil {
			return false, err
		}
		return os.SameFile(info, original) && info.Mode() == original.Mode() && info.Size() == original.Size() && info.ModTime().Equal(original.ModTime()), nil
	}
	if same, err := check(); !same || err != nil {
		return false, err
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return false, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(opened, original) {
		return false, err
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(contents))+1))
	if err != nil || string(data) != contents {
		return false, err
	}
	return check()
}

// An absent file still lets macOS retry bootout of a previously loaded agent.
func canRemoveAutostartFile(path, contents string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode().IsRegular() && info.Size() == int64(len(contents)) {
		match, err := matchesInstallFile(path, contents, info)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		if match {
			return true, nil
		}
	}
	loge("Leaving autostart entry %s: it does not match the entry for this executable", path)
	return false, nil
}
