//go:build darwin

package main

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation -framework Security
#include <CoreGraphics/CoreGraphics.h>
#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/hidsystem/IOLLEvent.h>
#include <Security/AuthSession.h>
#include <libproc.h>

extern void goEventTapCallback(uintptr_t handle, uint32_t type, uint32_t keycode, uint64_t flags, int physical);

static CGEventRef ctlr_event_tap_callback(CGEventTapProxy proxy, CGEventType type, CGEventRef event, void *info) {
    (void)proxy;
    uint32_t keycode = 0;
    uint64_t flags = 0;
    int physical = 0;
    if (type == kCGEventFlagsChanged) {
        keycode = (uint32_t)CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode);
        flags = CGEventGetFlags(event);
        // Quartz source metadata is a filter, not proof of hardware origin.
        physical = CGEventGetIntegerValueField(event, kCGEventSourceUnixProcessID) == 0
            && CGEventGetIntegerValueField(event, kCGEventSourceStateID) == kCGEventSourceStateHIDSystemState;
    }
    goEventTapCallback((uintptr_t)info, type, keycode, flags, physical);
    return event;
}

static inline CFMachPortRef ctlr_create_event_tap(uintptr_t handle, int include_pointer) {
    // Quartz can strip a keyboard mask on denied access without failing a mixed tap.
    CGEventMask mask = CGEventMaskBit(kCGEventKeyDown);
    if (include_pointer) {
        mask |= CGEventMaskBit(kCGEventFlagsChanged) | CGEventMaskBit(kCGEventScrollWheel)
              | CGEventMaskBit(kCGEventLeftMouseDown) | CGEventMaskBit(kCGEventLeftMouseUp)
              | CGEventMaskBit(kCGEventRightMouseDown) | CGEventMaskBit(kCGEventRightMouseUp)
              | CGEventMaskBit(kCGEventOtherMouseDown) | CGEventMaskBit(kCGEventOtherMouseUp);
    }
    return CGEventTapCreate(kCGSessionEventTap, kCGHeadInsertEventTap, kCGEventTapOptionListenOnly,
                            mask, ctlr_event_tap_callback, (void *)handle);
}

static inline void ctlr_release_event_tap(CFMachPortRef tap) {
    CFMachPortInvalidate(tap);
    CFRelease(tap);
}

static inline int ctlr_event_tap_enabled(CFMachPortRef tap) {
    return CFMachPortIsValid(tap) && CGEventTapIsEnabled(tap);
}

static inline void ctlr_remove_event_source(CFRunLoopSourceRef source) {
    CFRunLoopRemoveSource(CFRunLoopGetCurrent(), source, kCFRunLoopDefaultMode);
    CFRunLoopSourceInvalidate(source);
    CFRelease(source);
}

static inline SInt32 ctlr_run_event_loop(void) {
    return CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.05, false);
}

static inline int ctlr_desktop_session(void) {
    SecuritySessionId session;
    SessionAttributeBits flags;
    return SessionGetInfo(callerSecuritySession, &session, &flags) == 0
        && (flags & sessionHasGraphicAccess) && !(flags & sessionIsRemote);
}
*/
import "C"

import (
	"context"
	"errors"
	"runtime"
	"runtime/cgo"
	"unsafe"
)

func desktopSession() bool { return C.ctlr_desktop_session() != 0 }

func installedTaskPath(pid int) string {
	var buf [C.PROC_PIDPATHINFO_MAXSIZE]C.char
	if C.proc_pidpath(C.int(pid), unsafe.Pointer(&buf[0]), C.uint32_t(len(buf))) <= 0 {
		return ""
	}
	return C.GoString(&buf[0])
}

// All state is accessed on the locked run-loop thread.
type darwinEventTap struct {
	ctx     context.Context
	inbox   chan<- darwinKeyEvent
	running bool
	held    uint64
	err     error
}

