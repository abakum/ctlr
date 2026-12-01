package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAutostartUsesStartup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	previousExe := exe
	t.Cleanup(func() { exe = previousExe })
	exe = "/opt/ctlr tools/ctlr"

	if err := installAutostart(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(home, ".config", "autostart", "ctlr.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	const want = `Exec="/opt/ctlr tools/ctlr" --startup`
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "Exec=") {
			if line != want {
				t.Fatalf("got %q, want %q", line, want)
			}
			return
		}
	}
	t.Fatalf("no Exec entry in ctlr.desktop:\n%s", data)
}
