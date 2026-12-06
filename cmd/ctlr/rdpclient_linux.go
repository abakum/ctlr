//go:build linux

package main

import (
	"fmt"
	"os"
	"strings"
)

func isRDPClientProcess(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "remmina", "krdc":
		return true
	}
	return false
}

func isRDPClientWindowClass(process, value string) bool {
	switch strings.ToLower(strings.TrimSpace(process)) {
	case "remmina":
		return isRemminaWindowClass(value)
	case "krdc":
		// Qt uses the executable as instance; KDE installations may use the
		// desktop application ID as class instead of the legacy application name.
		instance, rest, ok := strings.Cut(value, "\x00")
		class, end, terminated := strings.Cut(rest, "\x00")
		return ok && terminated && end == "" && strings.EqualFold(instance, "krdc") &&
			(strings.EqualFold(class, "krdc") || strings.EqualFold(class, "org.kde.krdc"))
	}
	return false
}

func isRemminaWindowClass(value string) bool {
	instance, rest, ok := strings.Cut(value, "\x00")
	class, end, terminated := strings.Cut(rest, "\x00")
	return ok && terminated && end == "" && isRemminaClassPart(instance) && isRemminaClassPart(class)
}

func isRemminaClassPart(name string) bool {
	return strings.EqualFold(name, "org.remmina.Remmina") || strings.EqualFold(name, "remmina")
}

func isRDPClientWindowType(process string, types []uint32, normal uint32) bool {
	if normal == 0 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(process)) {
	case "krdc":
		// EWMH types are ordered by preference. Do not accept a dialog/tool
		// merely because NORMAL occurs later as its fallback. With no type,
		// EWMH defaults a non-transient window to NORMAL (checked by caller).
		return len(types) == 0 || types[0] == normal
	case "remmina":
		return len(types) == 1 && types[0] == normal
	}
	return false
}

func processName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	if err != nil {
		return ""
	}
	return string(data)
}