// darwinModifierEvent uses the per-side bits from this event, not a toggle or
// a global key-state query that could see a newer event than the callback.
func (state *darwinEventTap) modifierEvent(keycode uint32, flags uint64) darwinKeyEvent {
	var side, familySides, family uint64
	switch keycode {
	case leftCtrlCode:
		side = C.NX_DEVICELCTLKEYMASK
	case rightCtrlCode:
		side = C.NX_DEVICERCTLKEYMASK
	case leftCommandCode:
		side = C.NX_DEVICELCMDKEYMASK
	case rightCommandCode:
		side = C.NX_DEVICERCMDKEYMASK
	default:
		return darwinKeyEvent{cancel: true}
	}
	const ctrlSides = C.NX_DEVICELCTLKEYMASK | C.NX_DEVICERCTLKEYMASK
	const cmdSides = C.NX_DEVICELCMDKEYMASK | C.NX_DEVICERCMDKEYMASK
	if side&ctrlSides != 0 {
		familySides, family = ctrlSides, C.kCGEventFlagMaskControl
	} else {
		familySides, family = cmdSides, C.kCGEventFlagMaskCommand
	}
	if (flags&family != 0) != (flags&familySides != 0) {
		// This side may still be down. Require an unambiguous release before
		// accepting another press, and retain tracking for the other sides.
		state.held |= side
		return darwinKeyEvent{cancel: true}
	}
	event := darwinKeyEvent{keycode: keycode, pressed: flags&side != 0}
	if event.pressed == (state.held&side != 0) {
		return darwinKeyEvent{cancel: true}
	}
	state.held = (state.held &^ side) | (flags & side)

	const nonLockModifiers = C.kCGEventFlagMaskControl | C.kCGEventFlagMaskCommand |
		C.kCGEventFlagMaskShift | C.kCGEventFlagMaskAlternate | C.kCGEventFlagMaskSecondaryFn |
		C.kCGEventFlagMaskHelp | ctrlSides | cmdSides |
		C.NX_DEVICELSHIFTKEYMASK | C.NX_DEVICERSHIFTKEYMASK | C.NX_DEVICELALTKEYMASK | C.NX_DEVICERALTKEYMASK
	other := flags & nonLockModifiers &^ side
	if other&familySides == 0 {
		other &^= family
	}
	if event.pressed {
		event.modifiers = other
		switch other {
		case C.NX_DEVICELCTLKEYMASK | C.kCGEventFlagMaskControl:
			event.otherKey = leftCtrlCode
		case C.NX_DEVICERCTLKEYMASK | C.kCGEventFlagMaskControl:
			event.otherKey = rightCtrlCode
		case C.NX_DEVICELCMDKEYMASK | C.kCGEventFlagMaskCommand:
			event.otherKey = leftCommandCode
		case C.NX_DEVICERCMDKEYMASK | C.kCGEventFlagMaskCommand:
			event.otherKey = rightCommandCode
		}
	} else if other != 0 {
		event.cancel = true
	}
	return event
}

//export goEventTapCallback
func goEventTapCallback(handle C.uintptr_t, eventType C.uint32_t, keycode C.uint32_t, flags C.uint64_t, physical C.int) {
	state := cgo.Handle(handle).Value().(*darwinEventTap)
	if state.err != nil {
		return
	}
	var event darwinKeyEvent
	switch eventType {
	case C.kCGEventTapDisabledByTimeout, C.kCGEventTapDisabledByUserInput:
		state.err = errors.New("CGEventTap was disabled; keyboard event stream is no longer reliable")
		return
	}
	if !state.running || state.ctx.Err() != nil {
		return
	}
	if eventType == C.kCGEventFlagsChanged {
		event = state.modifierEvent(uint32(keycode), uint64(flags))
		event.physical = physical != 0
	} else {
		event.cancel = true
	}
	select {
	case <-state.ctx.Done():
	case state.inbox <- event:
	default:
		// Do not deliver any later event, particularly a release after a lost cancel.
		state.err = errors.New("CGEventTap event buffer overflow; keyboard event stream stopped")
	}
}

// listenCGEventTap observes input until cancellation or loss of stream integrity.
// The caller owns inbox. A non-nil ready closes after the first run-loop pass.
func listenCGEventTap(ctx context.Context, inbox chan<- darwinKeyEvent, ready chan<- struct{}) error {
	if ctx.Err() != nil {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	state := &darwinEventTap{ctx: ctx, inbox: inbox}
	handle := cgo.NewHandle(state)
	defer handle.Delete()

	var noTap C.CFMachPortRef
	probe := C.ctlr_create_event_tap(C.uintptr_t(handle), 0)
	if probe == noTap {
		return errors.New("CGEventTap could not observe keyboard input; check System Settings > Privacy & Security > Input Monitoring or Accessibility")
	}
	C.ctlr_release_event_tap(probe)
	if ctx.Err() != nil {
		return nil
	}

	tap := C.ctlr_create_event_tap(C.uintptr_t(handle), 1)
	if tap == noTap {
		return errors.New("CGEventTap could not create a keyboard and pointer listener")
	}
	defer C.ctlr_release_event_tap(tap)
	var noSource C.CFRunLoopSourceRef
	source := C.CFMachPortCreateRunLoopSource(C.kCFAllocatorDefault, tap, 0)
	if source == noSource {
		return errors.New("CGEventTap could not create a run-loop source")
	}
	C.CFRunLoopAddSource(C.CFRunLoopGetCurrent(), source, C.kCFRunLoopDefaultMode)
	defer C.ctlr_remove_event_source(source)

	// Short run-loop passes keep cancellation on this thread and avoid a
	// cross-thread CFRunLoopStop racing with startup or cleanup.
	for ctx.Err() == nil {
		result := C.ctlr_run_event_loop()
		if state.err != nil {
			return state.err
		}
		if result != C.kCFRunLoopRunTimedOut && result != C.kCFRunLoopRunHandledSource {
			return errors.New("CGEventTap run loop exited unexpectedly")
		}
		if C.ctlr_event_tap_enabled(tap) == 0 {
			return errors.New("CGEventTap is not enabled")
		}
		if ctx.Err() != nil {
			return nil
		}
		if !state.running {
			state.running = true
			if ready != nil {
				close(ready)
			}
		}
	}
	return nil
}
