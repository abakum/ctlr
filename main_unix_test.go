//go:build linux || darwin

package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestParseUnixLifecycleFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		flag bool
		fail bool
	}{
		{nil, false, false},
		{[]string{"install"}, false, false},
		{[]string{"uninstall"}, false, false},
		{[]string{"install", "--non-interactive"}, true, false},
		{[]string{"uninstall", "--non-interactive"}, true, false},
		{[]string{"--non-interactive", "install"}, false, true},
		{[]string{"stop", "--non-interactive"}, false, true},
		{[]string{"install", "--non-interactive", "extra"}, false, true},
	} {
		if flag, err := parseUnixLifecycleFlag(tc.args); flag != tc.flag || (err != nil) != tc.fail {
			t.Errorf("%v: flag = %t, err = %v", tc.args, flag, err)
		}
	}
}

func TestUninstallCLI(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("test uses isolated Linux session environment")
	}
	if os.Getenv("CTLR_UNINSTALL_TEST_CHILD") == "1" {
		if len(os.Args) > 2 && os.Args[2] == "foreign" {
			_, _ = io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}
		os.Args = os.Args[2:]
		main()
		os.Exit(0)
	}
	home := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(home, "ctlr-test")
	if err := os.WriteFile(child, binary, 0700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(home, "state")
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_RUNTIME_DIR", home)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(home, "no-bus"))
	for _, name := range []string{"SSH_TTY", "KDE_FULL_SESSION", "XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "DESKTOP_SESSION"} {
		t.Setenv(name, "")
	}
	t.Setenv("WAYLAND_DISPLAY", "test")
	t.Setenv("PATH", home)
	t.Setenv("CTLR_UNINSTALL_TEST_CHILD", "1")
	const testArg = "-test.run=^TestUninstallCLI$"
	foreignDir := t.TempDir()
	foreignPath := filepath.Join(foreignDir, filepath.Base(child))
	if err := os.WriteFile(foreignPath, binary, 0700); err != nil {
		t.Fatal(err)
	}
	foreign := exec.Command(foreignPath, testArg, "foreign")
	stdin, err := foreign.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := foreign.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		if err := foreign.Wait(); err != nil {
			t.Errorf("uninstall disturbed the same-name process from a different path: %v", err)
		}
	})
	logPath := filepath.Join(state, "ctlr", "ctlr.log")
	for _, args := range [][]string{{"uninstall"}, {"uninstall", "--non-interactive"}} {
		childArgs := append([]string{testArg, "ctlr"}, args...)
		t.Setenv("SSH_CONNECTION", "test")
		cmd := exec.Command(child, childArgs...)
		out, err := cmd.CombinedOutput()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 || !strings.Contains(string(out), "cannot uninstall: rerun from your graphical session without sudo") {
			t.Fatalf("%v: output = %q, error = %v", args, out, err)
		}
		if _, err := os.Stat(logPath); !os.IsNotExist(err) {
			t.Fatalf("%v: failed uninstall created a log: %v", args, err)
		}
		if os.Geteuid() == 0 {
			continue
		}
		t.Setenv("SSH_CONNECTION", "")
		if err := os.MkdirAll(filepath.Dir(logPath), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(logPath, []byte("old log"), 0600); err != nil {
			t.Fatal(err)
		}
		cmd = exec.Command(child, childArgs...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: output = %q, error = %v", args, out, err)
		}
		if _, err := os.Stat(logPath); !os.IsNotExist(err) {
			t.Fatalf("%v: uninstall left a log: %v", args, err)
		}
	}
}

func TestUnattendedUnixInstall(t *testing.T) {
	failure := errors.New("step failed")
	for _, tc := range []struct {
		fail  string
		steps []string
	}{
		{"", []string{"register", "probe", "stop", "start"}},
		{"register", []string{"register"}},
		{"probe", []string{"register", "probe"}},
		{"stop", []string{"register", "probe", "stop"}},
		{"start", []string{"register", "probe", "stop", "start"}},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			var steps []string
			step := func(name string) func() error {
				return func() error {
					steps = append(steps, name)
					if name == tc.fail {
						return failure
					}
					return nil
				}
			}
			err := runUnixInstall(step("register"), step("probe"), step("stop"), step("start"))
			if (tc.fail == "" && err != nil) || (tc.fail != "" && !errors.Is(err, failure)) {
				t.Fatalf("got error %v for failure %q", err, tc.fail)
			}
			if tc.fail == "probe" && !strings.Contains(err.Error(), "autostart is configured; the switcher was not started") {
				t.Errorf("missing partial success diagnostic: %v", err)
			}
			if !reflect.DeepEqual(steps, tc.steps) {
				t.Errorf("steps = %v, want %v", steps, tc.steps)
			}
		})
	}
}

func TestUninstallUnix(t *testing.T) {
	failure := errors.New("step failed")
	for _, tc := range []struct {
		name         string
		remove, stop error
	}{
		{"success", nil, nil}, {"remove fails", failure, nil}, {"stop fails", nil, failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			path, err := backgroundLogPath()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("keep on error"), 0600); err != nil {
				t.Fatal(err)
			}
			var steps []string
			step := func(name string, err error) func() error {
				return func() error { steps = append(steps, name); return err }
			}
			err = uninstallUnix(step("remove", tc.remove), step("stop", tc.stop), step("optional", failure), removeRunLog)
			if tc.remove != nil || tc.stop != nil {
				if !errors.Is(err, failure) || !reflect.DeepEqual(steps, []string{"remove", "stop"}) {
					t.Fatalf("steps %v, error %v", steps, err)
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != "keep on error" {
					t.Fatalf("log changed: %q, %v", data, err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(steps, []string{"remove", "stop", "optional"}) {
				t.Fatalf("steps %v, error %v", steps, err)
			}
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("log remains: %v", err)
			}
			if err := removeRunLog(); err != nil {
				t.Fatalf("already absent: %v", err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			if err := removeRunLog(); err == nil || !strings.Contains(err.Error(), path) {
				t.Fatalf("expected path in error for directory: %v", err)
			}
		})
	}
}
