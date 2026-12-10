//go:build linux || darwin

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallFileRollback(t *testing.T) {
	for _, kind := range []string{"new", "existing", "updated", "replaced", "foreign", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "entry")
			want := "our content"
			switch kind {
			case "foreign", "existing":
				if kind == "foreign" {
					want = "their content"
				}
				if err := os.WriteFile(path, []byte(want), 0644); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink("missing", path); err != nil {
					t.Fatal(err)
				}
			}
			file, err := createInstallFile(path, "our content", 0644)
			conflict := kind == "foreign" || kind == "symlink"
			if conflict && !errors.Is(err, os.ErrExist) || !conflict && err != nil {
				t.Fatalf("publish: %v", err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "entry" {
				t.Fatalf("unexpected directory after publish: %v, %v", entries, err)
			}
			switch kind {
			case "updated":
				want = "new content"
				if err := os.WriteFile(path, []byte(want), 0644); err != nil {
					t.Fatal(err)
				}
			case "replaced":
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(want), 0644); err != nil {
					t.Fatal(err)
				}
			}
			var attempt installAttempt
			attempt.undo(file.remove)
			failure := errors.New("registration failed")
			got := attempt.rollback(failure)
			wantIncomplete := kind == "updated" || kind == "replaced"
			if !errors.Is(got, failure) || strings.Contains(got.Error(), "incomplete setup") != wantIncomplete {
				t.Fatalf("rollback: %v", got)
			}
			if kind == "symlink" {
				if link, err := os.Readlink(path); err != nil || link != "missing" {
					t.Fatalf("symlink = %q, %v", link, err)
				}
				return
			}
			data, err := os.ReadFile(path)
			if kind == "new" && !os.IsNotExist(err) || kind != "new" && (err != nil || string(data) != want) {
				t.Fatalf("after rollback = %q, %v", data, err)
			}
		})
	}
}
