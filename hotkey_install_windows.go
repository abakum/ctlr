package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	installSetHotkey = windows.NewLazySystemDLL("imm32.dll").NewProc("ImmSetHotKey")
	installUser32    = windows.NewLazySystemDLL("user32.dll")
	activateLayout   = installUser32.NewProc("ActivateKeyboardLayout")
	currentLayout    = installUser32.NewProc("GetKeyboardLayout")
	layoutName       = installUser32.NewProc("GetKeyboardLayoutNameW")
)

// ProfileLayouts resolves the profile's ordering, not the order of loaded HKLs.
// A zero limit requires the complete profile; unsupported methods are errors.
func ProfileLayouts(limit int) (firstLanguage string, tips []string, err error) {
	root, err := registry.OpenKey(registry.CURRENT_USER, `Control Panel\International\User Profile`, registry.READ)
	if err != nil {
		return "", nil, fmt.Errorf("cannot open Windows language profile: %w", err)
	}
	defer root.Close()
	size, kind, err := root.GetValue("Languages", nil)
	if err != nil {
		return "", nil, fmt.Errorf("cannot read Languages: %w", err)
	}
	if kind != registry.MULTI_SZ || size < 2 {
		return "", nil, errors.New("Languages does not contain a valid REG_MULTI_SZ value")
	}
	data := make([]byte, size)
	n, kind, err := root.GetValue("Languages", data)
	if err != nil {
		return "", nil, fmt.Errorf("cannot read Languages: %w", err)
	}
	if kind != registry.MULTI_SZ || n < 2 || n > len(data) {
		return "", nil, errors.New("Languages does not contain a valid REG_MULTI_SZ value")
	}
	languages, err := decodeProfileLanguages(data[:n])
	if err != nil {
		return "", nil, err
	}
	if len(languages) == 0 {
		return "", nil, errors.New("Languages list in Windows profile is empty")
	}
	firstLanguage = languages[0]
	seenLanguages, seenTips := make(map[string]bool), make(map[string]bool)
	for _, lang := range languages {
		folded := strings.ToLower(lang)
		if seenLanguages[folded] {
			return firstLanguage, nil, fmt.Errorf("duplicate language %q in Windows profile", lang)
		}
		seenLanguages[folded] = true
		remaining := 0
		if limit > 0 {
			remaining = limit - len(tips)
		}
		entries, err := languageLayouts(root, lang, remaining)
		if err != nil {
			return firstLanguage, nil, fmt.Errorf("cannot read keyboard layouts for %s: %w", lang, err)
		}
		for _, tip := range entries {
			if seenTips[tip] {
				return firstLanguage, nil, fmt.Errorf("duplicate input method %q in Windows profile", tip)
			}
			seenTips[tip] = true
			tips = append(tips, tip)
		}
		if limit > 0 && len(tips) == limit {
			break
		}
	}
	if len(tips) < 2 {
		return firstLanguage, nil, fmt.Errorf("at least two keyboard layouts are required; found %d in Windows profile (languages: %q; input methods: %q)", len(tips), languages, tips)
	}
	return firstLanguage, tips, nil
}

func decodeProfileLanguages(data []byte) ([]string, error) {
	if len(data)%2 != 0 {
		return nil, errors.New("Languages contains incomplete UTF-16 data")
	}
	// Keep the last tag even if the extra trailing NUL is missing.
	var languages []string
	var tag []uint16
	for len(data) != 0 {
		unit := binary.LittleEndian.Uint16(data)
		data = data[2:]
		if unit != 0 {
			tag = append(tag, unit)
		} else if len(tag) != 0 {
			languages = append(languages, windows.UTF16ToString(tag))
			tag = tag[:0]
		} else {
			for _, b := range data {
				if b != 0 {
					return nil, errors.New("Languages contains an unexpected empty entry")
				}
			}
			break
		}
	}
	if len(tag) != 0 {
		languages = append(languages, windows.UTF16ToString(tag))
	}
	return languages, nil
}

func languageLayouts(root registry.Key, lang string, limit int) ([]string, error) {
	k, err := registry.OpenKey(root, lang, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return nil, err
	}
	positions := make(map[uint64][]string)
	count := 0
	for _, name := range names {
		if !strings.Contains(name, ":") {
			continue
		}
		pos, kind, err := k.GetIntegerValue(name)
		if err != nil || kind != registry.DWORD || pos == 0 {
			return nil, fmt.Errorf("cannot determine the position of input method %q", name)
		}
		positions[pos] = append(positions[pos], name)
		count++
	}
	if count == 0 {
		return nil, errors.New("no recognizable keyboard layouts")
	}
	if limit > 0 {
		count = min(count, limit)
	}
	ordered := make([]string, count)
	for i := range ordered {
		names := positions[uint64(i+1)]
		if len(names) != 1 {
			return nil, fmt.Errorf("keyboard layout position %d is missing or ambiguous", i+1)
		}
		name := names[0]
		if len(name) != 13 || name[4] != ':' {
			return nil, fmt.Errorf("unsupported input method %q", name)
		}
		if _, err := strconv.ParseUint(name[:4]+name[5:], 16, 48); err != nil || name[5] == 'e' || name[5] == 'E' {
			// Unlike standard keyboard layouts, legacy IMEs have a KLID that starts with E.
			return nil, fmt.Errorf("unsupported input method %q", name)
		}
		ordered[i] = strings.ToLower(name)
	}
	return ordered, nil
}

