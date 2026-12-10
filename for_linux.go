//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/godbus/dbus/v5"
	"github.com/grafov/evdev"
	"golang.org/x/sys/unix"
)

func resolveExe() string {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		if lp, err := exec.LookPath(os.Args[0]); err == nil {
			return lp
		} else if abs, err := filepath.Abs(os.Args[0]); err == nil {
			return abs
		}
		loge("Cannot locate executable: %v", err)
		os.Exit(1)
	}
	return exe
}

func printVersionInfo() {
	s := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		s = "Built with " + info.GoVersion
	}
	fmt.Println(Description, exe, VERSION, s, runtime.GOOS+"/"+runtime.GOARCH)
}

func playBeep(freq uint) {
	wavPath, err := generateWAVFile(freq, int(BeepDuration.Milliseconds()))
	if err != nil {
		fmt.Print("\a")
		return
	}
	defer os.Remove(wavPath)

	if _, err := exec.LookPath("paplay"); err == nil {
		cmd := exec.Command("paplay", wavPath)
		if err := cmd.Run(); err == nil {
			return
		}
	}

	if _, err := exec.LookPath("aplay"); err == nil {
		cmd := exec.Command("aplay", "-q", wavPath)
		if err := cmd.Run(); err == nil {
			return
		}
	}

	fmt.Print("\a")
}

// switchMethod stores the name of the layout switching method for logging.
var switchMethod string

// switchLayoutFunc caches the first successful layout switching method.
var switchLayoutFunc func(uint) error

func logSwitchMethod() {
	logo("Layout switching method: %s", switchMethod)
}

// GNOME probes its extensions on each tap, even while using its X11 fallback.
// Other sessions try KDE, standalone IBus, and X11 in that order.
func switchLayout(group uint) error {
	// Reuse the cached method if available.
	if switchLayoutFunc != nil {
		return switchLayoutFunc(group)
	}
	// Method 1: KDE D-Bus
	kdeErr := switchLayoutKDE(group)
	if kdeErr == nil {
		switchMethod = "KDE"
		switchLayoutFunc = switchLayoutKDE
		logSwitchMethod()
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
	gnome, err := detectGNOME(ctx)
	cancel()
	if err != nil {
		return err
	}
	if gnome {
		switchLayoutFunc = switchLayoutGNOME
		return switchLayoutGNOME(group)
	}

	// Method 2: IBus engine
	ibusErr := switchLayoutIBus(group)
	if ibusErr == nil {
		switchMethod = "IBus"
		switchLayoutFunc = switchLayoutIBus
		logSwitchMethod()
		return nil
	}
	if errors.Is(ibusErr, errIBusSourceMissing) {
		return ibusErr
	}

	// Method 3: setxkbmap (X11)
	x11Err := switchLayoutSetxkbmap(group)
	if x11Err == nil {
		switchMethod = "setxkbmap"
		switchLayoutFunc = switchLayoutSetxkbmap
		logSwitchMethod()
		return nil
	}

	return fmt.Errorf("no input source switched (KDE: %v; IBus: %v; X11: %v)", kdeErr, ibusErr, x11Err)
}

// switchLayoutKDE switches the layout through KDE D-Bus.
func switchLayoutKDE(group uint) error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("D-Bus connect: %v", err)
	}
	defer conn.Close()

	obj := conn.Object("org.kde.keyboard", "/Layouts")
	call := obj.Call("org.kde.KeyboardLayouts.setLayout", 0, group)
	if call.Err != nil {
		return fmt.Errorf("D-Bus setLayout(%d): %v", group, call.Err)
	}
	return nil
}

// getKeyCode looks up an evdev key code by name.
func getKeyCode(keysym string) (uint16, error) {
	for evdevKeyCode, evdevKeySym := range evdev.KEY {
		if evdevKeySym == "KEY_"+keysym {
			return uint16(evdevKeyCode), nil
		}
	}
	return 0, fmt.Errorf("keycode for KEY_%s not found", keysym)
}

