package main

import (
	"testing"
	"unsafe"
)

func TestKeyboardInputABI(t *testing.T) {
	var in keyboardInput
	size, keyOffset, infoOffset := uintptr(28), uintptr(4), uintptr(12)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		size, keyOffset, infoOffset = 40, 8, 16
	}
	if unsafe.Sizeof(in) != size || unsafe.Offsetof(in.Key) != keyOffset || unsafe.Offsetof(in.Key.ExtraInfo) != infoOffset {
		t.Fatalf("INPUT size %d, KEYBDINPUT offset %d, dwExtraInfo offset %d", unsafe.Sizeof(in), unsafe.Offsetof(in.Key), unsafe.Offsetof(in.Key.ExtraInfo))
	}
}
