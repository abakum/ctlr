//go:build linux

package main

/*
#cgo pkg-config: xcb
#include <stdlib.h>
#include <string.h>
#include <sys/uio.h>
#include <xcb/xcb.h>
#include <xcb/xcbext.h>
#include <X11/Xmd.h>
#include <X11/extensions/XKBproto.h>
#include <X11/extensions/recordproto.h>
#include <X11/extensions/xtestproto.h>
#include <linux/input.h>
#include <sys/ioctl.h>

static xcb_extension_t record_ext = {"RECORD", 0};
static xcb_extension_t xkb_ext = {"XKEYBOARD", 0};

static unsigned int send_extension(xcb_connection_t *c, xcb_extension_t *ext,
		uint8_t op, int isvoid, void *data, size_t size) {
	struct iovec parts[3] = {{0}, {0}, {data, size}};
	xcb_protocol_request_t request = {1, ext, op, isvoid};
	return xcb_send_request(c, XCB_REQUEST_CHECKED, parts + 2, &request);
}

static int checked(xcb_connection_t *c, unsigned int sequence) {
	xcb_void_cookie_t cookie = {sequence};
	xcb_generic_error_t *error = xcb_request_check(c, cookie);
	int ok = !error && sequence && !xcb_connection_has_error(c);
	free(error);
	return ok;
}

static int setup_xkb(xcb_connection_t *c) {
	const xcb_query_extension_reply_t *ext = xcb_get_extension_data(c, &xkb_ext);
	if (!ext || !ext->present) return 0;
	xkbUseExtensionReq use = {.wantedMajor = XkbMajorVersion, .wantedMinor = XkbMinorVersion};
	unsigned int seq = send_extension(c, &xkb_ext, X_kbUseExtension, 0, &use, sizeof(use));
	xkbUseExtensionReply *reply = xcb_wait_for_reply(c, seq, NULL);
	int supported = reply && reply->supported;
	free(reply);
	if (!supported) return 0;
	int events = XkbNewKeyboardNotifyMask | XkbMapNotifyMask;
	xkbSelectEventsReq select = {.deviceSpec = XkbUseCoreKbd, .affectWhich = events,
		.selectAll = events, .affectMap = XkbAllMapComponentsMask, .map = XkbAllMapComponentsMask};
	if (!checked(c, send_extension(c, &xkb_ext, X_kbSelectEvents, 1, &select, sizeof(select)))) return 0;
	return ext->first_event;
}

static int setup_record(xcb_connection_t *c, uint32_t id, uint32_t client, uint8_t xkb_event) {
	const xcb_query_extension_reply_t *ext = xcb_get_extension_data(c, &record_ext);
	if (!ext || !ext->present) return 0;
	xRecordQueryVersionReq version = {.majorVersion = 1, .minorVersion = 13};
	unsigned int seq = send_extension(c, &record_ext, X_RecordQueryVersion, 0, &version, sizeof(version));
	xRecordQueryVersionReply *reply = xcb_wait_for_reply(c, seq, NULL);
	if (!reply) return 0;
	free(reply);
	uint8_t xkb_opcode = xcb_get_extension_data(c, &xkb_ext)->major_opcode;
	struct {
		xRecordCreateContextReq req;
		uint32_t client;
		xRecordRange range[4];
	} create = {{.context = id, .nClients = 1, .nRanges = 4}, XRecordAllClients,
		{{.deviceEventsFirst = XCB_KEY_PRESS, .deviceEventsLast = XCB_BUTTON_RELEASE,
		 .coreRequestsFirst = XCB_NO_OPERATION, .coreRequestsLast = XCB_NO_OPERATION,
		 .clientDied = 1},
		 {.coreRequestsFirst = XCB_CHANGE_KEYBOARD_MAPPING, .coreRequestsLast = XCB_CHANGE_KEYBOARD_MAPPING},
		 {.coreRequestsFirst = XCB_SET_MODIFIER_MAPPING, .coreRequestsLast = XCB_SET_MODIFIER_MAPPING},
		 {.extRequestsMajorFirst = xkb_opcode, .extRequestsMajorLast = xkb_opcode,
		  .extRequestsMinorFirst = X_kbSetMap, .extRequestsMinorLast = X_kbGetKbdByName}}};
	if (!checked(c, send_extension(c, &record_ext, X_RecordCreateContext, 1, &create, sizeof(create)))) return 0;
	// The control client is selected separately so the stream only contains its
	// QueryKeymap replies and XKB notifications, not other clients' copies.
	struct {
		xRecordRegisterClientsReq req;
		uint32_t client;
		xRecordRange range[2];
	} register_client = {{.context = id, .nClients = 1, .nRanges = 2}, client,
		{{.coreRepliesFirst = XCB_QUERY_KEYMAP, .coreRepliesLast = XCB_QUERY_KEYMAP,
		 .deliveredEventsFirst = xkb_event, .deliveredEventsLast = xkb_event},
		 {.deliveredEventsFirst = XCB_MAPPING_NOTIFY, .deliveredEventsLast = XCB_MAPPING_NOTIFY}}};
	return checked(c, send_extension(c, &record_ext, X_RecordRegisterClients, 1, &register_client, sizeof(register_client))) ? xkb_opcode : 0;
}

static unsigned int enable_record(xcb_connection_t *c, uint32_t id) {
	xRecordEnableContextReq enable = {.context = id};
	return send_extension(c, &record_ext, X_RecordEnableContext, 0, &enable, sizeof(enable));
}

static void *get_xkb_map(xcb_connection_t *c) {
	xkbGetMapReq map = {.deviceSpec = XkbUseCoreKbd, .full = XkbKeySymsMask | XkbModifierMapMask};
	return xcb_wait_for_reply(c, send_extension(c, &xkb_ext, X_kbGetMap, 0, &map, sizeof(map)), NULL);
}

static int record_marked_chord(int digit) {
	xcb_connection_t *c = xcb_connect(NULL, NULL);
	xcb_extension_t xtest = {"XTEST", 0};
	xcb_protocol_request_t nop = {1, NULL, XCB_NO_OPERATION, 1};
	char marker[8] = {0, 0, 0, 0, 'C', 'T', 'L', '['};
	struct iovec parts[3] = {{0}, {0}, {marker, sizeof(marker)}};
	int ok = checked(c, xcb_send_request(c, XCB_REQUEST_CHECKED, parts + 2, &nop));
	xXTestFakeInputReq key = {.type = XCB_KEY_PRESS, .detail = 37};
	ok &= checked(c, send_extension(c, &xtest, X_XTestFakeInput, 1, &key, sizeof(key)));
	if (digit) {
		key.detail = 10;
		ok &= checked(c, send_extension(c, &xtest, X_XTestFakeInput, 1, &key, sizeof(key)));
		key.type = XCB_KEY_RELEASE;
		ok &= checked(c, send_extension(c, &xtest, X_XTestFakeInput, 1, &key, sizeof(key)));
	}
	key.type = XCB_KEY_RELEASE;
	key.detail = 37;
	ok &= checked(c, send_extension(c, &xtest, X_XTestFakeInput, 1, &key, sizeof(key)));
	marker[7] = ']';
	parts[2] = (struct iovec){marker, sizeof(marker)};
	ok &= checked(c, xcb_send_request(c, XCB_REQUEST_CHECKED, parts + 2, &nop));
	xcb_disconnect(c);
	return ok;
}

static int evdev_key_state(int fd, unsigned char *down, size_t size) {
	unsigned long bits[(KEY_MAX + 1) / (8 * sizeof(unsigned long))] = {0};
	if (ioctl(fd, EVIOCGKEY(sizeof(bits)), bits) < 0) return 0;
	for (size_t i = 0; i < size; i++) {
		down[i] = (bits[i / (8 * sizeof(unsigned long))] >> (i % (8 * sizeof(unsigned long)))) & 1;
	}
	return 1;
}
*/
import "C"

