package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func offerInputGroup() {
	if os.Getuid() == 0 || os.Getuid() != os.Geteuid() {
		return
	}
	if _, err := unix.IoctlGetTermios(int(os.Stdin.Fd()), unix.TCGETS); err != nil {
		return
	}
	account, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return
	}
	group, err := user.LookupGroup("input")
	if err != nil {
		return
	}
	groups, err := account.GroupIds()
	if err != nil {
		return
	}
	if account.Gid == group.Gid {
		return
	}
	for _, gid := range groups {
		if gid == group.Gid {
			return
		}
	}
	fmt.Println("The input group grants broad access to keyboard and mouse events. Prefer device-specific access when possible.")
	fmt.Print("Press Y to run `sudo usermod -aG input \"$USER\"` [y/N]: ")
	answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil || !strings.EqualFold(strings.TrimSpace(answer), "y") {
		return
	}
	cmd := exec.Command("sudo", "usermod", "-aG", "input", "--", account.Username)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		loge("Cannot add %s to the input group: %v", account.Username, err)
		return
	}
	fmt.Println("Log out of the desktop and back in, then rerun ctlr console. Opening a new terminal is not enough.")
}

type evdevAccess struct {
	nodes, denied, keyboards, pointers int
	inputGroupMayHelp                  bool
}

func (access *evdevAccess) checkInputGroup(path string) {
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm()&0060 != 0060 {
		return
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	group, err := user.LookupGroupId(strconv.FormatUint(uint64(stat.Gid), 10))
	if err != nil || group.Name != "input" || os.Getegid() == int(stat.Gid) {
		return
	}
	groups, err := os.Getgroups()
	if err != nil {
		return
	}
	for _, gid := range groups {
		if gid == int(stat.Gid) {
			return
		}
	}
	access.inputGroupMayHelp = true
}

func (access evdevAccess) waylandHint() string {
	if access.nodes == 0 {
		return "Wayland: no /dev/input/event* devices found; check that the keyboard is connected and its device is visible in this session."
	}
	var hint string
	if access.keyboards == 0 {
		hint = "Wayland: no usable evdev keyboard found; global Ctrl taps are unavailable."
	} else if access.pointers == 0 {
		hint = "Wayland: no usable evdev pointer found; mouse buttons and scrolling may not cancel Ctrl taps."
	}
	if access.denied == 0 {
		return hint
	}
	if hint != "" {
		hint += "\n"
	}
	hint += "Wayland: some evdev devices denied access. ctlr currently needs read and write access to the relevant keyboard and pointer nodes. Ask your administrator for device-specific access; do not run ctlr as root."
	if access.inputGroupMayHelp && (access.keyboards == 0 || access.pointers == 0) {
		hint += "\nIf you accept the broad access to input events granted by the input group, run:\n  sudo usermod -aG input \"$USER\""
		if _, gnome := inputSourceDesktop(); gnome {
			hint += "\nSave your work, then run this in your GNOME session and confirm the logout:\n  gnome-session-quit --logout"
		}
		hint += "\nLog out of the desktop and back in, then rerun ctlr console. Opening a new terminal is not enough."
	}
	return hint
}
