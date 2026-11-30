//go:build linux

package main

/*
#cgo LDFLAGS: -lX11 -lXtst
#include <X11/Xlib.h>
#include <X11/extensions/record.h>

// Go callback, implemented in Go below
extern void xrecordInputCallback(int type, int detail);

// C callback for XRecord, calls Go callback
static void xrecord_intercept_cb(XPointer closure, XRecordInterceptData *data) {
	if (data->category == XRecordFromServer) {
		for (unsigned long i = 0; i + 8 <= data->data_len; i += 8) {
			const unsigned char *ptr = data->data + 4 * i;
			xrecordInputCallback(ptr[0] & 0x7F, ptr[1]);
		}
	}
	XRecordFreeData(data);
}

// Wrapper to create record context (handles XRecordAllClients internally)
static XRecordContext create_xrecord_context(Display *ctrl, XRecordRange *range) {
	XRecordClientSpec client = XRecordAllClients;
	return XRecordCreateContext(ctrl, 0, &client, 1, &range, 1);
}

// Wrapper to enable record context (blocking call)
static int enable_xrecord(Display *data, XRecordContext ctx) {
	return XRecordEnableContext(data, ctx, xrecord_intercept_cb, NULL);
}
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"time"
	"unsafe"

	"github.com/grafov/evdev"
)

// x11Chan carries events from the C callback to Go.
var x11Chan chan<- message

//export xrecordInputCallback
func xrecordInputCallback(eventType C.int, detail C.int) {
	if x11Chan == nil {
		return
	}
	event := xrecordInputEvent(int(eventType), int(detail))
	if event.Type == 0 {
		return
	}
	x11Chan <- message{Events: []evdev.InputEvent{event}}
}

func xrecordInputEvent(eventType, detail int) evdev.InputEvent {
	if eventType == C.ButtonPress || eventType == C.ButtonRelease {
		var value int32
		if eventType == C.ButtonPress {
			value = 1
		}
		// X11 uses buttons 4 through 7 for vertical and horizontal scrolling.
		if detail >= 4 && detail <= 7 {
			if value == 1 {
				code := uint16(evdev.REL_WHEEL)
				if detail >= 6 {
					code = evdev.REL_HWHEEL
				}
				return evdev.InputEvent{Type: evdev.EV_REL, Code: code, Value: 1}
			}
		} else if detail > 0 {
			return evdev.InputEvent{Type: evdev.EV_KEY, Code: evdev.BTN_MOUSE, Value: value}
		}
	} else if (eventType == C.KeyPress || eventType == C.KeyRelease) && detail >= 8 {
		event := evdev.InputEvent{Type: evdev.EV_KEY, Code: uint16(detail - 8)}
		if eventType == C.KeyPress {
			event.Value = 1
		}
		return event
	}
	return evdev.InputEvent{}
}

// listenX11Record captures X11 key and button events, including VNC/XTest.
// It blocks and runs in a separate goroutine.
func listenX11Record(ctx context.Context, inbox chan<- message, interactive bool) {
	if os.Getenv("DISPLAY") == "" {
		const message = "X11: DISPLAY is not set; XRecord was not started"
		if isWaylandSession() {
			logo(message)
		} else {
			loge(message)
		}
		return
	}

	logX11Error := retryLog(interactive)
	for {
		select {
		case <-ctx.Done():
			logo("X11: XRecord stopped")
			return
		default:
		}

		if err := runX11Record(ctx, inbox); err != nil {
			logX11Error("X11: %v; restarting in 5 seconds...", err)
			select {
			case <-ctx.Done():
				logo("X11: XRecord stopped")
				return
			case <-time.After(5 * time.Second):
			}
		} else {
			logo("X11: XRecord finished")
			return
		}
	}
}

// runX11Record creates an XRecord context and captures events.
// It returns nil on normal completion or an error on failure.
func runX11Record(_ context.Context, inbox chan<- message) error {
	// Use separate display connections to create the context and read events.
	ctrlDisplay := C.XOpenDisplay(nil)
	if ctrlDisplay == nil {
		return fmt.Errorf("could not open control display")
	}
	defer C.XCloseDisplay(ctrlDisplay)

	dataDisplay := C.XOpenDisplay(nil)
	if dataDisplay == nil {
		return fmt.Errorf("could not open data display")
	}
	defer C.XCloseDisplay(dataDisplay)

	// Check whether XRecord is supported.
	var major, minor C.int
	if C.XRecordQueryVersion(ctrlDisplay, &major, &minor) == 0 {
		return fmt.Errorf("XRecord extension is not supported")
	}

	// Capture keyboard and mouse button events.
	recordRange := C.XRecordAllocRange()
	if recordRange == nil {
		return fmt.Errorf("could not allocate XRecordRange")
	}
	defer C.XFree(unsafe.Pointer(recordRange))
	recordRange.device_events.first = C.KeyPress
	recordRange.device_events.last = C.ButtonRelease

	// Create a record context that captures events from all clients.
	xrCtx := C.create_xrecord_context(ctrlDisplay, recordRange)
	if xrCtx == 0 {
		return fmt.Errorf("could not create XRecordContext")
	}
	defer C.XRecordFreeContext(ctrlDisplay, xrCtx)

	// Sync the control connection so the server registers the context
	// before XRecordEnableContext runs on the data connection.
	C.XSync(ctrlDisplay, 0)

	x11Chan = inbox
	logo("X11: XRecord started (version %d.%d)", int(major), int(minor))

	ret := C.enable_xrecord(dataDisplay, xrCtx)
	if ret == 0 {
		return fmt.Errorf("XRecord exited with an error")
	}
	return nil
}