// message carries an evdev transition or device state change.
type message struct {
	Device *evdev.InputDevice
	event  evdev.InputEvent
	added  bool
	reset  bool
	held   map[uint16]bool
	lost   bool
	ready  bool
}

func isKeyboard(device *evdev.InputDevice) bool {
	caps, ok := device.Capabilities["EV_KEY"]
	if !ok {
		return false
	}
	// A keyboard must have KEY_LEFTCTRL (29) and KEY_SPACE (57).
	_, hasCtrl := caps[29]
	_, hasSpace := caps[57]
	return hasCtrl && hasSpace
}

func isPointerButton(code uint16) bool {
	return code >= evdev.BTN_MOUSE && code <= evdev.BTN_TASK
}

func isScroll(code uint16) bool {
	// The evdev dependency predates REL_WHEEL_HI_RES and REL_HWHEEL_HI_RES.
	return code == evdev.REL_WHEEL || code == evdev.REL_HWHEEL || code == 0x0b || code == 0x0c
}

func cancelsCtrlTap(ev evdev.InputEvent) bool {
	return (ev.Type == evdev.EV_KEY && isPointerButton(ev.Code) && (ev.Value == 0 || ev.Value == 1)) ||
		(ev.Type == evdev.EV_REL && isScroll(ev.Code) && ev.Value != 0)
}

func isPointer(device *evdev.InputDevice) bool {
	for code := evdev.BTN_MOUSE; code <= evdev.BTN_TASK; code++ {
		if _, ok := device.Capabilities["EV_KEY"][code]; ok {
			return true
		}
	}
	for code := range device.Capabilities["EV_REL"] {
		if isScroll(uint16(code)) {
			return true
		}
	}
	return false
}

// inotifyEv is an inotify event sent over a channel.
type inotifyEv struct {
	name string
	mask uint32
}

