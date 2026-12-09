//go:build linux || darwin

package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseUnixLifecycleFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		flag bool
		fail bool
	}{
		{nil, false, false},
		{[]string{"install"}, false, false},
		{[]string{"uninstall"}, false, false},
		{[]string{"install", "--non-interactive"}, true, false},
		{[]string{"uninstall", "--non-interactive"}, true, false},
		{[]string{"--non-interactive", "install"}, false, true},
		{[]string{"stop", "--non-interactive"}, false, true},
		{[]string{"install", "--non-interactive", "extra"}, false, true},
	} {
		if flag, err := parseUnixLifecycleFlag(tc.args); flag != tc.flag || (err != nil) != tc.fail {
			t.Errorf("%v: flag = %t, err = %v", tc.args, flag, err)
		}
	}
}

func TestUnattendedUnixLifecycle(t *testing.T) {
	failure := errors.New("step failed")
	for _, tc := range []struct {
		command, fail string
		steps         []string
	}{
		{"install", "", []string{"prepare", "register", "after", "probe", "stop", "start"}},
		{"install", "prepare", []string{"prepare"}},
		{"install", "register", []string{"prepare", "register"}},
		{"install", "probe", []string{"prepare", "register", "after", "probe"}},
		{"install", "stop", []string{"prepare", "register", "after", "probe", "stop"}},
		{"install", "start", []string{"prepare", "register", "after", "probe", "stop", "start"}},
		{"uninstall", "remove", []string{"remove", "stop"}},
		{"uninstall", "stop", []string{"remove", "stop"}},
		{"uninstall", "", []string{"remove", "stop"}},
	} {
		t.Run(tc.command+"/"+tc.fail, func(t *testing.T) {
			var steps []string
			step := func(name string) func() error {
				return func() error {
					steps = append(steps, name)
					if name == tc.fail {
						return failure
					}
					return nil
				}
			}
			prepare := func() (func(), error) {
				return func() { steps = append(steps, "after") }, step("prepare")()
			}
			err := runUnixLifecycle(tc.command, prepare, step("register"), step("probe"), step("remove"), step("stop"), step("start"))
			if (tc.fail == "" && err != nil) || (tc.fail != "" && !errors.Is(err, failure)) {
				t.Fatalf("got error %v for failure %q", err, tc.fail)
			}
			if tc.fail == "probe" && !strings.Contains(err.Error(), "autostart is configured; the switcher was not started") {
				t.Errorf("missing partial success diagnostic: %v", err)
			}
			if !reflect.DeepEqual(steps, tc.steps) {
				t.Errorf("steps = %v, want %v", steps, tc.steps)
			}
		})
	}
}
