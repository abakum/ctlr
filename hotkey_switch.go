//go:build linux || darwin || windows

package main

import (
	"fmt"
	"time"
)

const (
	FirstDirect     = 0x100
	LastDirect      = 0x11F
	CtrlDigits      = 0xC002
	CtrlShiftDigits = 0xC006
	AltShiftDigits  = 0xC005

	vkShift     = 0x10
	vkControl   = 0x11
	vkAlt       = 0x12
	vkSpace     = 0x20
	vkLeftWin   = 0x5B
	vkRightWin  = 0x5C
	vkLeftShift = 0xA0
	vkLeftCtrl  = 0xA2
	vkRightCtrl = 0xA3
	vkLeftAlt   = 0xA4
	keyExtended = 1
	keyUp       = 2
)

type Hotkey struct {
	Slot, Modifiers, VK uint32
	HKL                 uintptr
}

func Supported(h Hotkey) bool {
	// Other masks need verification against Windows before use.
	return (h.Modifiers == CtrlDigits || h.Modifiers == CtrlShiftDigits || h.Modifiers == AltShiftDigits) && h.VK >= '0' && h.VK <= '9'
}

func (h Hotkey) Shortcut() string {
	switch h.Modifiers {
	case CtrlShiftDigits:
		return fmt.Sprintf("Ctrl+Shift+%c", h.VK)
	case AltShiftDigits:
		return fmt.Sprintf("Left Alt+Shift+%c", h.VK)
	default:
		return fmt.Sprintf("Ctrl+%c", h.VK)
	}
}

func Conflicts(a, b Hotkey) bool {
	return a.VK != 0 && a.VK == b.VK && (a.Modifiers == b.Modifiers || !Supported(a) || !Supported(b))
}

type keyEvent struct {
	vk    uint16
	flags uint32
}

func chord(modifier, key uint16, flags uint32) []keyEvent {
	return []keyEvent{{modifier, flags}, {key, 0}, {key, keyUp}, {modifier, flags | keyUp}}
}

type binding struct {
	hotkey Hotkey
	events []keyEvent
	reason string
}

type switchOps struct {
	readHotkey    func(uint32) (Hotkey, bool)
	foreground    func() uintptr
	class         func(uintptr) string
	threadProcess func(uintptr) (tid, pid uint32)
	previous      func(uintptr) uintptr
	activate      func(uintptr) bool
	held          func(uint16) bool
	layouts       func() ([]uintptr, error)
	threadLayout  func(uint32) uintptr
	isRDPClient   func(uintptr) bool
	send          func([]keyEvent) (int, error)
	now           func() time.Time
	sleep         func(time.Duration)
}

type Switcher struct {
	pair     [2]uintptr
	bindings [2]binding
	profile  func([2]uintptr) error
	logf     func(string, ...any)
	ops      switchOps
}

type Foreground struct {
	Window uintptr
	owner  uintptr
	pid    uint32
}

func captureForeground(window uintptr, class func(uintptr) string, rootOwner func(uintptr) uintptr, threadProcess func(uintptr) (uint32, uint32)) Foreground {
	f := Foreground{Window: window}
	if window != 0 && class(window) == "tooltips_class32" {
		owner := rootOwner(window)
		if owner != 0 && taskbarClass(class(owner)) {
			tid, pid := threadProcess(window)
			ownerTID, ownerPID := threadProcess(owner)
			if tid != 0 && ownerTID != 0 && pid != 0 && pid == ownerPID {
				f.owner, f.pid = owner, pid
			}
		}
	}
	return f
}

