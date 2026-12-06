//go:build linux

package main

/*
#cgo pkg-config: xcb
#include <stdlib.h>
#include <string.h>
#include <xcb/xcb.h>
#include <xcb/xcbext.h>
#include <X11/Xmd.h>
#include <X11/keysym.h>
#include <X11/extensions/xtestproto.h>

static int ctlr_remote_checked(xcb_connection_t *conn, const xcb_protocol_request_t *protocol, void *request, size_t size) {
	struct iovec parts[3] = { [2] = { request, size } };
	xcb_void_cookie_t cookie = { xcb_send_request(conn, XCB_REQUEST_CHECKED, parts + 2, protocol) };
	if (!cookie.sequence) return 0;
	xcb_generic_error_t *err = xcb_request_check(conn, cookie);
	int ok = !err && !xcb_connection_has_error(conn);
	free(err);
	return ok;
}

static int ctlr_remote_fake_key(xcb_connection_t *conn, uint8_t code, int press) {
	static xcb_extension_t xtest = { "XTEST", 0 };
	const xcb_query_extension_reply_t *extension = xcb_get_extension_data(conn, &xtest);
	if (!extension || !extension->present) return 0;
	const xcb_protocol_request_t protocol = { 1, &xtest, X_XTestFakeInput, 1 };
	xXTestFakeInputReq request = { .type = press ? XCB_KEY_PRESS : XCB_KEY_RELEASE, .detail = code };
	return ctlr_remote_checked(conn, &protocol, &request, sizeof(request));
}

static int ctlr_remote_mark(xcb_connection_t *conn, int begin) {
	// Ordered delimiters in the RECORD stream also cover a partial Ctrl-only chord.
	const xcb_protocol_request_t protocol = { 1, NULL, XCB_NO_OPERATION, 1 };
	char request[8] = { 0, 0, 0, 0, 'C', 'T', 'L', begin ? '[' : ']' };
	return ctlr_remote_checked(conn, &protocol, request, sizeof(request));
}

static xcb_window_t ctlr_remote_root(xcb_connection_t *conn, int screen) {
	xcb_screen_iterator_t it = xcb_setup_roots_iterator(xcb_get_setup(conn));
	while (screen-- > 0 && it.rem) xcb_screen_next(&it);
	return it.rem ? it.data->root : XCB_NONE;
}

static xcb_atom_t ctlr_remote_atom(xcb_connection_t *conn, const char *name) {
	xcb_intern_atom_reply_t *reply = xcb_intern_atom_reply(conn,
		xcb_intern_atom(conn, 0, strlen(name), name), NULL);
	xcb_atom_t atom = reply ? reply->atom : XCB_NONE;
	free(reply);
	return atom;
}

static int ctlr_remote_property(xcb_connection_t *conn, xcb_window_t win,
		xcb_atom_t prop, xcb_atom_t type, uint8_t format, void *out, int size) {
	// The checked reply consumes BadWindow on this connection, not via Xlib's global handler.
	xcb_get_property_reply_t *reply = xcb_get_property_reply(conn,
		xcb_get_property(conn, 0, win, prop, type, 0, (size + 3) / 4), NULL);
	int n = -1;
	if (reply && reply->type == XCB_NONE) n = 0;
	if (reply && reply->type == type && reply->format == format && !reply->bytes_after) {
		int length = xcb_get_property_value_length(reply);
		if (length <= size) {
			memcpy(out, xcb_get_property_value(reply), length);
			n = length;
		}
	}
	free(reply);
	return n;
}

static xcb_window_t ctlr_remote_focus(xcb_connection_t *conn) {
	xcb_get_input_focus_reply_t *reply = xcb_get_input_focus_reply(conn, xcb_get_input_focus(conn), NULL);
	xcb_window_t focus = reply ? reply->focus : XCB_NONE;
	free(reply);
	return focus;
}

static xcb_window_t ctlr_remote_parent(xcb_connection_t *conn, xcb_window_t win) {
	xcb_query_tree_reply_t *reply = xcb_query_tree_reply(conn, xcb_query_tree(conn, win), NULL);
	xcb_window_t parent = reply ? reply->parent : XCB_NONE;
	free(reply);
	return parent;
}

static int ctlr_remote_resolve(xcb_connection_t *conn, int index, uint8_t *ctrl, uint8_t *digit) {
	const xcb_setup_t *setup = xcb_get_setup(conn);
	int first = setup->min_keycode, count = setup->max_keycode - first + 1;
	xcb_get_keyboard_mapping_reply_t *reply = xcb_get_keyboard_mapping_reply(conn,
		xcb_get_keyboard_mapping(conn, first, count), NULL);
	if (!reply) return 0;
	xcb_keysym_t *symbols = xcb_get_keyboard_mapping_keysyms(reply);
	// Prefer the primary symbol, not a duplicate on a secondary level.
	for (int col = 0; col < reply->keysyms_per_keycode; ++col) {
		for (int row = 0; row < count; ++row) {
			xcb_keysym_t sym = symbols[row * reply->keysyms_per_keycode + col];
			if (!*ctrl && sym == (index ? XK_Control_R : XK_Control_L)) *ctrl = first + row;
			if (!*digit && sym == (index ? XK_2 : XK_1)) *digit = first + row;
		}
	}
	free(reply);
	return *ctrl && *digit && *ctrl != *digit;
}

static int ctlr_remote_keys_clear(xcb_connection_t *conn, uint8_t ctrl, uint8_t digit, uint8_t own_ctrl) {
	xcb_get_modifier_mapping_cookie_t map_cookie = xcb_get_modifier_mapping(conn);
	xcb_query_keymap_cookie_t keys_cookie = xcb_query_keymap(conn);
	xcb_get_modifier_mapping_reply_t *map = xcb_get_modifier_mapping_reply(conn, map_cookie, NULL);
	xcb_query_keymap_reply_t *keys = xcb_query_keymap_reply(conn, keys_cookie, NULL);
	int clear = 0;
	if (map && keys) {
		#define CTLR_DOWN(k) (keys->keys[(k) / 8] & (1u << ((k) % 8)))
		clear = !CTLR_DOWN(digit) && (!!CTLR_DOWN(ctrl) == !!own_ctrl);
		xcb_keycode_t *mods = xcb_get_modifier_mapping_keycodes(map);
		for (int i = 0; clear && i < 8 * map->keycodes_per_modifier; ++i) {
			uint8_t key = mods[i];
			if (key && key != own_ctrl && CTLR_DOWN(key)) clear = 0;
		}
		#undef CTLR_DOWN
	}
	free(keys);
	free(map);
	return clear;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unsafe"
)

type remminaX11 struct {
	conn                             *C.xcb_connection_t
	root                             C.xcb_window_t
	active, pid, kind, normal, motif C.xcb_atom_t
}

func (x remminaX11) property(win C.xcb_window_t, prop, kind C.xcb_atom_t, format C.uint8_t, out unsafe.Pointer, size int) int {
	return int(C.ctlr_remote_property(x.conn, win, prop, kind, format, out, C.int(size)))
}

func (x remminaX11) foreground() C.xcb_window_t {
	var active C.xcb_window_t
	n := x.property(x.root, x.active, C.XCB_ATOM_WINDOW, 32, unsafe.Pointer(&active), 4)
	focus := C.ctlr_remote_focus(x.conn)
	if n < 0 || focus <= 1 || focus == x.root {
		return 0
	}
	if active == 0 {
		return focus
	}
	for i := 0; i < 32 && focus > 1 && focus != x.root; i++ {
		if focus == active {
			return active
		}
		focus = C.ctlr_remote_parent(x.conn, focus)
	}
	return 0
}

func (x remminaX11) connectionPID(win C.xcb_window_t) (uint32, string) {
	var pid uint32
	if x.property(win, x.pid, C.XCB_ATOM_CARDINAL, 32, unsafe.Pointer(&pid), 4) != 4 {
		return 0, ""
	}
	process := processName(pid)
	if !isRDPClientProcess(process) {
		return 0, ""
	}
	// Only confirmed local remote-client processes get rejection diagnostics.
	reject := func(format string, args ...any) (uint32, string) {
		return 0, fmt.Sprintf("Remote layout forwarding skipped: process=%q pid=%d window=0x%x: %s",
			strings.TrimSpace(process), pid, uint32(win), fmt.Sprintf(format, args...))
	}
	var class [128]byte
	n := x.property(win, C.XCB_ATOM_WM_CLASS, C.XCB_ATOM_STRING, 8, unsafe.Pointer(&class[0]), len(class))
	if n <= 0 {
		return reject("WM_CLASS missing, unreadable, malformed or oversized (read=%d)", n)
	}
	if !isRDPClientWindowClass(process, string(class[:n])) {
		return reject("WM_CLASS=%q is not a supported client class", string(class[:n]))
	}
	var kinds [32]uint32
	n = x.property(win, x.kind, C.XCB_ATOM_ATOM, 32, unsafe.Pointer(&kinds[0]), int(unsafe.Sizeof(kinds)))
	if n < 0 || n%4 != 0 {
		return reject("_NET_WM_WINDOW_TYPE unreadable, malformed or oversized (read=%d)", n)
	}
	if !isRDPClientWindowType(process, kinds[:n/4], uint32(x.normal)) {
		return reject("_NET_WM_WINDOW_TYPE=%v rejected (NORMAL atom=%d)", kinds[:n/4], uint32(x.normal))
	}
	var transient C.xcb_window_t
	if n = x.property(win, C.XCB_ATOM_WM_TRANSIENT_FOR, C.XCB_ATOM_WINDOW, 32, unsafe.Pointer(&transient), 4); n != 0 {
		return reject("WM_TRANSIENT_FOR present or unreadable (read=%d parent=0x%x)", n, uint32(transient))
	}
	// KRDC shares its main window with its start page and protocol tabs; these
	// properties identify the application, not a connected RDP view.
	if strings.EqualFold(strings.TrimSpace(process), "krdc") {
		return pid, ""
	}
	// Remmina 1.4.29's profile manager uses GTK client-side decorations;
	// its connection window does not. This is not an RDP tab or liveness marker.
	var hints [5]uint32
	n = x.property(win, x.motif, x.motif, 32, unsafe.Pointer(&hints[0]), int(unsafe.Sizeof(hints)))
	if n < 0 || (n != 0 && (n != int(unsafe.Sizeof(hints)) || hints[0]&2 != 0 && hints[2] == 0)) {
		return reject("_MOTIF_WM_HINTS rejected as a Remmina manager or malformed window (read=%d hints=%v)", n, hints)
	}
	return pid, ""
}

type remminaChordIO struct {
	resolve func(index int) (ctrl, digit byte)
	prepare func(ctrl, digit, ownCtrl byte) error
	key     func(code byte, press bool) error
	pause   func()
	mark    func(begin bool) error
}

func sendRemoteLayoutChord(io remminaChordIO, index int) (err error) {
	if index < 0 || index > 1 {
		return fmt.Errorf("remote layout index %d is out of range", index)
	}
	ctrl, digit := io.resolve(index)
	if ctrl == 0 || digit == 0 || ctrl == digit {
		return errors.New("could not resolve separate Control and digit keycodes")
	}
	if err := io.mark(true); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, io.mark(false)) }()
	if err := io.prepare(ctrl, digit, 0); err != nil {
		return err
	}
	if err := io.key(ctrl, true); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, io.key(ctrl, false)) }()
	io.pause()
	if err := io.prepare(ctrl, digit, ctrl); err != nil {
		return err
	}
	if err := io.key(digit, true); err != nil {
		return err
	}
	if err := io.key(digit, false); err != nil {
		return errors.Join(err, io.key(digit, false))
	}
	io.pause()
	return nil
}

func forwardRemoteLayout(index int, interactive bool) {
	display := os.Getenv("DISPLAY")
	// Do not send XTest across TCP or SSH-forwarded X displays.
	if (!strings.HasPrefix(display, ":") && !strings.HasPrefix(display, "unix:")) || isWaylandSession() {
		return
	}
	cdisplay := C.CString(display)
	defer C.free(unsafe.Pointer(cdisplay))
	var screen C.int
	conn := C.xcb_connect(cdisplay, &screen)
	defer C.xcb_disconnect(conn)
	if C.xcb_connection_has_error(conn) != 0 {
		return
	}
	atom := func(name string) C.xcb_atom_t {
		cname := C.CString(name)
		defer C.free(unsafe.Pointer(cname))
		return C.ctlr_remote_atom(conn, cname)
	}
	x := remminaX11{conn, C.ctlr_remote_root(conn, screen), atom("_NET_ACTIVE_WINDOW"), atom("_NET_WM_PID"),
		atom("_NET_WM_WINDOW_TYPE"), atom("_NET_WM_WINDOW_TYPE_NORMAL"), atom("_MOTIF_WM_HINTS")}
	win := x.foreground()
	if win == 0 {
		return
	}
	pid, rejection := x.connectionPID(win)
	if pid == 0 {
		if interactive && rejection != "" {
			logo("%s", rejection)
		}
		return
	}
	client := strings.TrimSpace(processName(pid))
	if interactive {
		logo("RDP client window detected: process=%s pid=%d window=0x%x", client, pid, uint32(win))
	}
	var ctrlCode, digitCode byte
	io := remminaChordIO{
		resolve: func(index int) (byte, byte) {
			var ctrl, digit C.uint8_t
			C.ctlr_remote_resolve(conn, C.int(index), &ctrl, &digit)
			ctrlCode, digitCode = byte(ctrl), byte(digit)
			return byte(ctrl), byte(digit)
		},
		prepare: func(ctrl, digit, ownCtrl byte) error {
			if current, rejection := x.connectionPID(win); current != pid {
				if interactive && rejection != "" {
					logo("%s", rejection)
				}
				return errors.New("the foreground remote desktop client changed")
			}
			if C.ctlr_remote_keys_clear(conn, C.uint8_t(ctrl), C.uint8_t(digit), C.uint8_t(ownCtrl)) == 0 {
				return errors.New("conflicting X11 keyboard state")
			}
			if x.foreground() != win {
				return errors.New("the foreground remote desktop client changed")
			}
			return nil
		},
		key: func(code byte, press bool) error {
			var down C.int
			if press {
				down = 1
			}
			if C.ctlr_remote_fake_key(conn, C.uint8_t(code), down) == 0 {
				return fmt.Errorf("XTest rejected keycode %d (press=%t)", code, press)
			}
			return nil
		},
		pause: func() { time.Sleep(30 * time.Millisecond) },
		mark: func(begin bool) error {
			var start C.int
			if begin {
				start = 1
			}
			if C.ctlr_remote_mark(conn, start) == 0 {
				return errors.New("could not mark the synthetic X11 chord")
			}
			return nil
		},
	}
	if err := sendRemoteLayoutChord(io, index); err != nil {
		loge("Cannot inject the remote desktop layout shortcut: %v", err)
	} else if interactive {
		logo("Sent Ctrl+%d via XTest: process=%s pid=%d window=0x%x Ctrl keycode=%d digit keycode=%d (remote delivery not confirmed)", index+1, client, pid, uint32(win), ctrlCode, digitCode)
	}
}
