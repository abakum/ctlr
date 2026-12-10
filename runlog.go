package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var runLog *os.File

// backgroundLogPath returns the log file of the latest background run.
func backgroundLogPath() (string, error) {
	dir, err := stateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ctlr.log"), nil
}

func openRunLog(logPath string, started time.Time, args []string, version string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open log file: %w", err)
	}
	argv, _ := json.Marshal(append([]string{}, args...))
	_, err = fmt.Fprintf(logFile, "%s args=%s\n%s\n", started.Format(time.RFC3339), argv, version)
	closeErr := logFile.Close()
	if err := errors.Join(err, closeErr); err != nil {
		return nil, fmt.Errorf("write log header: %w", err)
	}
	return os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0)
}

func beginRun(args []string, version string) func() {
	started := time.Now()
	printLastRun(os.Stdout)
	logPath, err := backgroundLogPath()
	if err == nil {
		runLog, err = openRunLog(logPath, started, args, version)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: run log unavailable: %v\n", err)
	}
	return func() {
		if runLog != nil {
			_ = runLog.Close()
		}
	}
}

func logo(format string, args ...any) {
	fmt.Fprintf(os.Stdout, format+"\n", args...)
}

func loge(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Print(msg)
	if runLog != nil {
		fmt.Fprintln(runLog, msg)
	}
}

// Each retry loop gets its own limit; unrelated and fatal errors go directly to loge.
func retryLog(interactive bool) func(string, ...any) {
	logged := false
	return func(format string, args ...any) {
		if interactive || !logged {
			loge(format, args...)
			logged = true
		}
	}
}

func startBackgroundProcess(cmd *exec.Cmd, logFile *os.File) error {
	if logFile != nil {
		cmd.Stderr = logFile
	}
	// With no Stdout, os/exec connects it to the null device.
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start in the background: %w", err)
	}
	return nil
}

// printLastRun reports the state of the previous run log.
func printLastRun(out io.Writer) {
	logPath, err := backgroundLogPath()
	if err != nil {
		fmt.Fprintf(out, "Last run: cannot locate log: %v\n", err)
		return
	}
	data, err := os.ReadFile(logPath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		fmt.Fprintf(out, "Last run (%s): no run log yet.\n", logPath)
	case err != nil:
		fmt.Fprintf(out, "Last run (%s): cannot read log: %v\n", logPath, err)
	case len(strings.TrimSpace(string(data))) == 0:
		fmt.Fprintf(out, "Last run (%s): no errors recorded.\n", logPath)
	default:
		fmt.Fprintf(out, "--- Last run (%s) ---\n%s\n--- End of last run ---\n", logPath, strings.TrimRight(string(data), "\n"))
	}
}