// watchDevices scans for keyboards and pointing devices, then uses inotify to track devices
// being connected or disconnected without polling.
func watchDevices(ctx context.Context, inbox chan message, left, right uint16) {
	devices := make(map[string]*evdev.InputDevice)
	deviceLost := make(chan *evdev.InputDevice, 8)
	var initial []*evdev.InputDevice
	scanning := true
	addDevice := func(path string, device *evdev.InputDevice) {
		keyboard := isKeyboard(device)
		if devices[path] != nil || (!keyboard && !isPointer(device) && len(device.Capabilities["EV_KEY"]) == 0) {
			device.File.Close()
			return
		}
		kind := "Pointer"
		if keyboard {
			kind = "Keyboard"
		}
		logo("%s: %s (%s)", kind, device.Name, path)
		devices[path] = device
		if !sendInput(ctx, inbox, message{Device: device, added: true}) {
			device.File.Close()
			return
		}
		if scanning {
			initial = append(initial, device)
		} else {
			go listenEvents(ctx, device, inbox, deviceLost, left, right)
		}
	}

	// Subscribe before scanning so hotplug during the initial scan is not lost.
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err == nil {
		_, err = unix.InotifyAddWatch(fd, "/dev/input", unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_TO|unix.IN_MOVED_FROM)
		if err != nil {
			unix.Close(fd)
		}
	}
	watchErr := err

	paths, err := evdev.ListInputDevicePaths("/dev/input/event*")
	if err != nil {
		loge("evdev: list input devices: %v", err)
	}
	wayland := isWaylandSession()
	access := evdevAccess{nodes: len(paths)}
	for _, path := range paths {
		device, err := evdev.Open(path)
		if err != nil {
			if errors.Is(err, os.ErrPermission) {
				access.denied++
				loge("evdev: cannot open %s: %v", path, err)
				access.checkInputGroup(path)
			} else if !errors.Is(err, os.ErrNotExist) {
				loge("evdev: cannot open %s: %v", path, err)
			}
			continue
		}
		if isKeyboard(device) {
			access.keyboards++
		}
		if isPointer(device) {
			access.pointers++
		}
		addDevice(path, device)
	}
	if wayland {
		if hint := access.waylandHint(); hint != "" {
			loge("%s", hint)
		}
	} else if access.keyboards == 0 {
		loge("evdev: no accessible keyboard; XRecord may still capture X11 input")
	}

	scanning = false
	for _, device := range initial {
		go listenEvents(ctx, device, inbox, deviceLost, left, right)
	}
	if !sendInput(ctx, inbox, message{ready: true}) {
		if watchErr == nil {
			unix.Close(fd)
		}
		return
	}
	if watchErr != nil {
		loge("evdev: inotify: %v", watchErr)
	}

	// Read inotify events in a separate goroutine so the watcher can continue.
	var inotifyCh chan inotifyEv
	if watchErr == nil {
		inotifyCh = make(chan inotifyEv, 16)
		go func() {
			defer close(inotifyCh)
			defer unix.Close(fd)
			buf := make([]byte, unix.SizeofInotifyEvent+4096)
			for pollInput(ctx, fd) == nil {
				n, err := unix.Read(fd, buf)
				if err == unix.EAGAIN || err == unix.EINTR {
					continue
				}
				if err != nil {
					return // The descriptor was closed.
				}
				var offset uint32
				for offset < uint32(n) {
					event := (*unix.InotifyEvent)(unsafe.Pointer(&buf[offset]))
					nameLen := event.Len
					name := strings.TrimRight(string(buf[offset+unix.SizeofInotifyEvent:offset+unix.SizeofInotifyEvent+nameLen]), "\x00")
					if !sendInput(ctx, inotifyCh, inotifyEv{name: name, mask: event.Mask}) {
						return
					}
					offset += unix.SizeofInotifyEvent + nameLen
				}
			}
		}()
	}

	for {
		select {
		case <-ctx.Done():
			return
		case device := <-deviceLost:
			if devices[device.Fn] == device {
				delete(devices, device.Fn)
			}
		case ie, ok := <-inotifyCh:
			if !ok {
				inotifyCh = nil
				continue
			}
			if ie.mask&unix.IN_Q_OVERFLOW != 0 {
				// Lost hotplug events make the aggregate state untrustworthy.
				sendInput(ctx, inbox, message{})
				return
			}
			if !strings.HasPrefix(ie.name, "event") {
				continue
			}
			devicePath := "/dev/input/" + ie.name
			switch {
			case ie.mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0:
				time.Sleep(100 * time.Millisecond) // Wait for the device to become ready.
				device, err := evdev.Open(devicePath)
				if err != nil {
					continue
				}
				addDevice(devicePath, device)
			case ie.mask&(unix.IN_DELETE|unix.IN_MOVED_FROM) != 0:
				if device := devices[devicePath]; device != nil {
					delete(devices, devicePath)
					if !sendInput(ctx, inbox, message{Device: device, lost: true}) {
						return
					}
				}
			}
		}
	}
}

func sendInput[T any](ctx context.Context, inbox chan<- T, msg T) bool {
	select {
	case inbox <- msg:
		return true
	case <-ctx.Done():
		return false
	}
}

func pollInput(ctx context.Context, fd int) error {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for ctx.Err() == nil {
		n, err := unix.Poll(fds, 250)
		if err == unix.EINTR {
			continue
		}
		if n > 0 || err != nil {
			return err
		}
	}
	return ctx.Err()
}

