//go:build linux

package main

import (
	"fmt"
	"os"
	"strings"
)

func isRDPClientProcess(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), "remmina")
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
