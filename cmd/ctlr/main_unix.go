//go:build linux || darwin

package main

import (
	"context"
	"fmt"
	"os"
	"strings"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--background" {
		startConsole(context.Background(), false)
		return
	}
	defer beginRun(os.Args[1:])()
	exe = resolveExe()

	printVersionInfo()

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--startup":
			if err := stopTask(); err != nil {
				loge("Cannot stop: %v", err)
			}
			go finishStartupInstall()
			startConsole(context.Background(), false)
			return
		case "install":
			prepareErr, autostartErr := install(prepareInstall, installAutostart)
			if prepareErr != nil {
				loge("Cannot prepare installation: %v", prepareErr)
				os.Exit(1)
			}
			if autostartErr != nil {
				loge("Cannot configure autostart: %v", autostartErr)
			}
			fallthrough
		case "start":
		case "uninstall":
			if err := removeAutostart(); err != nil {
				loge("Cannot remove autostart: %v", err)
			}
			fallthrough
		case "stop":
			if err := stopTask(); err != nil {
				loge("Cannot stop: %v", err)
			}
			return
		case "console":
			if err := stopTask(); err != nil {
				loge("Cannot stop: %v", err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			startConsole(ctx, true)
			return
		}
	}

	printUsage()
	if err := stopTask(); err != nil {
		loge("Cannot stop: %v", err)
	}
	if err := startBackground(); err != nil {
		loge("%v", err)
		os.Exit(1)
	}

	fmt.Println("Started in the background.")
	printInputSourceLabels(inputSourceKeyNames(), len(os.Args) > 1 && os.Args[1] == "install")
}

func install(prepare func() (func(), error), autostart func() error) (prepareErr, autostartErr error) {
	afterInstall, err := prepare()
	if err != nil {
		return err, nil
	}
	if err := autostart(); err != nil {
		return nil, err
	}
	if afterInstall != nil {
		afterInstall()
	}
	return nil, nil
}

func printInputSourceLabels(keys [2]string, install bool) {
	labels, swapCommand := inputSourceLabels(install)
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
		if strings.HasPrefix(swapCommand, "kcmshell") {
			fmt.Printf("To swap the first two input sources, open KDE Keyboard settings,\nreorder the first two entries in Layouts, then click Apply:\n  %s\n", swapCommand)
		} else if strings.HasPrefix(swapCommand, "setxkbmap ") {
			fmt.Printf("To swap the first two input sources for this X11 session, run:\n  %s\n", swapCommand)
		} else {
			fmt.Printf("To swap the first two input sources, run:\n  %s\n", swapCommand)
		}
	}
}
