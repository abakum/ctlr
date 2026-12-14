//go:build linux || darwin || windows

package main

import (
	"errors"
	"maps"
	"slices"
	"testing"
)

func matchingInstallHotkeys(live map[uint32]Hotkey) installHotkeys {
	saved := make(map[uint32]Hotkey, len(live))
	for slot, h := range live {
		saved[slot] = savedForm(h)
	}
	return installHotkeys{live: live, saved: saved}
}

func TestPlanInstallReservesCombinationForOtherLayout(t *testing.T) {
	pair := [2]uintptr{0x04090409, 0x04190419}
	h := Hotkey{Slot: FirstDirect + 4, HKL: 0xe0010411, VK: '1', Modifiers: CtrlDigits}
	occupied := map[uint32]Hotkey{h.Slot: h}
	for _, tt := range []struct {
		name   string
		before installHotkeys
	}{
		{"active only", installHotkeys{live: occupied}},
		{"saved only", installHotkeys{saved: occupied}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plan, err := planInstall(tt.before, pair)
			want := InstallResult{Hotkey{Slot: FirstDirect, HKL: pair[0], VK: '1', Modifiers: CtrlShiftDigits}, Added}
			if err != nil || plan[0] != want || occupied[h.Slot] != h {
				t.Fatalf("unexpected candidate: %+v (%v)", plan, err)
			}
		})
	}
}