func newSwitcher(pair [2]uintptr, profile func([2]uintptr) error, logf func(string, ...any), ops switchOps) *Switcher {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	s := &Switcher{pair: pair, profile: profile, logf: logf, ops: ops}
	var active []Hotkey
	for slot := uint32(FirstDirect); slot <= LastDirect; slot++ {
		if h, ok := ops.readHotkey(slot); ok {
			active = append(active, h)
		}
	}
	for index, hkl := range pair {
		b := &s.bindings[index]
		b.reason = "no active direct assignment for this HKL"
		if hkl <= 1 {
			continue
		}
		for _, h := range active {
			if h.HKL != hkl {
				continue
			}
			if !Supported(h) {
				if b.hotkey.Slot == 0 && b.reason != "conflicting active direct assignment" {
					b.reason = "direct assignment uses an unsupported combination"
				}
				continue
			}
			conflict := false
			for _, other := range active {
				if Conflicts(h, other) && (other.HKL != hkl || !Supported(other)) {
					conflict = true
					break
				}
			}
			if conflict {
				if b.hotkey.Slot == 0 {
					b.reason = "conflicting active direct assignment"
				}
				continue
			}
			if b.hotkey.Slot != 0 && h.Modifiers != CtrlDigits {
				continue
			}
			b.hotkey = h
			b.reason = ""
			modifier, flags := uint16(vkLeftCtrl), uint32(0)
			if h.Modifiers == AltShiftDigits {
				modifier = vkLeftAlt
			} else if index == 1 {
				modifier, flags = vkRightCtrl, keyExtended
			}
			key := uint16(h.VK)
			if h.Modifiers == CtrlDigits {
				b.events = chord(modifier, key, flags)
				break
			}
			b.events = []keyEvent{{modifier, flags}, {vkLeftShift, 0}, {key, 0}, {key, keyUp}, {vkLeftShift, keyUp}, {modifier, flags | keyUp}}
		}
	}
	return s
}

func (s *Switcher) PrintBindings(logf func(string, ...any)) {
	if logf == nil {
		return
	}
	for index, b := range s.bindings {
		if b.hotkey.Slot == 0 {
			logf("Layout %d (HKL 0x%X): %s.\n", index+1, s.pair[index], b.reason)
		} else {
			logf("Layout %d (HKL 0x%X): %s (slot 0x%X).\n", index+1, s.pair[index], b.hotkey.Shortcut(), b.hotkey.Slot)
		}
	}
}

// Switch uses the common direct-shortcut route and the guarded Win+Space fallback.
func (s *Switcher) Switch(index int, foreground Foreground) {
	s.switchLayout(index, foreground, true)
}

// SwitchDirect only sends a verified direct shortcut to the exact foreground window.
func (s *Switcher) SwitchDirect(index int, foreground uintptr) {
	s.switchLayout(index, Foreground{Window: foreground}, false)
}