import (
	"context"
	"encoding/binary"
	"fmt"
	"time"
	"unsafe"

	"github.com/grafov/evdev"
	"golang.org/x/sys/unix"
)

// xrecordMarkedChord is used by the opt-in integration test on an isolated display.
func xrecordMarkedChord(digit bool) bool {
	var include C.int
	if digit {
		include = 1
	}
	return C.record_marked_chord(include) != 0
}

func readXRecordKeymap(ctrl *C.xcb_connection_t) (xrecordKeymap, error) {
	var mapping xrecordKeymap
	reply := C.get_xkb_map(ctrl)
	if reply == nil {
		return mapping, fmt.Errorf("could not read XKB map")
	}
	defer C.free(reply)
	h := (*C.xkbGetMapReply)(reply)
	n := int(h.length)*4 - 8 // XKB GetMap has a 40-byte fixed reply.
	if n < 0 {
		return mapping, fmt.Errorf("short XKB map reply")
	}
	return decodeXRecordKeymap(uint8(h.firstKeySym), int(h.nKeySyms), int(h.totalModMapKeys), C.GoBytes(unsafe.Add(reply, 40), C.int(n)))
}

func evdevHeld(device *evdev.InputDevice, left, right uint16) map[uint16]bool {
	held := make(map[uint16]bool)
	if len(device.Capabilities["EV_KEY"]) == 0 {
		return held
	}
	var down [C.KEY_MAX + 1]C.uchar
	if C.evdev_key_state(C.int(device.File.Fd()), &down[0], C.size_t(len(down))) == 0 {
		return nil
	}
	for code, value := range down {
		if value != 0 && evdevModifier(uint16(code), left, right) {
			held[uint16(code)] = true
		}
	}
	return held
}

