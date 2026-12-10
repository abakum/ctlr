//go:build linux

package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestRemminaWindowClass(t *testing.T) {
	for _, tt := range []struct {
		class string
		want  bool
	}{
		{"org.remmina.Remmina\x00org.remmina.Remmina\x00", true},
		{"remmina\x00Remmina\x00", true},
		{"anything\x00Remmina\x00", false},
		{"Remmina\x00anything\x00", false},
		{"Remmina\x00Remmina", false},
		{"Remmina\x00Remmina\x00junk", false},
	} {
		if got := isRemminaWindowClass(tt.class); got != tt.want {
			t.Errorf("class %q: got %t, want %t", tt.class, got, tt.want)
		}
	}
}

func TestRemminaChord(t *testing.T) {
	for _, tt := range []struct {
		name    string
		index   int
		missing bool
		failAt  string
		want    string
	}{
		{"left", 0, false, "", "{ check:0 +37 pause check:37 +10 -10 pause -37 }"},
		{"right", 1, false, "", "{ check:0 +105 pause check:105 +11 -11 pause -105 }"},
		{"missing digit", 0, true, "", ""},
		{"held modifier or digit", 0, false, "check:0", "{ check:0 }"},
		{"window gone before press", 1, false, "check:0", "{ check:0 }"},
		{"focus changed or window closed after press", 0, false, "check:37", "{ check:0 +37 pause check:37 -37 }"},
		{"modifier or digit pressed between phases", 1, false, "check:105", "{ check:0 +105 pause check:105 -105 }"},
		{"marker rejected", 0, false, "{", "{"},
		{"ctrl press rejected", 0, false, "+37", "{ check:0 +37 }"},
		{"digit press rejected", 0, false, "+10", "{ check:0 +37 pause check:37 +10 -37 }"},
		{"digit release retried before ctrl cleanup", 0, false, "-10", "{ check:0 +37 pause check:37 +10 -10 -10 -37 }"},
		{"ctrl release failure reported", 0, false, "-37", "{ check:0 +37 pause check:37 +10 -10 pause -37 }"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var actions []string
			forced := errors.New("injected test failure")
			step := func(action string) error {
				actions = append(actions, action)
				if action == tt.failAt {
					return forced
				}
				return nil
			}
			controls, digits := [2]byte{37, 105}, [2]byte{10, 11}
			io := remminaChordIO{
				resolve: func(index int) (byte, byte) {
					if tt.missing {
						return controls[index], 0
					}
					return controls[index], digits[index]
				},
				prepare: func(ctrl, digit, own byte) error {
					if ctrl != controls[tt.index] || digit != digits[tt.index] {
						t.Fatalf("prepared wrong keycodes %d, %d", ctrl, digit)
					}
					return step(fmt.Sprintf("check:%d", own))
				},
				key: func(code byte, press bool) error {
					if press {
						return step(fmt.Sprintf("+%d", code))
					}
					return step(fmt.Sprintf("-%d", code))
				},
				pause: func() { _ = step("pause") },
				mark: func(begin bool) error {
					if begin {
						return step("{")
					}
					return step("}")
				},
			}
			err := sendRemoteLayoutChord(io, tt.index)
			if (err != nil) != (tt.missing || tt.failAt != "") || (tt.failAt != "" && !errors.Is(err, forced)) {
				t.Errorf("unexpected result: %v", err)
			}
			if got := strings.Join(actions, " "); got != tt.want {
				t.Errorf("actions = %q, want %q", got, tt.want)
			}
		})
	}
}
