//go:build linux || darwin || windows

package main

import (
	"errors"
	"fmt"
	"maps"
)

type InstallStatus uint8

const (
	Kept InstallStatus = iota
	KeptUnusable
	Added
	NoSlot
	NoShortcut
)

type InstallResult struct {
	Shortcut Hotkey
	Status   InstallStatus
}

func planInstall(before map[uint32]Hotkey, targets [2]uintptr) (results [2]InstallResult, err error) {
	if targets[0] <= 1 || targets[1] <= 1 || uint32(targets[0]) == uint32(targets[1]) {
		return results, errors.New("two distinct keyboard layout handles are required")
	}
	table := maps.Clone(before)
	if table == nil {
		table = make(map[uint32]Hotkey)
	}
	conflicts := func(candidate Hotkey) bool {
		for slot, existing := range table {
			if slot != candidate.Slot && Conflicts(candidate, existing) {
				return true
			}
		}
		return false
	}
	for i, hkl := range targets {
		var free uint32
		results[i] = InstallResult{Hotkey{HKL: hkl}, NoSlot}
		for slot := uint32(FirstDirect); slot <= LastDirect; slot++ {
			existing, ok := table[slot]
			if !ok && free == 0 {
				free = slot
			}
			if !ok || existing.HKL != hkl {
				continue
			}
			if Supported(existing) && !conflicts(existing) {
				if results[i].Status == NoSlot {
					results[i] = InstallResult{existing, Kept}
				}
			} else if results[i].Status != KeptUnusable {
				results[i] = InstallResult{existing, KeptUnusable}
			}
		}
		if results[i].Status != NoSlot || free == 0 {
			continue
		}
		results[i].Status = NoShortcut
		digits := "134567890"
		if i == 1 {
			digits = "234567890"
		}
	search:
		for _, digit := range digits {
			for _, modifiers := range [...]uint32{CtrlDigits, CtrlShiftDigits, AltShiftDigits} {
				candidate := Hotkey{Slot: free, HKL: hkl, VK: uint32(digit), Modifiers: modifiers}
				if !conflicts(candidate) {
					table[free] = candidate
					results[i] = InstallResult{candidate, Added}
					break search
				}
			}
		}
	}
	return results, nil
}

func agreeInstallHotkeys(saved map[uint32]Hotkey, read func(uint32) (Hotkey, bool)) (map[uint32]Hotkey, error) {
	active := make(map[uint32]Hotkey, len(saved))
	checked := make(map[uint32]bool)
	directHandles := make(map[uint32]uintptr)
	check := func(slot uint32) error {
		if checked[slot] {
			return nil
		}
		checked[slot] = true
		b, live := read(slot)
		entry, exists := saved[slot]
		// The registry stores only the low DWORD of Target IME.
		if live != exists || (exists && (b.Modifiers != entry.Modifiers || b.VK != entry.VK || uint32(b.HKL) != uint32(entry.HKL))) {
			return fmt.Errorf("active and saved shortcuts differ in slot 0x%X", slot)
		}
		if exists {
			if slot >= FirstDirect && slot <= LastDirect {
				if old := directHandles[uint32(b.HKL)]; old != 0 && old != b.HKL {
					return fmt.Errorf("ambiguous full HKL for saved target 0x%08X", uint32(b.HKL))
				}
				directHandles[uint32(b.HKL)] = b.HKL
			}
			active[slot] = b
		}
		return nil
	}
	// Include defined system IDs and the IME-private range even if the registry
	// doesn't list them, plus any other IDs present in the saved table.
	for _, ids := range [][2]uint32{{0x10, 0x12}, {0x30, 0x30}, {0x50, 0x52}, {0x70, 0x72}, {FirstDirect, LastDirect}, {0x200, 0x21f}} {
		for slot := ids[0]; slot <= ids[1]; slot++ {
			if err := check(slot); err != nil {
				return nil, err
			}
		}
	}
	for slot := range saved {
		if err := check(slot); err != nil {
			return nil, err
		}
	}
	return active, nil
}

func applyInstall(before map[uint32]Hotkey, plan [2]InstallResult, read func() (map[uint32]Hotkey, error), set func(uint32, Hotkey) error) error {
	expected := make(map[uint32]Hotkey, len(before)+2)
	maps.Copy(expected, before)
	verify := func() error {
		current, err := read()
		if err != nil {
			return err
		}
		if !maps.Equal(current, expected) {
			return errors.New("active or saved shortcuts changed unexpectedly")
		}
		return nil
	}
	var attempted []Hotkey
	rollback := func(cause error) error {
		for i := len(attempted) - 1; i >= 0; i-- {
			h := attempted[i]
			current, err := read()
			if err != nil {
				return fmt.Errorf("%w; cannot safely roll back: %v", cause, err)
			}
			if current[h.Slot] != h {
				continue
			}
			if err := set(h.Slot, Hotkey{}); err != nil {
				return fmt.Errorf("%w; cannot roll back slot 0x%X: %v", cause, h.Slot, err)
			}
		}
		current, err := read()
		if err != nil {
			return fmt.Errorf("%w; rollback could not be verified: %v", cause, err)
		}
		if !maps.Equal(current, before) {
			return fmt.Errorf("%w; table differs from the original after rollback", cause)
		}
		return fmt.Errorf("%w; original shortcuts verified after rollback", cause)
	}
	for _, result := range plan {
		if result.Status != Added {
			continue
		}
		if err := verify(); err != nil {
			cause := fmt.Errorf("preflight before writing slot 0x%X: %w", result.Shortcut.Slot, err)
			if len(attempted) == 0 {
				return cause
			}
			return rollback(cause)
		}
		h := result.Shortcut
		// Some failures may be partial; verify even the failing slot before
		// clearing it. This slot was empty in the just-verified snapshot.
		attempted = append(attempted, h)
		if err := set(h.Slot, h); err != nil {
			return rollback(err)
		}
		expected[h.Slot] = h
	}
	if len(attempted) != 0 {
		if err := verify(); err != nil {
			return rollback(fmt.Errorf("verifying added shortcuts: %w", err))
		}
	}
	return nil
}

// RemoveSwitcher does not depend on the hotkey table or the language profile.
// Failure to open the dialog is an advisory distinct from a removal failure.
func RemoveSwitcher(stop, remove, open func() error) (removalErr, dialogErr error) {
	if err := stop(); err != nil {
		return err, nil
	}
	if err := remove(); err != nil {
		return err, nil
	}
	return nil, open()
}
