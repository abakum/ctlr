//go:build linux || darwin || windows

package main

import (
	_ "embed"
	"fmt"
	"runtime"
	"strings"
)

const Description = "ctlr Keyboard Layout Switcher"

//go:embed VERSION
var VERSION string

func versionInfo(path string) string {
	return formatVersionInfo(path, VERSION, runtime.Version(), operatingSystemVersion(), runtime.GOARCH)
}

func formatVersionInfo(path, version, goVersion, osVersion, arch string) string {
	line := fmt.Sprintf("%s %s Built with %s, %s on %s", knownVersion(path), strings.TrimSpace(version), goVersion, osVersion, arch)
	return strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(line)
}

func knownVersion(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}