func LoadedLayouts(tips []string) (_ []uintptr, err error) {
	layouts, err := LoadedLayoutList()
	if err != nil {
		return nil, err
	}
	// GetKeyboardLayoutNameW reads the active layout of the current OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var previous uintptr
	defer func() {
		if previous != 0 {
			if ok, _, callErr := activateLayout.Call(previous, 0); ok == 0 {
				err = errors.Join(err, fmt.Errorf("cannot restore the current thread's keyboard layout: %v", callErr))
			} else if active, _, _ := currentLayout.Call(0); active != previous {
				err = errors.Join(err, errors.New("cannot verify that the current thread's keyboard layout was restored"))
			}
		}
	}()
	byTIP := make(map[string]uintptr)
	for _, hkl := range layouts {
		if hkl <= 1 {
			continue
		}
		prefix := fmt.Sprintf("%04x:", uint16(hkl))
		if !slices.ContainsFunc(tips, func(tip string) bool { return strings.HasPrefix(tip, prefix) }) {
			continue
		}
		old, _, callErr := activateLayout.Call(hkl, 0)
		if old == 0 {
			return nil, fmt.Errorf("cannot activate HKL 0x%X for identification: %v", hkl, callErr)
		}
		if previous == 0 {
			previous = old
		}
		if active, _, _ := currentLayout.Call(0); active != hkl {
			return nil, fmt.Errorf("cannot verify active HKL 0x%X", hkl)
		}
		var name [9]uint16
		if ok, _, _ := layoutName.Call(uintptr(unsafe.Pointer(&name[0]))); ok == 0 {
			return nil, fmt.Errorf("cannot identify loaded HKL 0x%X", hkl)
		}
		tip := prefix + strings.ToLower(windows.UTF16ToString(name[:]))
		if !slices.Contains(tips, tip) {
			continue
		}
		if old := byTIP[tip]; old != 0 && old != hkl {
			return nil, fmt.Errorf("multiple loaded keyboard layouts match %s", tip)
		}
		byTIP[tip] = hkl
	}
	targets := make([]uintptr, 0, len(tips))
	for _, tip := range tips {
		hkl := byTIP[tip]
		if hkl == 0 {
			return nil, fmt.Errorf("no loaded keyboard layout matches %s", tip)
		}
		if slices.Contains(targets, hkl) {
			return nil, fmt.Errorf("duplicate layout handle for %s", tip)
		}
		targets = append(targets, hkl)
	}
	return targets, nil
}

func savedHotkeys() (map[uint32]Hotkey, error) {
	bindings := make(map[uint32]Hotkey)
	root, err := registry.OpenKey(registry.CURRENT_USER, `Control Panel\Input Method\Hot Keys`, registry.READ)
	if errors.Is(err, registry.ErrNotExist) {
		return bindings, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		slot, err := strconv.ParseUint(name, 16, 32)
		if err != nil || len(name) != 8 {
			return nil, fmt.Errorf("unknown hotkey slot %q", name)
		}
		k, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
		if err != nil {
			return nil, err
		}
		b := Hotkey{Slot: uint32(slot)}
		var target uint32
		fields := [3]*uint32{&b.Modifiers, &b.VK, &target}
		for i, field := range [...]string{"Key Modifiers", "Virtual Key", "Target IME"} {
			data, _, err := k.GetBinaryValue(field)
			if err != nil || len(data) != 4 {
				k.Close()
				return nil, fmt.Errorf("invalid saved hotkey value %s/%s", name, field)
			}
			*fields[i] = binary.LittleEndian.Uint32(data)
		}
		k.Close()
		b.HKL = uintptr(target)
		if slot >= FirstDirect && slot <= LastDirect && (b.VK == 0 || target == 0) {
			return nil, fmt.Errorf("invalid direct hotkey in slot %s", name)
		}
		bindings[uint32(slot)] = b
	}
	return bindings, nil
}

func readInstallHotkeys() (installHotkeys, error) {
	if err := immGetHotkey.Find(); err != nil {
		return installHotkeys{}, fmt.Errorf("ImmGetHotKey unavailable: %w", err)
	}
	saved, err := savedHotkeys()
	if err != nil {
		return installHotkeys{}, fmt.Errorf("cannot read saved shortcuts: %w", err)
	}
	return scanInstallHotkeys(saved, ReadHotkey), nil
}