type xrecordMessage struct {
	takeover chan struct{}
	ready    bool
	lost     bool
	position int
}

func listenX11Record(ctx context.Context, inbox chan<- xrecordMessage, interactive bool) {
	logError := retryLog(interactive)
	for ctx.Err() == nil {
		err := runX11Record(ctx, inbox, interactive)
		if ctx.Err() != nil {
			return
		}
		logError("X11: %v; falling back to evdev and retrying XRecord in 5 seconds", err)
		if !sendInput(ctx, inbox, xrecordMessage{lost: true}) {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

func probeX11Display() error {
	conn := C.xcb_connect(nil, nil)
	defer C.xcb_disconnect(conn)
	if C.xcb_connection_has_error(conn) != 0 {
		return fmt.Errorf("could not connect to display")
	}
	return nil
}

func runX11Record(ctx context.Context, inbox chan<- xrecordMessage, interactive bool) error {
	ctrl := C.xcb_connect(nil, nil)
	defer C.xcb_disconnect(ctrl)
	data := C.xcb_connect(nil, nil)
	defer C.xcb_disconnect(data)
	if C.xcb_connection_has_error(ctrl) != 0 || C.xcb_connection_has_error(data) != 0 {
		return fmt.Errorf("could not connect to display")
	}
	xkbEvent := byte(C.setup_xkb(ctrl))
	if xkbEvent == 0 {
		return fmt.Errorf("could not subscribe to XKB map changes")
	}
	id := C.xcb_generate_id(ctrl)
	client := uint32(C.xcb_get_setup(ctrl).resource_id_base)
	xkbOpcode := byte(C.setup_record(ctrl, id, C.uint32_t(client), C.uint8_t(xkbEvent)))
	if xkbOpcode == 0 {
		return fmt.Errorf("could not create RECORD context")
	}
	seq := C.enable_record(data, id)
	if seq == 0 || C.xcb_flush(data) <= 0 {
		return fmt.Errorf("could not enable RECORD context")
	}
	fds := []unix.PollFd{{Fd: int32(C.xcb_get_file_descriptor(data)), Events: unix.POLLIN}}
	var tracker xrecordTapTracker
	var keymap xrecordKeymap
	var snapshotPending, active bool
	var snapshotSequence uint16
	snapshotDeadline := time.Now().Add(2 * time.Second)
	syntheticClients := make(map[uint32]bool)
	refresh := func() error {
		tracker = xrecordTapTracker{}
		mapping, err := readXRecordKeymap(ctrl)
		if err != nil {
			return err
		}
		keymap = mapping
		// XQueryKeymap's wire equivalent. Initialize from its intercepted
		// reply in the RECORD stream, not from the separate connection.
		cookie := C.xcb_query_keymap(ctrl)
		snapshotSequence = uint16(cookie.sequence)
		snapshotPending = true
		snapshotDeadline = time.Now().Add(2 * time.Second)
		var protocolError *C.xcb_generic_error_t
		reply := C.xcb_query_keymap_reply(ctrl, cookie, &protocolError)
		C.free(unsafe.Pointer(protocolError))
		if reply == nil {
			return fmt.Errorf("could not query X11 key state")
		}
		C.free(unsafe.Pointer(reply))
		// Do not let map notifications accumulate on the control connection.
		for event := C.xcb_poll_for_queued_event(ctrl); event != nil; event = C.xcb_poll_for_queued_event(ctrl) {
			C.free(unsafe.Pointer(event))
		}
		return nil
	}
	for ctx.Err() == nil {
		if (!active || snapshotPending) && time.Now().After(snapshotDeadline) {
			return fmt.Errorf("RECORD did not deliver a key state snapshot")
		}
		var reply unsafe.Pointer
		var protocolError *C.xcb_generic_error_t
		if C.xcb_poll_for_reply(data, seq, &reply, &protocolError) == 0 {
			if C.xcb_connection_has_error(data) != 0 {
				return fmt.Errorf("RECORD connection lost")
			}
			// A legacy repeat's release and press can arrive in separate replies.
			if active && !snapshotPending && tracker.pendingRelease && !time.Now().Before(tracker.releaseAt) {
				if completed := tracker.flushRelease(); completed != 0 && !sendInput(ctx, inbox, xrecordMessage{position: completed}) {
					return ctx.Err()
				}
			}
			_, err := unix.Poll(fds, 20)
			if err != nil && err != unix.EINTR {
				return err
			}
			continue
		}
		if protocolError != nil {
			C.free(unsafe.Pointer(protocolError))
			C.free(reply)
			return fmt.Errorf("RECORD enable request failed")
		}
		if reply == nil {
			return fmt.Errorf("RECORD connection ended")
		}
		header := (*C.xRecordEnableContextReply)(reply)
		category, source, swapped := header.category, uint32(header.idBase), header.clientSwapped != 0
		payload := C.GoBytes(unsafe.Add(reply, 32), C.int(header.length*4))
		C.free(reply)
		switch category {
		case C.XRecordStartOfData:
			takeover := make(chan struct{})
			if !sendInput(ctx, inbox, xrecordMessage{takeover: takeover}) {
				return ctx.Err()
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-takeover:
			}
			if err := refresh(); err != nil {
				return err
			}
		case C.XRecordEndOfData:
			return fmt.Errorf("RECORD context ended")
		case C.XRecordClientDied:
			delete(syntheticClients, source)
		case C.XRecordFromClient:
			// The sender brackets XTest (including partial attempts). Still
			// track all modifier transitions so held state stays current.
			for len(payload) >= 4 {
				var order binary.ByteOrder = binary.NativeEndian
				if swapped {
					if binary.NativeEndian.Uint16([]byte{0, 1}) == 1 {
						order = binary.LittleEndian
					} else {
						order = binary.BigEndian
					}
				}
				words := uint32(order.Uint16(payload[2:]))
				if words == 0 && len(payload) >= 8 {
					words = order.Uint32(payload[4:]) // BIG-REQUESTS
				}
				if words > uint32(len(payload)/4) {
					return fmt.Errorf("incomplete RECORD request")
				}
				n := int(words) * 4
				if n < 4 || n > len(payload) {
					break
				}
				if payload[0] == C.XCB_CHANGE_KEYBOARD_MAPPING || payload[0] == C.XCB_SET_MODIFIER_MAPPING ||
					(payload[0] == xkbOpcode && (payload[1] == C.X_kbSetMap || payload[1] == C.X_kbSetCompatMap || payload[1] == C.X_kbGetKbdByName)) {
					if err := refresh(); err != nil {
						return err
					}
				} else if n == 8 && payload[0] == C.XCB_NO_OPERATION {
					switch string(payload[4:8]) {
					case "CTL[":
						tracker.cancel()
						syntheticClients[source] = true
					case "CTL]":
						tracker.cancel()
						delete(syntheticClients, source)
					}
				}
				payload = payload[n:]
			}
		case C.XRecordFromServer:
			for len(payload) >= 32 {
				p := payload[:32]
				payload = payload[32:]
				if source == client {
					if p[0] == xkbEvent || (p[0] == C.XCB_MAPPING_NOTIFY && p[4] != C.XCB_MAPPING_POINTER) {
						if err := refresh(); err != nil {
							return err
						}
					} else if p[0] == 1 && len(payload) >= 8 && snapshotPending && binary.NativeEndian.Uint16(p[2:]) == snapshotSequence {
						var down [32]byte
						copy(down[:24], p[8:])
						copy(down[24:], payload[:8])
						payload = payload[8:]
						tracker.reset(keymap, down)
						snapshotPending = false
						if !active {
							active = true
							logo("X11: XRecord started")
						}
						if !sendInput(ctx, inbox, xrecordMessage{ready: true}) {
							return ctx.Err()
						}
					} else if p[0] == 1 && len(payload) >= 8 {
						payload = payload[8:] // superseded QueryKeymap reply
					}
				} else if source == 0 && active && !snapshotPending {
					typ, code := int(p[0]), int(p[1])
					released, pressed := tracker.event(typ, code, binary.NativeEndian.Uint32(p[4:]), len(syntheticClients) != 0)
					if interactive && typ >= 2 && typ <= 3 && keymap[code].position != 0 {
						logo("X11 code:%v position:%v %s", code, keymap[code].position, valueName(int32(3-typ)))
					}
					for _, result := range [2]int{released, pressed} {
						if result != 0 && !sendInput(ctx, inbox, xrecordMessage{position: result}) {
							return ctx.Err()
						}
					}
				}
			}
		}
	}
	return ctx.Err()
}
