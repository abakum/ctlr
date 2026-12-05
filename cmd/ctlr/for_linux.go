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

// message pairs a device with its events for delivery over a channel.
type message struct {
	Device *evdev.InputDevice
	Events []evdev.InputEvent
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
func watchDevices(ctx context.Context, inbox chan message) {
	devices := make(map[string]*evdev.InputDevice)
	deviceLost := make(chan string, 8)
	addDevice := func(path string, device *evdev.InputDevice) {
		keyboard := isKeyboard(device)
		if devices[path] != nil || (!keyboard && !isPointer(device)) {
			device.File.Close()
			return
		}
		kind := "Pointer"
		if keyboard {
			kind = "Keyboard"
		}
		logo("%s: %s (%s)", kind, device.Name, path)
		devices[path] = device
		go listenEvents(ctx, path, device, keyboard, inbox, deviceLost)
	}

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

	// Use inotify to watch for devices being added or removed.
	fd, err := unix.InotifyInit()
	if err != nil {
		loge("evdev: inotify: %v", err)
		return
	}
	defer unix.Close(fd)

	_, err = unix.InotifyAddWatch(fd, "/dev/input",
		unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_TO)
	if err != nil {
		loge("evdev: inotify: %v", err)
		return
	}

	// Read inotify events in a separate goroutine so the watcher can continue.
	inotifyCh := make(chan inotifyEv, 16)
	go func() {
		defer close(inotifyCh)
		buf := make([]byte, unix.SizeofInotifyEvent+4096)
		for {
			n, err := unix.Read(fd, buf)
			if err != nil {
				return // The descriptor was closed.
			}
			var offset uint32
			for offset < uint32(n) {
				event := (*unix.InotifyEvent)(unsafe.Pointer(&buf[offset]))
				nameLen := event.Len
				if nameLen > 0 {
					name := string(buf[offset+unix.SizeofInotifyEvent : offset+unix.SizeofInotifyEvent+nameLen])
					name = strings.TrimRight(name, "\x00")
					inotifyCh <- inotifyEv{name: name, mask: event.Mask}
				}
				offset += unix.SizeofInotifyEvent + nameLen
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return // Closing the descriptor on return lets the reader exit.
		case name := <-deviceLost:
			delete(devices, name)
		case ie, ok := <-inotifyCh:
			if !ok {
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
			case ie.mask&unix.IN_DELETE != 0:
				delete(devices, devicePath)
			}
		}
	}
}

func listenEvents(ctx context.Context, name string, device *evdev.InputDevice, keyboard bool, replyTo chan message, deviceLost chan string) {
	// Close the device file on cancellation so Read returns an error.
	go func() {
		<-ctx.Done()
		device.File.Close()
	}()

	for {
		events, err := device.Read()
		if err != nil || len(events) == 0 {
			select {
			case <-ctx.Done():
				// Normal shutdown.
			default:
				logo("Input device %s disconnected", device.Name)
				deviceLost <- name
			}
			return
		}
		if !keyboard {
			pointerEvents := events[:0]
			for _, ev := range events {
				if cancelsCtrlTap(ev) {
					pointerEvents = append(pointerEvents, ev)
				}
			}
			if len(pointerEvents) == 0 {
				continue
			}
			events = pointerEvents
		}
		select {
		case replyTo <- message{Device: device, Events: events}:
		case <-ctx.Done():
			return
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

// trackCtrlTap returns the pending and completed positions, using 0 for neither.
func trackCtrlTap(pending int, ev evdev.InputEvent, leftCode, rightCode uint16) (int, int) {
	if cancelsCtrlTap(ev) {
		return 0, 0
	}
	if ev.Type != evdev.EV_KEY || isPointerButton(ev.Code) {
		return pending, 0
	}
	position := 0
	if ev.Code == leftCode {
		position = 1
	} else if ev.Code == rightCode {
		position = 2
	}
	switch ev.Value {
	case 1:
		return position, 0
	case 0:
		if pending == position {
			return 0, position
		}
		return 0, 0
	default:
		return pending, 0
	}
}

func listenKeyboards(ctx context.Context, leftCode, rightCode uint16, interactive bool) {
	inbox := make(chan message, 8)

	go watchDevices(ctx, inbox)
	go listenX11Record(ctx, inbox, interactive)
	logSwitchError := retryLog(interactive)

	var useGroup int
	var prevKey evdev.InputEvent
	var prevKeyTime time.Time

	for {
		var msg message
		select {
		case <-ctx.Done():
			return
		case msg = <-inbox:
		}
		for _, ev := range msg.Events {
			if cancelsCtrlTap(ev) {
				if interactive && useGroup != 0 {
					logo("Mouse button or scroll canceled the Ctrl tap")
				}
				useGroup, _ = trackCtrlTap(useGroup, ev, leftCode, rightCode)
				continue
			}
			if ev.Type != evdev.EV_KEY || isPointerButton(ev.Code) {
				continue
			}
			// Skip duplicates (same key+state from evdev and X11)
			now := time.Now()
			if prevKey.Code == ev.Code && prevKey.Value == ev.Value && now.Sub(prevKeyTime) < debounceMs*time.Millisecond {
				continue
			}
			prevKey = ev
			prevKeyTime = now

			if interactive && (ev.Code == leftCode || ev.Code == rightCode) {
				name := "X11"
				if msg.Device != nil {
					name = msg.Device.Name
				}
				logo("%s type:%v code:%v(%s) %s", name, ev.Type, ev.Code, keyName(ev.Code), valueName(ev.Value))
			}

			var completed int
			useGroup, completed = trackCtrlTap(useGroup, ev, leftCode, rightCode)
			switch completed {
			case 1:
				playBeep(FreqLeft)
				if err := switchLayout(0); err != nil {
					logSwitchError("Cannot select first input source: %v", err)
				} else {
					logo("Selected first input source")
				}
			case 2:
				playBeep(FreqRight)
				if err := switchLayout(1); err != nil {
					logSwitchError("Cannot select second input source: %v", err)
				} else {
					logo("Selected second input source")
				}
			}
		}
	}
}

func inputSourceKeyNames() [2]string { return [2]string{"Left Ctrl", "Right Ctrl"} }

func installAutostart() error {
	autostartDir := filepath.Join(os.Getenv("HOME"), ".config", "autostart")
	if err := os.MkdirAll(autostartDir, 0755); err != nil {
		return fmt.Errorf("could not create autostart directory: %v", err)
	}

	// Quote the Exec argument, then escape it for the Desktop Entry value.
	execArg := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`).Replace(exe) + `"`
	if strings.ContainsAny(exe, "%=") {
		// GLib checks argv[0] before expanding %%, and the spec forbids '=' there.
		// Pass the path as an argument, never as part of the shell script.
		execArg = `/bin/sh -c "exec \"\$@\"" sh ` + execArg
	}
	execValue := strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`).Replace(execArg)

	desktopPath := filepath.Join(autostartDir, "ctlr.desktop")
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=ctlr
Comment=%s
Exec=%s --startup
Terminal=false
Hidden=false
`, Description, execValue)

	if err := os.WriteFile(desktopPath, []byte(content), 0644); err != nil {
		return fmt.Errorf("could not create .desktop file: %v", err)
	}

	fmt.Printf("Autostart installed: %s\n", desktopPath)
	return nil
}

func removeAutostart() error {
	autostartDir := filepath.Join(os.Getenv("HOME"), ".config", "autostart")
	desktopPath := filepath.Join(autostartDir, "ctlr.desktop")

	err := os.Remove(desktopPath)
	if err != nil && !os.IsNotExist(err) {
		err = fmt.Errorf("could not remove .desktop file: %w", err)
	} else {
		fmt.Printf("Autostart removed: %s\n", desktopPath)
		err = nil
	}
	if pendingErr := setGNOMEShortcutsPending(false); pendingErr != nil {
		err = errors.Join(err, fmt.Errorf("could not cancel pending GNOME shortcut setup: %w", pendingErr))
	}
	if extensionErr := uninstallGNOMEExtension(); extensionErr != nil {
		err = errors.Join(err, fmt.Errorf("could not remove the ctlr GNOME extension: %w", extensionErr))
	}
	if shortcutErr := uninstallGNOMEShortcuts(context.Background()); shortcutErr != nil {
		err = errors.Join(err, fmt.Errorf("could not remove the ctlr GNOME shortcuts: %w", shortcutErr))
	}
	if shortcutErr := uninstallKDEShortcuts(); shortcutErr != nil {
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
		fmt.Println("Running in the console (evdev)")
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
