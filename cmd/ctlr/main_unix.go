//go:build linux || darwin

package main

import (
	"context"
	"fmt"
	"os"
)

func main() {
	exe = resolveExe()

	printVersionInfo()

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "install":
			if err := prepareInstall(); err != nil {
				fmt.Fprintf(os.Stderr, "Cannot prepare installation: %v\n", err)
				os.Exit(1)
			}
			if err := installAutostart(); err != nil {
				fmt.Printf("Cannot configure autostart: %v\n", err)
			}
			fallthrough
		case "start":
		case "uninstall":
			if err := removeAutostart(); err != nil {
				fmt.Printf("Cannot remove autostart: %v\n", err)
			}
			fallthrough
		case "stop":
			if err := stopTask(); err != nil {
				fmt.Printf("Cannot stop: %v\n", err)
			}
			return
		case "console":
			stopTask()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			startConsole(ctx)
			return
		}
	}

	printUsage()
	startBackground()

	fmt.Println("Started in the background.")
	printInputSourceLabels(inputSourceKeyNames())
}

func printInputSourceLabels(keys [2]string) {
	labels, swapCommand := inputSourceLabels()
	if labels[0] == "" {
		labels[0] = "First input source"
	}
	if labels[1] == "" {
		labels[1] = "Second input source"
	}
	width := len(keys[0])
	if len(keys[1]) > width {
		width = len(keys[1])
	}
	for i, key := range keys {
		fmt.Printf("%-*s -> %s\n", width, key, labels[i])
	}
	if swapCommand != "" {
		fmt.Printf("To swap the first two input sources, run:\n  %s\n", swapCommand)
	}
}