func PrintActiveDirectHotkeys(stage string) {
	fmt.Printf("Active direct shortcuts %s (ImmGetHotKey):\n", stage)
	if err := immGetHotkey.Find(); err != nil {
		fmt.Printf("  ImmGetHotKey unavailable: %v\n", err)
		return
	}
	found := false
	for slot := uint32(FirstDirect); slot <= LastDirect; slot++ {
		if h, ok := ReadHotkey(slot); ok {
			fmt.Printf("  slot=0x%03X modifiers=0x%04X VK=0x%02X HKL=0x%08X\n", slot, h.Modifiers, h.VK, h.HKL)
			found = true
		}
	}
	if !found {
		fmt.Println("  No active direct shortcuts found.")
	}
}

// Install verifies the exact ordered pair before writing. The caller has
// already verified the interactive account and resolved the startup pair.
func Install(tips []string, targets [2]uintptr) (results [2]InstallResult, err error) {
	before, err := readInstallHotkeys()
	if err != nil {
		return results, fmt.Errorf("automatic assignment skipped: %w", err)
	}
	_, currentTips, err := ProfileLayouts(2)
	if err != nil {
		return results, fmt.Errorf("preflight: %w", err)
	}
	if !slices.Equal(currentTips, tips) {
		return results, errors.New("preflight: the first two input methods changed")
	}
	currentHKLs, err := LoadedLayouts(currentTips)
	if err != nil {
		return results, fmt.Errorf("preflight: %w", err)
	}
	if !slices.Equal(currentHKLs, targets[:]) {
		return results, errors.New("preflight: loaded layout handles changed")
	}
	set := func(slot uint32, b Hotkey) error {
		if err := installSetHotkey.Find(); err != nil {
			return fmt.Errorf("ImmSetHotKey unavailable: %w", err)
		}
		ok, _, callErr := installSetHotkey.Call(uintptr(slot), uintptr(b.Modifiers), uintptr(b.VK), b.HKL)
		if ok == 0 {
			return fmt.Errorf("writing slot 0x%X via ImmSetHotKey: %v", slot, callErr)
		}
		return nil
	}
	slots := make(map[uint32]Hotkey)
	maps.Copy(slots, before.live)
	maps.Copy(slots, before.saved)
	ordered := make([]uint32, 0, len(slots))
	for slot := range slots {
		ordered = append(ordered, slot)
	}
	slices.Sort(ordered)
	format := func(h Hotkey, present bool) string {
		if !present {
			return "absent"
		}
		return fmt.Sprintf("modifiers=0x%04X VK=0x%02X HKL=0x%08X", h.Modifiers, h.VK, h.HKL)
	}
	for _, slot := range ordered {
		if !before.matches(slot) {
			saved, hasSaved := before.saved[slot]
			live, hasLive := before.live[slot]
			installLog("layout shortcuts: preserving disputed slot 0x%X: HKCU (low DWORD HKL) %s; ImmGetHotKey %s",
				slot, format(saved, hasSaved), format(live, hasLive))
		}
	}
	results, err = planInstall(before, targets)
	if err != nil {
		return results, fmt.Errorf("preflight: %w", err)
	}
	if results[0].Status != Added && results[1].Status != Added {
		return results, nil
	}
	return results, applyInstall(before, results, readInstallHotkeys, set)
}

func CheckInteractiveUser() error {
	hwnd, _, _ := installUser32.NewProc("GetShellWindow").Call()
	if hwnd == 0 {
		return errors.New("Windows shell window not found")
	}
	var pid uint32
	if tid, _, err := installUser32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&pid))); tid == 0 || pid == 0 {
		return fmt.Errorf("cannot identify the Windows shell process: %v", err)
	}
	var shellSession, ownSession uint32
	if err := windows.ProcessIdToSessionId(pid, &shellSession); err != nil {
		return err
	}
	if err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &ownSession); err != nil {
		return err
	}
	if shellSession != ownSession {
		return errors.New("command and Windows shell are in different sessions")
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	shell, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	own, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if !shell.User.Sid.Equals(own.User.Sid) {
		return fmt.Errorf("command runs under a different account (command SID: %s, shell SID: %s)", own.User.Sid, shell.User.Sid)
	}
	return nil
}

const hotkeyDialog = "input.dll,,{C07337D3-DB2C-4D0B-9A93-B722A6C106E2}{HOTKEYS}"

const HotkeySettingsCommand = "rundll32.exe shell32.dll,Control_RunDLL " + hotkeyDialog

func OpenHotkeySettings() error {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(dir, "rundll32.exe"), "shell32.dll,Control_RunDLL", hotkeyDialog)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW, NoInheritHandles: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}
