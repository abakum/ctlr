package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func operatingSystemVersion() string {
	version, _ := unix.Sysctl("kern.osproductversion")
	build, _ := unix.Sysctl("kern.osversion")
	if version == "" || build == "" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if output, err := exec.CommandContext(ctx, "/usr/bin/sw_vers").Output(); err == nil {
			for _, line := range strings.Split(string(output), "\n") {
				key, value, _ := strings.Cut(line, ":")
				switch {
				case key == "ProductVersion" && version == "":
					version = strings.TrimSpace(value)
				case key == "BuildVersion" && build == "":
					build = strings.TrimSpace(value)
				}
			}
		}
	}
	return fmt.Sprintf("macOS %s (%s)", knownVersion(version), knownVersion(build))
}