func (s *Switcher) switchLayout(index int, snapshot Foreground, common bool) {
	tapped := snapshot.Window
	if index < 0 || index >= len(s.pair) || tapped == 0 || s.pair[index] <= 1 {
		return
	}
	o := s.ops
	// The asynchronous state is updated after the low-level hook returns.
	if common {
		for deadline := o.now().Add(20 * time.Millisecond); o.held(vkControl); o.sleep(time.Millisecond) {
			if !o.now().Before(deadline) {
				s.logf("Skipped: Windows still reports Ctrl held after 20 ms.\n")
				return
			}
		}
	}
	active := o.foreground()
	class := o.class(active)
	var shellPID uint32
	switch {
	case class == "":
		s.logf("Skipped: cannot identify the window at Ctrl release.\n")
		return
	case common && snapshot.owner != 0:
		if (active != tapped || class != "tooltips_class32") && (active != snapshot.owner || !taskbarClass(class)) {
			s.logf("Skipped: foreground changed since Ctrl release.\n")
			return
		}
		if tid, pid := o.threadProcess(active); tid == 0 || pid != snapshot.pid {
			s.logf("Skipped: the taskbar process changed since Ctrl release.\n")
			return
		}
		shellPID = snapshot.pid
	case active != tapped:
		s.logf("Skipped: foreground changed since Ctrl release.\n")
		return
	case common && taskbarClass(class):
		tid, pid := o.threadProcess(tapped)
		if tid == 0 || pid == 0 {
			s.logf("Skipped: cannot identify the taskbar process.\n")
			return
		}
		shellPID = pid
	case common && class == "tooltips_class32":
		s.logf("Skipped: the foreground tooltip does not have a verified taskbar owner.\n")
		return
	}

	b := s.bindings[index]
	rdpKey := uint16('1' + index)
	var direct bool
	if b.hotkey.Slot != 0 {
		live, ok := o.readHotkey(b.hotkey.Slot)
		direct = ok && live == b.hotkey
	}
	if common && active == tapped && !(direct && b.hotkey.Modifiers == CtrlDigits && uint16(b.hotkey.VK) == rdpKey) &&
		o.isRDPClient != nil && o.isRDPClient(active) {
		modifier, flags := uint16(vkLeftCtrl), uint32(0)
		if index == 1 {
			modifier, flags = vkRightCtrl, keyExtended
		}
		s.send(active, 0, chord(modifier, rdpKey, flags), 0)
		return
	}

	if b.hotkey.Slot != 0 {
		if direct {
			if shellPID != 0 {
				// Do not move focus when a modifier or shortcut key is held.
				if !s.keysReleased(uint16(b.hotkey.VK)) {
					return
				}
				active = s.taskbarTooltip(active, shellPID, uint16(b.hotkey.VK))
				if active == 0 {
					return
				}
			}
			s.send(active, shellPID, b.events, 0)
			return
		}
		s.logf("Selected slot 0x%X changed; restart to select a new direct shortcut.\n", b.hotkey.Slot)
		if !s.keysReleased(uint16(b.hotkey.VK)) {
			return
		}
	}
	if !common || s.profile == nil {
		s.logf("Skipped: no usable direct shortcut; Win+Space is unavailable on this route.\n")
		return
	}
	if !s.keysReleased(vkSpace) {
		return
	}
	if err := s.profile(s.pair); err != nil {
		s.logf("Skipped Win+Space: %v.\n", err)
		return
	}
	layouts, err := o.layouts()
	if err != nil || s.pair[0] == s.pair[1] || len(layouts) != 2 ||
		!((layouts[0] == s.pair[0] && layouts[1] == s.pair[1]) || (layouts[0] == s.pair[1] && layouts[1] == s.pair[0])) {
		s.logf("Skipped Win+Space: loaded keyboard layouts do not confirm the startup pair.\n")
		return
	}
	other := s.pair[1-index]
	if other <= 1 {
		return
	}
	if shellPID != 0 {
		if o.foreground() != active {
			s.logf("Skipped taskbar Win+Space: foreground changed during profile validation.\n")
			return
		}
		if !s.checkWinSpaceLayout("taskbar foreground", active, shellPID, other) {
			return
		}
		active = s.taskbarTooltip(active, shellPID, vkSpace)
		if active == 0 {
			return
		}
	}
	s.send(active, shellPID, chord(vkLeftWin, vkSpace, keyExtended), other)
}

func taskbarClass(class string) bool {
	return class == "Shell_TrayWnd" || class == "Shell_SecondaryTrayWnd"
}

func (s *Switcher) taskbarTooltip(start uintptr, shellPID uint32, key uint16) uintptr {
	o := s.ops
	var seen [32]uintptr
	for i, w := 0, start; i < len(seen) && w != 0; i, w = i+1, o.previous(w) {
		for _, old := range seen[:i] {
			if old == w {
				s.logf("Skipped taskbar shortcut: a cycle was found in the Z-order search.\n")
				return 0
			}
		}
		seen[i] = w
		if o.class(w) != "tooltips_class32" {
			continue
		}
		if !s.keysReleased(key) {
			return 0
		}
		if tid, pid := o.threadProcess(w); tid == 0 || pid != shellPID {
			continue
		}
		if o.foreground() != start {
			s.logf("Skipped taskbar shortcut: foreground changed during the Z-order search.\n")
			return 0
		}
		if w == start {
			return w
		}
		if !o.activate(w) {
			s.logf("Skipped taskbar shortcut: tooltip activation was refused.\n")
			return 0
		}
		for deadline := o.now().Add(40 * time.Millisecond); ; o.sleep(time.Millisecond) {
			active := o.foreground()
			if active == w {
				return w
			}
			if (active != start && active != 0) || !o.now().Before(deadline) {
				s.logf("Skipped taskbar shortcut: tooltip foreground was not confirmed.\n")
				return 0
			}
		}
	}
	s.logf("Skipped taskbar shortcut: no same-process tooltip found in the Z-order search.\n")
	return 0
}

