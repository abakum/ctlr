package main

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func operatingSystemVersion() string {
	name, version := linuxDistribution("/etc/os-release", "/usr/lib/os-release")
	var kernel string
	var info unix.Utsname
	if unix.Uname(&info) == nil {
		kernel, _, _ = strings.Cut(string(info.Release[:]), "\x00")
	}
	return fmt.Sprintf("%s %s (kernel %s)", name, knownVersion(version), knownVersion(kernel))
}

func linuxDistribution(primary, fallback string) (name, version string) {
	data, err := os.ReadFile(primary)
	if os.IsNotExist(err) {
		data, err = os.ReadFile(fallback)
	}
	name = "Linux"
	if err != nil {
		return name, ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "NAME":
			name = osReleaseValue(value)
			if name == "" {
				name = "Linux"
			}
		case "VERSION_ID":
			version = osReleaseValue(value)
		}
	}
	return name, version
}

func osReleaseValue(value string) string {
	value = strings.TrimSpace(value)
	var quote byte
	if len(value) > 0 && (value[0] == '\'' || value[0] == '"') {
		quote = value[0]
		if len(value) < 2 || value[len(value)-1] != quote {
			return ""
		}
		value = value[1 : len(value)-1]
	}
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\\' && quote != '\'' {
			if i+1 == len(value) {
				return ""
			}
			// In double quotes only shell-special characters lose the backslash.
			if quote == 0 || strings.ContainsRune("\\\"$`", rune(value[i+1])) {
				i++
				c = value[i]
			}
		} else if c == quote {
			return ""
		}
		out.WriteByte(c)
	}
	return out.String()
}
