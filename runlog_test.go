package main

import (
	"bytes"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testRunVersion = `/opt/ctlr 0.7.19 Built with go1.21.4, Debian GNU/Linux 12 (kernel 6.1.0-39-amd64) on amd64`

func TestFormatVersionInfo(t *testing.T) {
	for _, tt := range []struct{ path, osVersion, arch, want string }{
		{`C:\Users\user_\scoop\apps\ctlr\0.7.19\ctlr.exe`, "Windows 10.0.14393", "amd64", `C:\Users\user_\scoop\apps\ctlr\0.7.19\ctlr.exe 0.7.19 Built with go1.21.4, Windows 10.0.14393 on amd64`},
		{"/Applications/ctlr app/ctlr", "macOS 26.4.1 (25E253)", "arm64", "/Applications/ctlr app/ctlr 0.7.19 Built with go1.21.4, macOS 26.4.1 (25E253) on arm64"},
		{"/opt/ctlr", "Debian GNU/Linux 12 (kernel 6.1.0-39-amd64)", "amd64", testRunVersion},
		{"", "Linux unknown (kernel 6.1.0)", "amd64", "unknown 0.7.19 Built with go1.21.4, Linux unknown (kernel 6.1.0) on amd64"},
		{"/opt/ctlr\nnew", "Linux unknown (kernel unknown)", "amd64", `/opt/ctlr\nnew 0.7.19 Built with go1.21.4, Linux unknown (kernel unknown) on amd64`},
	} {
		if got := formatVersionInfo(tt.path, "0.7.19\n", "go1.21.4", tt.osVersion, tt.arch); got != tt.want {
			t.Errorf("formatVersionInfo(%q, %q) = %q, want %q", tt.path, tt.osVersion, got, tt.want)
		}
	}
}

func TestPrintLastRun(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("LocalAppData", dir)
	} else {
		t.Setenv("XDG_STATE_HOME", dir)
	}
	path := filepath.Join(dir, "ctlr", "ctlr.log")
	var out bytes.Buffer
	check := func(want string) {
		t.Helper()
		out.Reset()
		printLastRun(&out)
		if !strings.Contains(out.String(), "Last run ("+path+")") || !strings.Contains(out.String(), want) {
			t.Fatalf("Last run output = %q, want %q for %s", out.String(), want, path)
		}
	}
	check("no run log yet")
	file, err := openRunLog(path, time.Unix(0, 0).UTC(), nil, testRunVersion)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	const argsLine = "1970-01-01T00:00:00Z args=[]\n"
	check("\n" + argsLine + testRunVersion + "\n--- End of last run ---")
	if err := os.WriteFile(path, []byte(argsLine+"test startup failure\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("\n" + argsLine + "test startup failure\n--- End of last run ---")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	check("cannot read log")
}

func TestBackgroundRunLog(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"stderr only and truncate", "unavailable log", "process start failure"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if runtime.GOOS == "windows" {
				t.Setenv("LocalAppData", dir)
			} else {
				t.Setenv("XDG_STATE_HOME", dir)
			}
			path := filepath.Join(dir, "ctlr", "ctlr.log")
			if name == "unavailable log" {
				// A directory where the file belongs is not writable as a log,
				// even when the tests run with administrative privileges.
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("stale log"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(exe, "-test.run=^TestRunLogChild$")
			cmd.Env = append(os.Environ(), "CTLR_TEST_RUNLOG_CHILD=1")
			file, err := openRunLog(path, time.Unix(0, 0).UTC(), []string{"console", "one\ntwo"}, testRunVersion)
			if name == "unavailable log" {
				if err == nil {
					_ = file.Close()
					t.Fatal("opened a directory as a log file")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
			}
			const header = `1970-01-01T00:00:00Z args=["console","one\ntwo"]` + "\n" + testRunVersion + "\n"
			want := header + "XRecord failure 1\nswitch failure 1\nfatal startup error\n"
			if name == "process start failure" {
				cmd.Path = filepath.Join(dir, "missing-executable")
				if err := startBackgroundProcess(cmd, file); err != nil {
					if !strings.Contains(err.Error(), "cannot start in the background") {
						t.Fatal(err)
					}
					runLog = file
					t.Cleanup(func() { runLog = nil })
					loge("%v", err)
					want = header + err.Error() + "\n"
				} else {
					t.Fatal("missing executable started")
				}
			} else {
				if err := startBackgroundProcess(cmd, file); err != nil {
					t.Fatal(err)
				}
				if err := cmd.Wait(); err != nil {
					t.Fatal(err)
				}
			}
			if name == "unavailable log" {
				return
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := string(data); got != want {
				t.Fatalf("log = %q, want %q", got, want)
			}
		})
	}
}

func TestRunLogChild(t *testing.T) {
	mode := os.Getenv("CTLR_TEST_RUNLOG_CHILD")
	if mode == "" {
		return
	}
	log.SetFlags(0)
	interactive := mode == "console"
	logo("child stdout")
	xrecord, switcher := retryLog(interactive), retryLog(interactive)
	for i := 1; i <= 2; i++ {
		xrecord("XRecord failure %d", i)
		switcher("switch failure %d", i)
	}
	loge("fatal startup error")
}

func TestInteractiveRunLogStreams(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestRunLogChild$")
	cmd.Env = append(os.Environ(), "CTLR_TEST_RUNLOG_CHILD=console")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stdout), "child stdout\n") || strings.Contains(string(stdout), "failure") {
		t.Fatalf("unexpected stdout: %q", stdout)
	}
	const want = "XRecord failure 1\nswitch failure 1\nXRecord failure 2\nswitch failure 2\nfatal startup error\n"
	if got := stderr.String(); got != want {
		t.Fatalf("stderr = %q, want %q", got, want)
	}
}