func (s *Switcher) keysReleased(key uint16) bool {
	for _, vk := range [...]uint16{vkControl, vkShift, vkAlt, vkLeftWin, vkRightWin, key} {
		if s.ops.held(vk) {
			s.logf("Skipped: virtual key 0x%X is held.\n", vk)
			return false
		}
	}
	return true
}

func (s *Switcher) checkWinSpaceLayout(label string, window uintptr, shellPID uint32, fromHKL uintptr) bool {
	tid, pid := s.ops.threadProcess(window)
	var hkl uintptr
	if tid != 0 && (shellPID == 0 || pid == shellPID) {
		hkl = s.ops.threadLayout(tid)
	}
	if shellPID != 0 {
		s.logf("Taskbar Win+Space: %s HWND=0x%X PID=%d TID=%d HKL=0x%08X; expected source HKL=0x%08X.\n", label, window, pid, tid, hkl, fromHKL)
	}
	if hkl != fromHKL {
		s.logf("Skipped Win+Space (%s): target is already active or the current HKL is unknown.\n", label)
		return false
	}
	return true
}

func (s *Switcher) send(window uintptr, shellPID uint32, events []keyEvent, fromHKL uintptr) {
	key := events[len(events)/2-1].vk
	if !s.keysReleased(key) {
		return
	}
	if shellPID != 0 {
		tid, pid := s.ops.threadProcess(window)
		if tid == 0 || pid != shellPID || s.ops.class(window) != "tooltips_class32" {
			s.logf("Skipped taskbar shortcut: cannot revalidate the tooltip.\n")
			return
		}
	} else if s.ops.class(window) == "" {
		s.logf("Skipped: cannot revalidate the foreground window class.\n")
		return
	}
	if fromHKL != 0 {
		if s.ops.foreground() != window {
			s.logf("Skipped: foreground changed during profile validation.\n")
			return
		}
		label := "foreground"
		if shellPID != 0 {
			label = "tooltip foreground"
		}
		if !s.checkWinSpaceLayout(label, window, shellPID, fromHKL) {
			return
		}
	}
	if s.ops.foreground() != window {
		s.logf("Skipped: foreground changed before sending.\n")
		return
	}
	if sent, err := s.ops.send(events); sent != len(events) || err != nil {
		s.logf("SendInput incomplete (%d/%d): %v.\n", sent, len(events), err)
		return
	}
	for _, event := range events {
		state := "press"
		if event.flags&keyUp != 0 {
			state = "release"
		}
		s.logf("SendInput: %s vk=0x%02X flags=0x%02X.\n", state, event.vk, event.flags)
	}
	if events[0].vk == vkLeftWin && shellPID != 0 {
		s.logf("Sent Win+Space via taskbar tooltip 0x%X (PID=%d); layout change not verified.\n", window, shellPID)
	} else if events[0].vk == vkLeftWin {
		s.logf("Sent Win+Space to foreground 0x%X.\n", window)
	} else if events[0].vk == vkLeftAlt {
		s.logf("Sent Left Alt+Shift+%c to foreground 0x%X.\n", key, window)
	} else if len(events) == 6 {
		s.logf("Sent Ctrl+Shift+%c to foreground 0x%X.\n", key, window)
	} else {
		s.logf("Sent Ctrl+%c to foreground 0x%X.\n", key, window)
	}
}