func listenEvents(ctx context.Context, device *evdev.InputDevice, replyTo chan message, deviceLost chan *evdev.InputDevice, left, right uint16) {
	defer device.File.Close()
	defer func() {
		if ctx.Err() == nil {
			logo("Input device %s disconnected", device.Name)
			sendInput(ctx, replyTo, message{Device: device, lost: true})
			sendInput(ctx, deviceLost, device)
		}
	}()
	fd := int(device.File.Fd())
	if err := unix.SetNonblock(fd, true); err != nil {
		return
	}

	snapshot := func() bool {
		return sendInput(ctx, replyTo, message{Device: device, reset: true, held: evdevHeld(device, left, right)})
	}
	if !snapshot() {
		return
	}
	dropped := false
	for pollInput(ctx, fd) == nil {
		events, err := device.Read()
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil || len(events) == 0 {
			return
		}
		for _, ev := range events {
			if ev.Type == evdev.EV_SYN && ev.Code == evdev.SYN_DROPPED {
				dropped = true
				if !sendInput(ctx, replyTo, message{Device: device, reset: true}) {
					return
				}
			} else if dropped && ev.Type == evdev.EV_SYN && ev.Code == evdev.SYN_REPORT {
				dropped = false
				// EVIOCGKEY flushes queued EV_KEY events. Drop the rest of this
				// already-read batch as well, rather than replay it over the snapshot.
				if !snapshot() {
					return
				}
				break
			} else if !dropped && (ev.Type == evdev.EV_KEY || cancelsCtrlTap(ev)) {
				if !sendInput(ctx, replyTo, message{Device: device, event: ev}) {
					return
				}
			}
		}
	}
}

func keyName(code uint16) string {
	if name, ok := evdev.KEY[int(code)]; ok {
		return strings.TrimPrefix(name, "KEY_")
	}
	return fmt.Sprintf("KEY_%d", code)
}

func valueName(v int32) string {
	switch v {
	case 0:
		return "released"
	case 1:
		return "pressed"
	case 2:
		return "hold"
	default:
		return fmt.Sprintf("undefined(%d)", v)
	}
}

func listenKeyboards(ctx context.Context, leftCode, rightCode uint16, interactive bool) {
	var inbox chan message
	var stopEvdev context.CancelFunc
	defer func() {
		if stopEvdev != nil {
			stopEvdev()
		}
	}()
	var tracker linuxTapTracker
	evdevReady := false
	startEvdev := func() {
		if inbox != nil {
			return
		}
		var evdevCtx context.Context
		evdevCtx, stopEvdev = context.WithCancel(ctx)
		inbox = make(chan message, 32)
		tracker = linuxTapTracker{}
		evdevReady = false
		go watchDevices(evdevCtx, inbox, leftCode, rightCode)
	}
	var x11 chan xrecordMessage
	if usesX11Capture() {
		x11 = make(chan xrecordMessage)
		go listenX11Record(ctx, x11, interactive)
	} else {
		startEvdev()
	}
	logSwitchError := retryLog(interactive)

	for {
		completed := 0
		select {
		case <-ctx.Done():
			return
		case msg := <-x11:
			if msg.takeover != nil {
				if stopEvdev != nil {
					stopEvdev()
					stopEvdev = nil
				}
				inbox = nil
				close(msg.takeover)
			} else if msg.lost {
				startEvdev()
			} else if !msg.ready {
				completed = msg.position
			}
		case msg := <-inbox:
			switch {
			case msg.ready:
				evdevReady = true
				tracker.position = 0
			case msg.Device == nil:
				stopEvdev()
				inbox = nil
				startEvdev()
			case msg.lost:
				if _, exists := tracker.devices[msg.Device]; exists {
					delete(tracker.devices, msg.Device)
					tracker.position = 0
				}
			case msg.added:
				tracker.resetDevice(msg.Device, nil)
			case msg.reset:
				if _, exists := tracker.devices[msg.Device]; exists {
					tracker.resetDevice(msg.Device, msg.held)
				}
			default:
				if _, exists := tracker.devices[msg.Device]; !exists {
					continue
				}
				ev := msg.event
				position := linuxTapPosition(ev.Code, leftCode, rightCode)
				if interactive && ev.Type == evdev.EV_KEY && position != 0 {
					logo("%s code:%v(%s) %s", msg.Device.Name, ev.Code, keyName(ev.Code), valueName(ev.Value))
				}
				if !evdevReady {
					position = 0
				}
				completed = tracker.event(msg.Device, ev, evdevModifier(ev.Code, leftCode, rightCode), position)
			}
		}
		switch completed {
		case 1:
			playBeep(FreqLeft)
			forwardRemoteLayout(0, interactive)
			if err := switchLayout(0); err != nil {
				logSwitchError("Cannot select first input source: %v", err)
			} else {
				logo("Selected first input source")
			}
		case 2:
			playBeep(FreqRight)
			forwardRemoteLayout(1, interactive)
			if err := switchLayout(1); err != nil {
				logSwitchError("Cannot select second input source: %v", err)
			} else {
				logo("Selected second input source")
			}
		}
	}
}

