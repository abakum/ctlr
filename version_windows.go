package main

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func operatingSystemVersion() string {
	major, minor, build := windows.RtlGetNtVersionNumbers()
	return fmt.Sprintf("Windows %d.%d.%d", major, minor, build)
}
