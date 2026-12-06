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
		// KRDC's application name and Qt XCB's default instance name are krdc.
		instance, rest, ok := strings.Cut(value, "\x00")
		class, end, terminated := strings.Cut(rest, "\x00")
		return ok && terminated && end == "" && strings.EqualFold(instance, "krdc") && strings.EqualFold(class, "krdc")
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
