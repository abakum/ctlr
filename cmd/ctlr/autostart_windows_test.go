package main

import (
	"encoding/xml"
	"errors"
	"strings"
	"testing"

	"github.com/go-ole/go-ole"
)

func TestLogonTaskXML(t *testing.T) {
	const (
		sid = "S-1-5-21-1-2-3-1001"
		dir = `C:\Apps\Tools & O'Brien`
		exe = dir + `\ctlr.exe`
	)
	var task struct {
		XMLName  xml.Name `xml:"http://schemas.microsoft.com/windows/2004/02/mit/task Task"`
		Triggers struct {
			Kinds []struct {
				XMLName xml.Name
				UserID  string `xml:"UserId"`
			} `xml:",any"`
		}
		Principal struct {
			ID        string `xml:"id,attr"`
			UserID    string `xml:"UserId"`
			LogonType string
			RunLevel  string
		} `xml:"Principals>Principal"`
		Settings struct {
			MultipleInstancesPolicy    string
			DisallowStartIfOnBatteries string
			StopIfGoingOnBatteries     string
			ExecutionTimeLimit         string
		}
		Actions struct {
			Context string `xml:"Context,attr"`
			Exec    []struct {
				Command          string
				Arguments        string
				WorkingDirectory string
			}
		}
	}
	if err := xml.Unmarshal([]byte(logonTaskXML(sid, exe)), &task); err != nil {
		t.Fatal(err)
	}
	if triggers := task.Triggers.Kinds; len(triggers) != 1 || triggers[0].XMLName.Local != "LogonTrigger" || triggers[0].UserID != sid {
		t.Fatalf("expected only a logon trigger for %s; got %+v", sid, triggers)
	}
	if p := task.Principal; p.UserID != sid || p.LogonType != "InteractiveToken" || p.RunLevel != "HighestAvailable" || p.ID == "" || p.ID != task.Actions.Context {
		t.Fatalf("unexpected principal or action context: %+v, %q", p, task.Actions.Context)
	}
	if s := task.Settings; s.MultipleInstancesPolicy != "IgnoreNew" || s.DisallowStartIfOnBatteries != "false" || s.StopIfGoingOnBatteries != "false" || s.ExecutionTimeLimit != "PT0S" {
		t.Fatalf("unexpected task settings: %+v", s)
	}
	if actions := task.Actions.Exec; len(actions) != 1 || actions[0].Command != exe || actions[0].Arguments != "--startup" || actions[0].WorkingDirectory != dir {
		t.Fatalf("unexpected executable action: %+v", actions)
	}
}

func TestTaskOperationError(t *testing.T) {
	for _, tt := range []struct {
		name     string
		method   string
		code     uintptr
		elevated bool
		want     string
	}{
		{"already absent", "DeleteTask", 0x80070002, false, ""},
		{"registration failure", "RegisterTask", 0x80070002, true, "RegisterTask (HRESULT 0x80070002)"},
		{"missing service folder", "GetFolder", 0x80070002, true, "GetFolder (HRESULT 0x80070002)"},
		{"registration denied", "RegisterTask", 0x80070005, false, "under the same account"},
		{"deletion requires elevation", "DeleteTask", 0x800702e4, false, "under the same account"},
		{"deletion denied as admin", "DeleteTask", 0x80070005, true, "DeleteTask (HRESULT 0x80070005)"},
		{"service unavailable", "Connect", 0x80041315, true, "Connect (HRESULT 0x80041315)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			underlying := ole.NewError(tt.code)
			err := taskOperationError(tt.method, underlying, tt.elevated)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				return
			}
			if !errors.Is(err, underlying) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected wrapped HRESULT with %q, got %v", tt.want, err)
			}
		})
	}
}