func TestPlanInstall(t *testing.T) {
	// The first two layouts intentionally share a language ID.
	pair := [2]uintptr{0x08090409, 0x04090409}
	third := uintptr(0x04190419)
	binding := func(slot uint32, vk byte, hkl uintptr) Hotkey {
		return Hotkey{Slot: slot, Modifiers: CtrlDigits, VK: uint32(vk), HKL: hkl}
	}
	shiftBinding := func(slot, modifiers uint32, vk byte, hkl uintptr) Hotkey {
		return Hotkey{Slot: slot, Modifiers: modifiers, VK: uint32(vk), HKL: hkl}
	}
	unverified := Hotkey{Slot: FirstDirect, Modifiers: 0x8005, VK: '7', HKL: pair[0]}
	conflicted := binding(FirstDirect, '5', pair[0])
	indirect := binding(0x200, '5', 0)
	full := make(map[uint32]Hotkey)
	for slot := uint32(FirstDirect); slot <= LastDirect; slot++ {
		full[slot] = binding(slot, 'Z', third)
	}
	busy := func(digits string) map[uint32]Hotkey {
		table := make(map[uint32]Hotkey)
		for i, digit := range []byte(digits) {
			slot := uint32(0x200 + i)
			table[slot] = Hotkey{Slot: slot, Modifiers: 0x8002, VK: uint32(digit)}
		}
		return table
	}
	want := func(status0, status1 InstallStatus, h0, h1 Hotkey) [2]InstallResult {
		return [2]InstallResult{{h0, status0}, {h1, status1}}
	}
	for _, tt := range []struct {
		name   string
		before map[uint32]Hotkey
		want   [2]InstallResult
	}{
		{"empty", nil, want(Added, Added, binding(0x100, '1', pair[0]), binding(0x101, '2', pair[1]))},
		{"Ctrl+1 occupied", map[uint32]Hotkey{0x101: binding(0x101, '1', pair[1])}, want(Added, Kept, shiftBinding(0x100, CtrlShiftDigits, '1', pair[0]), binding(0x101, '1', pair[1]))},
		{"Ctrl+1 and Ctrl+Shift+1 occupied", map[uint32]Hotkey{
			0x100: binding(0x100, '1', third), 0x101: shiftBinding(0x101, CtrlShiftDigits, '1', third),
		}, want(Added, Added, shiftBinding(0x102, AltShiftDigits, '1', pair[0]), binding(0x103, '2', pair[1]))},
		{"all variants of 1 and 2 occupied", map[uint32]Hotkey{
			0x100: binding(0x100, '1', third), 0x101: shiftBinding(0x101, CtrlShiftDigits, '1', third), 0x102: shiftBinding(0x102, AltShiftDigits, '1', third),
			0x103: binding(0x103, '2', third), 0x104: shiftBinding(0x104, CtrlShiftDigits, '2', third), 0x105: shiftBinding(0x105, AltShiftDigits, '2', third),
		}, want(Added, Added, binding(0x106, '3', pair[0]), shiftBinding(0x107, CtrlShiftDigits, '3', pair[1]))},
		{"unsupported kept", map[uint32]Hotkey{0x100: unverified}, want(KeptUnusable, Added, unverified, binding(0x101, '2', pair[1]))},
		{"mixed assignments kept", map[uint32]Hotkey{0x100: binding(0x100, '6', pair[0]), 0x101: {Slot: 0x101, Modifiers: 0x8005, VK: '7', HKL: pair[0]}}, want(KeptUnusable, Added, Hotkey{Slot: 0x101, Modifiers: 0x8005, VK: '7', HKL: pair[0]}, binding(0x102, '2', pair[1]))},
		{"conflicting kept", map[uint32]Hotkey{0x100: conflicted, 0x200: indirect}, want(KeptUnusable, Added, conflicted, binding(0x101, '2', pair[1]))},
		{"indirect conflict and planned conflict", busy("12"), want(Added, Added, binding(0x100, '3', pair[0]), shiftBinding(0x101, CtrlShiftDigits, '3', pair[1]))},
		{"both can use zero with different modifiers", busy("123456789"), want(Added, Added, binding(0x100, '0', pair[0]), shiftBinding(0x101, CtrlShiftDigits, '0', pair[1]))},
		{"second can use zero", busy("23456789"), want(Added, Added, binding(0x100, '1', pair[0]), binding(0x101, '0', pair[1]))},
		{"skip first but add second", busy("134567890"), want(NoShortcut, Added, Hotkey{HKL: pair[0]}, binding(0x100, '2', pair[1]))},
		{"slots full", full, want(NoSlot, NoSlot, Hotkey{HKL: pair[0]}, Hotkey{HKL: pair[1]})},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := maps.Clone(tt.before)
			got, err := planInstall(matchingInstallHotkeys(tt.before), pair)
			if err != nil || got != tt.want || !maps.Equal(tt.before, original) {
				t.Fatalf("planInstall = %+v, %v; want %+v and unchanged original", got, err, tt.want)
			}
			live := make(map[uint32]Hotkey, len(tt.before)+2)
			maps.Copy(live, tt.before)
			read := func() (installHotkeys, error) { return matchingInstallHotkeys(live), nil }
			set := func(slot uint32, h Hotkey) error {
				if _, exists := live[slot]; exists || h == (Hotkey{}) {
					t.Fatalf("install tried to delete or replace slot 0x%X", slot)
				}
				live[slot] = h
				return nil
			}
			if err := applyInstall(matchingInstallHotkeys(tt.before), got, read, set); err != nil {
				t.Fatal(err)
			}
			again, err := planInstall(matchingInstallHotkeys(live), pair)
			if err != nil {
				t.Fatal(err)
			}
			if err := applyInstall(matchingInstallHotkeys(maps.Clone(live)), again, read, func(uint32, Hotkey) error {
				t.Fatal("repeat install attempted a write")
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestScanInstallHotkeys(t *testing.T) {
	direct := Hotkey{Slot: FirstDirect, Modifiers: CtrlDigits, VK: '5', HKL: 0xf1020409}
	full := direct
	upper := uint64(0xffffffff00000000)
	full.HKL |= uintptr(upper)
	indirect := Hotkey{Slot: 0x200, Modifiers: 0x8002, VK: '7'}
	for _, tt := range []struct {
		name  string
		saved map[uint32]Hotkey
		live  map[uint32]Hotkey
		agree bool
	}{
		{"matching", map[uint32]Hotkey{direct.Slot: direct, indirect.Slot: indirect}, map[uint32]Hotkey{direct.Slot: direct, indirect.Slot: indirect}, true},
		{"matching low DWORD", map[uint32]Hotkey{direct.Slot: direct}, map[uint32]Hotkey{direct.Slot: full}, true},
		{"saved direct only", map[uint32]Hotkey{direct.Slot: direct}, nil, false},
		{"active indirect only", nil, map[uint32]Hotkey{indirect.Slot: indirect}, false},
		{"different exact target", map[uint32]Hotkey{direct.Slot: direct}, map[uint32]Hotkey{direct.Slot: {Slot: direct.Slot, Modifiers: CtrlDigits, VK: '5', HKL: 0xf1030409}}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := scanInstallHotkeys(tt.saved, func(id uint32) (Hotkey, bool) {
				h, ok := tt.live[id]
				return h, ok
			})
			slot := direct.Slot
			if tt.name == "active indirect only" {
				slot = indirect.Slot
			}
			if got.matches(slot) != tt.agree || !maps.Equal(got.live, tt.live) || !maps.Equal(got.saved, tt.saved) {
				t.Fatalf("snapshot = %+v", got)
			}
		})
	}
}

func TestInstallWithDisputedSlot(t *testing.T) {
	first := Hotkey{Slot: FirstDirect, Modifiers: CtrlDigits, VK: '2', HKL: 3}
	other := Hotkey{Slot: FirstDirect, Modifiers: CtrlShiftDigits, VK: '2', HKL: 5}
	for _, tt := range []struct {
		name          string
		live, saved   map[uint32]Hotkey
		wantModifiers uint32
	}{
		{"saved only", nil, map[uint32]Hotkey{FirstDirect: first}, CtrlShiftDigits},
		{"active only", map[uint32]Hotkey{FirstDirect: first}, nil, CtrlShiftDigits},
		{"different assignments", map[uint32]Hotkey{FirstDirect: first}, map[uint32]Hotkey{FirstDirect: other}, AltShiftDigits},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := installHotkeys{tt.live, tt.saved}
			plan, err := planInstall(before, [2]uintptr{3, 4})
			want := Hotkey{Slot: FirstDirect + 1, Modifiers: tt.wantModifiers, VK: '2', HKL: 4}
			if err != nil || plan != ([2]InstallResult{{first, KeptDisputed}, {want, Added}}) {
				t.Fatalf("plan = %+v, err = %v", plan, err)
			}
			live, saved := make(map[uint32]Hotkey), make(map[uint32]Hotkey)
			maps.Copy(live, tt.live)
			maps.Copy(saved, tt.saved)
			if err := applyInstall(before, plan, func() (installHotkeys, error) {
				return installHotkeys{live, saved}, nil
			}, func(slot uint32, h Hotkey) error {
				if slot != want.Slot || h != want {
					t.Fatalf("unexpected write: 0x%X %+v", slot, h)
				}
				live[slot], saved[slot] = h, savedForm(h)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInstallDoesNotRollBackDisputedWrite(t *testing.T) {
	h := Hotkey{Slot: FirstDirect, Modifiers: CtrlDigits, VK: '1', HKL: 3}
	current := installHotkeys{}
	failure := errors.New("write failed")
	err := applyInstall(installHotkeys{}, [2]InstallResult{{h, Added}}, func() (installHotkeys, error) {
		return current, nil
	}, func(slot uint32, candidate Hotkey) error {
		if candidate == (Hotkey{}) {
			t.Fatal("cleared a slot disputed by the saved table")
		}
		current.live = map[uint32]Hotkey{slot: candidate}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("err = %v", err)
	}
}

func TestInstallRejectsSavedChangeBeforeWrite(t *testing.T) {
	h := Hotkey{Slot: FirstDirect, Modifiers: CtrlDigits, VK: '1', HKL: 3}
	err := applyInstall(installHotkeys{}, [2]InstallResult{{h, Added}}, func() (installHotkeys, error) {
		return installHotkeys{saved: map[uint32]Hotkey{h.Slot: h}}, nil
	}, func(uint32, Hotkey) error {
		t.Fatal("wrote after the saved table changed")
		return nil
	})
	if err == nil {
		t.Fatal("expected an error when the saved table changed")
	}
}

func TestInstallFailures(t *testing.T) {
	before := map[uint32]Hotkey{0x100: {Slot: 0x100, Modifiers: CtrlDigits, VK: '1', HKL: 3}}
	first, second := uint32(0x101), uint32(0x102)
	plan, err := planInstall(matchingInstallHotkeys(before), [2]uintptr{4, 5})
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("second write failed")
	for _, tt := range []struct {
		name      string
		change    bool
		partial   bool
		unrelated bool
		wantCalls []uint32
	}{
		{"preflight changed", true, false, false, nil},
		{"second failed", false, false, false, []uint32{first, second, first}},
		{"second partially installed", false, true, false, []uint32{first, second, second, first}},
		{"second replaced externally", false, false, true, []uint32{first, second, first}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			live := maps.Clone(before)
			foreign := Hotkey{Slot: second, Modifiers: CtrlDigits, VK: '8', HKL: 9}
			if tt.change {
				live[second] = foreign
			}
			var calls []uint32
			err := applyInstall(matchingInstallHotkeys(before), plan, func() (installHotkeys, error) { return matchingInstallHotkeys(live), nil }, func(slot uint32, h Hotkey) error {
				calls = append(calls, slot)
				if h == (Hotkey{}) {
					delete(live, slot)
					return nil
				}
				if slot == second {
					if tt.partial {
						live[slot] = h
					} else if tt.unrelated {
						live[slot] = foreign
					}
					return failure
				}
				live[slot] = h
				return nil
			})
			want := maps.Clone(before)
			if tt.unrelated || tt.change {
				want[second] = foreign
			}
			if err == nil || (!tt.change && !errors.Is(err, failure)) || !slices.Equal(calls, tt.wantCalls) || !maps.Equal(live, want) {
				t.Fatalf("table = %+v, writes = %X, err = %v; want %+v, %X, an error", live, calls, err, want, tt.wantCalls)
			}
		})
	}
}

func TestRemoveSwitcher(t *testing.T) {
	failure := errors.New("test failure")
	for _, tt := range []struct {
		failAt  string
		want    []string
		removal error
		dialog  error
	}{
		{"", []string{"stop", "remove", "open"}, nil, nil},
		{"stop", []string{"stop"}, failure, nil},
		{"remove", []string{"stop", "remove"}, failure, nil},
		{"open", []string{"stop", "remove", "open"}, nil, failure},
	} {
		var calls []string
		step := func(name string) func() error {
			return func() error {
				calls = append(calls, name)
				if name == tt.failAt {
					return failure
				}
				return nil
			}
		}
		removal, dialog := RemoveSwitcher(step("stop"), step("remove"), step("open"))
		if removal != tt.removal || dialog != tt.dialog || !slices.Equal(calls, tt.want) {
			t.Fatalf("failure at %q: called %v, removal %v, dialog %v", tt.failAt, calls, removal, dialog)
		}
	}
}
