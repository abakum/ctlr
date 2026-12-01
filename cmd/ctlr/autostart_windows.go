package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

const (
	taskHighestAvailable = "HighestAvailable"
	taskLeastPrivilege   = "LeastPrivilege"
)

func logonTaskXML(sid, exe, runLevel string) string {
	escape := func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s)) // strings.Builder never returns a write error.
		return b.String()
	}
	return fmt.Sprintf(`<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <Triggers>
    <LogonTrigger><UserId>%[1]s</UserId></LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="User">
      <UserId>%[1]s</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>%[4]s</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
  </Settings>
  <Actions Context="User">
    <Exec>
      <Command>%[2]s</Command>
      <Arguments>--startup</Arguments>
      <WorkingDirectory>%[3]s</WorkingDirectory>
    </Exec>
  </Actions>
</Task>`, escape(sid), escape(exe), escape(filepath.Dir(exe)), escape(runLevel))
}

func configureAutostart(exe string, install bool) error {
	if err := CheckInteractiveUser(); err != nil {
		return fmt.Errorf("cannot configure the sign-in task: %w", err)
	}
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return fmt.Errorf("cannot identify the sign-in task user: %w", err)
	}
	sid := user.User.Sid.String()
	name := "ctlr-" + sid

	// COM initialization and all objects belong to this OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		var status *ole.OleError
		if !errors.As(err, &status) || status.Code() != 1 { // S_FALSE still requires CoUninitialize.
			return fmt.Errorf("initialize COM for Task Scheduler: %w", err)
		}
	}
	defer ole.CoUninitialize()
	object, err := oleutil.CreateObject("Schedule.Service")
	if err != nil {
		return fmt.Errorf("create Schedule.Service: %w", err)
	}
	defer object.Release()
	service, err := object.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return fmt.Errorf("query Schedule.Service IDispatch: %w", err)
	}
	defer service.Release()
	call := func(dispatch *ole.IDispatch, method string, args ...any) (*ole.VARIANT, error) {
		result, err := oleutil.CallMethod(dispatch, method, args...)
		if err != nil && result != nil {
			_ = result.Clear()
		}
		return result, err
	}
	connected, err := call(service, "Connect", nil, nil, nil, nil)
	if err != nil {
		return taskOperationError("Connect", err, token.IsElevated())
	}
	defer connected.Clear()
	root, err := call(service, "GetFolder", `\`)
	if err != nil {
		return taskOperationError("GetFolder", err, token.IsElevated())
	}
	defer root.Clear()
	folder := root.ToIDispatch()
	if folder == nil {
		return errors.New("Task Scheduler returned no root folder")
	}
	if install {
		const (
			taskCreateOrUpdate   int32 = 6
			taskLogonInteractive int32 = 3
		)
		runLevel, err := registerLogonTask(token.IsElevated(), func(runLevel string) error {
			registered, err := call(folder, "RegisterTask", name, logonTaskXML(sid, exe, runLevel), taskCreateOrUpdate, sid, nil, taskLogonInteractive, nil)
			if err == nil {
				_ = registered.Clear()
			}
			return err
		})
		if err != nil {
			return err
		}
		fmt.Printf("Configured Task Scheduler sign-in task: %s (%s)\n", name, runLevel)
		return nil
	}
	deleted, err := call(folder, "DeleteTask", name, int32(0))
	if err != nil {
		return taskOperationError("DeleteTask", err, token.IsElevated())
	}
	defer deleted.Clear()
	fmt.Printf("Removed Task Scheduler sign-in task: %s\n", name)
	return nil
}

func registerLogonTask(elevated bool, register func(string) error) (string, error) {
	registerAtLevel := func(level string) error {
		if err := register(level); err != nil {
			return fmt.Errorf("%s: %w", level, taskOperationError("RegisterTask", err, elevated))
		}
		return nil
	}
	var highestErr error
	if elevated {
		highestErr = registerAtLevel(taskHighestAvailable)
		if highestErr == nil {
			return taskHighestAvailable, nil
		}
		if !taskPermissionError(taskHRESULT(highestErr)) {
			return "", highestErr
		}
	}
	if err := registerAtLevel(taskLeastPrivilege); err != nil {
		return "", errors.Join(highestErr, err)
	}
	return taskLeastPrivilege, nil
}

func taskHRESULT(err error) uint32 {
	var status *ole.OleError
	if !errors.As(err, &status) {
		return 0
	}
	code := uint32(status.Code())
	if code == 0x80020009 { // DISP_E_EXCEPTION can wrap the actual HRESULT.
		if info, ok := status.SubError().(ole.EXCEPINFO); ok && info.SCODE() != 0 {
			code = info.SCODE()
		}
	}
	return code
}

func taskPermissionError(code uint32) bool {
	return code == 0x80070005 || code == 0x800702e4 // Access denied or elevation required.
}

func taskOperationError(method string, err error, elevated bool) error {
	code := taskHRESULT(err)
	if code == 0 {
		return fmt.Errorf("Task Scheduler %s: %w", method, err)
	}
	if method == "DeleteTask" && code == 0x80070002 { // HRESULT_FROM_WIN32(ERROR_FILE_NOT_FOUND)
		return nil
	}
	if !elevated && taskPermissionError(code) {
		return fmt.Errorf("Task Scheduler %s (HRESULT 0x%08X): if this account is an administrator, rerun ctlr as administrator under the same account: %w", method, code, err)
	}
	return fmt.Errorf("Task Scheduler %s (HRESULT 0x%08X): %w", method, code, err)
}