func inputSourceKeyNames() [2]string { return [2]string{"Left Ctrl", "Right Ctrl"} }

func usesX11Capture() bool { return !isWaylandSession() && os.Getenv("DISPLAY") != "" }

func resolveDesktopSession() error {
	if !usesX11Capture() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// A package hook may retain DISPLAY but lose the Wayland session markers.
	if output, err := exec.CommandContext(ctx, "loginctl", "show-session", "self", "--property=Type", "--value").Output(); err == nil &&
		strings.TrimSpace(string(output)) == "wayland" {
		return os.Setenv("XDG_SESSION_TYPE", "wayland")
	}
	return nil
}

func checkBackgroundStart() error {
	if !usesX11Capture() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return checkX11Display(ctx, exe)
}

func checkX11Display(ctx context.Context, executable string) error {
	// XCB can block during connection setup; bound it in a subprocess.
	if err := exec.CommandContext(ctx, executable, "--probe-x11").Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errors.New("timed out connecting to the X11 display")
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return errors.New("cannot connect to the X11 display; check DISPLAY and X11 authorization")
		}
		return fmt.Errorf("cannot run X11 display check: %w", err)
	}
	return nil
}

func desktopSession() bool {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" ||
		(os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("WAYLAND_SOCKET") == "") {
		return false
	}
	kde, gnome := inputSourceDesktop()
	if !kde && !gnome {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), gnomeRequestTimeout)
	defer cancel()
	conn := inputSourceLabelBus(ctx)
	if conn == nil {
		return false
	}
	conn.Close()
	return true
}

func isInstalledTask(pid int) bool {
	proc := fmt.Sprintf("/proc/%d", pid)
	var info syscall.Stat_t
	if err := syscall.Stat(proc, &info); err != nil || info.Uid != uint32(os.Geteuid()) {
		return false
	}
	path, err := os.Readlink(filepath.Join(proc, "exe"))
	return err == nil && (path == exe || path == exe+" (deleted)")
}

func installAutostart() error {
	return installAutostartAttempt(nil)
}

func installAutostartAttempt(attempt *installAttempt) error {
	autostartDir := filepath.Join(os.Getenv("HOME"), ".config", "autostart")
	if err := os.MkdirAll(autostartDir, 0755); err != nil {
		return fmt.Errorf("could not create autostart directory: %v", err)
	}
	desktopPath := filepath.Join(autostartDir, "ctlr.desktop")
	content := autostartDesktopEntry()
	if attempt != nil {
		file, err := createInstallFile(desktopPath, content, 0644)
		attempt.undo(file.remove)
		if err != nil {
			return fmt.Errorf("could not create .desktop file: %w", err)
		}
	} else if err := os.WriteFile(desktopPath, []byte(content), 0644); err != nil {
		return fmt.Errorf("could not create .desktop file: %w", err)
	}

	fmt.Printf("Autostart installed: %s\n", desktopPath)
	return nil
}

