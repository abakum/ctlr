package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxDistribution(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "etc-os-release")
	fallback := filepath.Join(dir, "usr-lib-os-release")
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(wantName, wantVersion string) {
		t.Helper()
		if name, version := linuxDistribution(primary, fallback); name != wantName || version != wantVersion {
			t.Fatalf("linuxDistribution() = %q, %q; want %q, %q", name, version, wantName, wantVersion)
		}
	}
	check("Linux", "")
	write(fallback, "NAME='Fallback Linux'\nVERSION_ID=12\n")
	check("Fallback Linux", "12")
	write(primary, `NAME="Linux \"Quoted\" \\ \$release"`+"\n")
	check(`Linux "Quoted" \ $release`, "")
	write(primary, "NAME=Escaped\\ Linux\nVERSION_ID='42.1'\n")
	check("Escaped Linux", "42.1")
	write(primary, "VERSION_ID=5\n")
	check("Linux", "5")
}