func autostartDesktopEntry() string {
	// Quote the Exec argument, then escape it for the Desktop Entry value.
	execArg := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`).Replace(exe) + `"`
	if strings.ContainsAny(exe, "%=") {
		// GLib checks argv[0] before expanding %%, and the spec forbids '=' there.
		// Pass the path as an argument, never as part of the shell script.
		execArg = `/bin/sh -c "exec \"\$@\"" sh ` + execArg
	}
	execValue := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`).Replace(execArg)

	return fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=ctlr
Comment=%s
Exec=%s --startup
Terminal=false
Hidden=false
`, Description, execValue)
}

func removeDefaultBindings() error { return nil }

func removeAutostart(strict bool) error {
	autostartDir := filepath.Join(os.Getenv("HOME"), ".config", "autostart")
	desktopPath := filepath.Join(autostartDir, "ctlr.desktop")

	var err error
	remove := true
	if strict {
		remove, err = canRemoveAutostartFile(desktopPath, autostartDesktopEntry())
	}
	if err == nil && remove {
		err = os.Remove(desktopPath)
	}
	if err != nil && !os.IsNotExist(err) {
		err = fmt.Errorf("could not remove .desktop file: %w", err)
	} else {
		if remove && err == nil {
			fmt.Printf("Autostart removed: %s\n", desktopPath)
		}
		err = nil
	}
	if pendingErr := setGNOMEShortcutsPending(false); pendingErr != nil {
		err = errors.Join(err, fmt.Errorf("could not cancel pending GNOME shortcut setup: %w", pendingErr))
	}
	if extensionErr := uninstallGNOMEExtension(); extensionErr != nil {
		err = errors.Join(err, fmt.Errorf("could not remove the ctlr GNOME extension: %w", extensionErr))
	}
	kde, gnome := inputSourceDesktop()
	if shortcutErr := uninstallGNOMEShortcuts(context.Background(), strict && gnome); shortcutErr != nil {
		err = errors.Join(err, fmt.Errorf("could not remove the ctlr GNOME shortcuts: %w", shortcutErr))
	}
	if shortcutErr := uninstallKDEShortcuts(strict && kde); shortcutErr != nil {
		err = errors.Join(err, fmt.Errorf("could not remove the ctlr KDE shortcuts: %w", shortcutErr))
	}
	return err
}

func startConsole(ctx context.Context, interactive bool) {
	if interactive {
		offerInputGroup()
	}
	// Look up the key codes.
	leftCode, err := getKeyCode("LEFTCTRL")
	if err != nil {
		loge("LEFTCTRL key code not found: %v", err)
		os.Exit(1)
	}
	rightCode, err := getKeyCode("RIGHTCTRL")
	if err != nil {
		loge("RIGHTCTRL key code not found: %v", err)
		os.Exit(1)
	}

	fmt.Printf("LEFTCTRL=%d RIGHTCTRL=%d\n", leftCode, rightCode)

	// Handle signals for graceful shutdown.
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigChan
		fmt.Println("\nShutdown signal received...")
		os.Exit(0)
	}()

	if interactive {
		fmt.Println("Running in the console")
		printInputSourceLabels(inputSourceKeyNames(), false)
		fmt.Println("Press Ctrl+C to stop")
	}

	listenKeyboards(ctx, leftCode, rightCode, interactive)
}

func printUsage() {
	fmt.Println("Available commands: install, start, uninstall, stop, console")
	fmt.Println("start: stop any running instance and start in the background")
	if _, gnome := inputSourceDesktop(); gnome {
		fmt.Println("install: install and enable the GNOME input source extension if needed, add autostart, and restart ctlr in the background.")
		fmt.Println("uninstall: remove autostart, the ctlr GNOME extension, and the ctlr layout shortcuts, and stop the running instance")
	} else {
		fmt.Println("install: add an autostart entry in ~/.config/autostart/ and restart in the background.")
		fmt.Println("uninstall: remove autostart and the ctlr layout shortcuts, and stop the running instance")
	}
	fmt.Println("No command or an unknown command: stop any running instance and start in the background")
	fmt.Println("console: run in the console for debugging")
}
