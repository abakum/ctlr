//go:build darwin

package main

/*
#cgo LDFLAGS: -framework Carbon -framework CoreFoundation
#include <Carbon/Carbon.h>
#include <dlfcn.h>
#include <stdbool.h>
#include <stdlib.h>

typedef OSStatus (*ctlr_set_input_source_fn)(TISInputSourceRef);

// ctlr_resolve_setter looks up the private TISetCurrentKeyboardLayoutInputSource symbol.
// Linking Carbon (HIToolbox) makes the symbol available in the process through
// dlsym(RTLD_DEFAULT, ...). If that fails, try loading HIToolbox explicitly.
static ctlr_set_input_source_fn ctlr_resolve_setter(void) {
    ctlr_set_input_source_fn fn = (ctlr_set_input_source_fn)dlsym(RTLD_DEFAULT, "TISetCurrentKeyboardLayoutInputSource");
    if (!fn) {
        void *h = dlopen("/System/Library/Frameworks/Carbon.framework/Frameworks/HIToolbox.framework/HIToolbox", RTLD_LAZY);
        if (h) {
            fn = (ctlr_set_input_source_fn)dlsym(h, "TISetCurrentKeyboardLayoutInputSource");
        }
    }
    return fn;
}

enum {
    CTLR_SELECT_OK,
    CTLR_ORDER_UNAVAILABLE,
    CTLR_SOURCE_MISSING,
    CTLR_SOURCE_UNRESOLVED,
    CTLR_SETTER_UNAVAILABLE,
    CTLR_SETTER_FAILED,
};

static Boolean ctlr_equal(CFTypeRef a, CFTypeRef b) {
    return a && b && CFEqual(a, b);
}

static Boolean ctlr_keyboard_source(TISInputSourceRef src) {
    return ctlr_equal(TISGetInputSourceProperty(src, kTISPropertyInputSourceCategory),
                      kTISCategoryKeyboardInputSource);
}

static Boolean ctlr_selectable(TISInputSourceRef src) {
    return TISGetInputSourceProperty(src, kTISPropertyInputSourceIsSelectCapable) == kCFBooleanTrue;
}

// HIToolbox stores layout numbers and unlocalized names, not display names.
static CFStringRef ctlr_layout_key(const char *symbol) {
    const CFStringRef *key = dlsym(RTLD_DEFAULT, symbol);
    return key ? *key : NULL;
}

static Boolean ctlr_matches(TISInputSourceRef src, CFDictionaryRef entry,
                            CFStringRef kind, CFStringRef layoutNumber, CFStringRef layoutName) {
    CFTypeRef type = TISGetInputSourceProperty(src, kTISPropertyInputSourceType);
    CFTypeRef id = CFDictionaryGetValue(entry, CFSTR("Input Source ID"));
    if (!id) {
        id = CFDictionaryGetValue(entry, CFSTR("InputSourceID"));
    }
    if (id) {
        return ctlr_equal(id, TISGetInputSourceProperty(src, kTISPropertyInputSourceID));
    }

    if (ctlr_equal(kind, CFSTR("Keyboard Layout"))) {
        return ctlr_equal(type, kTISTypeKeyboardLayout) && layoutNumber && layoutName &&
            ctlr_equal(CFDictionaryGetValue(entry, CFSTR("KeyboardLayout ID")),
                       TISGetInputSourceProperty(src, layoutNumber)) &&
            ctlr_equal(CFDictionaryGetValue(entry, CFSTR("KeyboardLayout Name")),
                       TISGetInputSourceProperty(src, layoutName));
    }

    if (!ctlr_equal(CFDictionaryGetValue(entry, CFSTR("Bundle ID")),
                    TISGetInputSourceProperty(src, kTISPropertyBundleID))) {
        return false;
    }
    if (ctlr_equal(kind, CFSTR("Input Mode"))) {
        // A mode ID can be shared by different input method bundles.
        return ctlr_equal(type, kTISTypeKeyboardInputMode) &&
            ctlr_equal(CFDictionaryGetValue(entry, CFSTR("Input Mode")),
                       TISGetInputSourceProperty(src, kTISPropertyInputModeID));
    }
    return ctlr_equal(kind, CFSTR("Keyboard Input Method")) &&
        (ctlr_equal(type, kTISTypeKeyboardInputMethodWithoutModes) ||
         ctlr_equal(type, kTISTypeKeyboardInputMethodModeEnabled));
}

static int ctlr_copy_input_source(CFIndex index, TISInputSourceRef *source) {
    CFStringRef domain = CFSTR("com.apple.HIToolbox");
    if (!CFPreferencesAppSynchronize(domain)) {
        return CTLR_ORDER_UNAVAILABLE;
    }
    // Only the configured array supplies positions, never the TIS enumeration or MRU.
    CFPropertyListRef configured = CFPreferencesCopyAppValue(CFSTR("AppleEnabledInputSources"), domain);
    if (!configured || CFGetTypeID(configured) != CFArrayGetTypeID()) {
        if (configured) {
            CFRelease(configured);
        }
        return CTLR_ORDER_UNAVAILABLE;
    }
    CFArrayRef list = TISCreateInputSourceList(NULL, false);
    if (!list) {
        CFRelease(configured);
        return CTLR_ORDER_UNAVAILABLE;
    }

    CFStringRef layoutNumber = ctlr_layout_key("kTISPropertyKeyLayoutNumber");
    CFStringRef layoutName = ctlr_layout_key("kTISPropertyKeyLayoutName");
    CFMutableSetRef matched = CFSetCreateMutable(kCFAllocatorDefault, 0, &kCFTypeSetCallBacks);
    if (!matched) {
        CFRelease(list);
        CFRelease(configured);
        return CTLR_ORDER_UNAVAILABLE;
    }
    CFIndex position = 0;
    TISInputSourceRef target = NULL;
    Boolean duplicate = false;
    for (CFIndex row = 0; row < CFArrayGetCount(configured); row++) {
        CFDictionaryRef entry = CFArrayGetValueAtIndex(configured, row);
        if (CFGetTypeID(entry) != CFDictionaryGetTypeID()) {
            position++;
            continue;
        }
        CFStringRef kind = CFDictionaryGetValue(entry, CFSTR("InputSourceKind"));
        if (ctlr_equal(kind, CFSTR("Non Keyboard Input Method"))) {
            continue;
        }

        TISInputSourceRef match = NULL;
        Boolean ambiguous = false;
        for (CFIndex i = 0; i < CFArrayGetCount(list); i++) {
            TISInputSourceRef src = (TISInputSourceRef)CFArrayGetValueAtIndex(list, i);
            if (!ctlr_keyboard_source(src) || !ctlr_matches(src, entry, kind, layoutNumber, layoutName)) {
                continue;
            }
            if (match) {
                ambiguous = true;
                break;
            }
            match = src;
        }
        // An IME's parent enables its modes but is not itself a keyboard choice.
        if (!ambiguous && match &&
            ctlr_equal(TISGetInputSourceProperty(match, kTISPropertyInputSourceType),
                       kTISTypeKeyboardInputMethodModeEnabled)) {
            continue;
        }
        if (!ambiguous && match && ctlr_selectable(match)) {
            CFTypeRef id = TISGetInputSourceProperty(match, kTISPropertyInputSourceID);
            if (id && CFSetContainsValue(matched, id)) {
                duplicate = true;
            } else if (id) {
                CFSetAddValue(matched, id);
                if (position == index) {
                    target = match;
                }
            }
        }
        // Failed matches still occupy a position.
        position++;
    }

    // If another enabled keyboard source has no position here, its insertion
    // point is unknown (for example, sources stored separately by macOS).
    Boolean incomplete = duplicate;
    for (CFIndex i = 0; i < CFArrayGetCount(list); i++) {
        TISInputSourceRef src = (TISInputSourceRef)CFArrayGetValueAtIndex(list, i);
        if (ctlr_keyboard_source(src) && ctlr_selectable(src)) {
            CFTypeRef id = TISGetInputSourceProperty(src, kTISPropertyInputSourceID);
            if (!id || !CFSetContainsValue(matched, id)) {
                incomplete = true;
                break;
            }
        }
    }
    int result = CTLR_SELECT_OK;
    if (index < position && !target && !duplicate) {
        result = CTLR_SOURCE_UNRESOLVED;
    } else if (incomplete) {
        result = CTLR_ORDER_UNAVAILABLE;
    } else if (index >= position) {
        result = CTLR_SOURCE_MISSING;
    } else {
        *source = (TISInputSourceRef)CFRetain(target);
    }
    CFRelease(matched);
    CFRelease(list);
    CFRelease(configured);
    return result;
}

static int ctlr_select_input_source(CFIndex index, OSStatus *status) {
    TISInputSourceRef source = NULL;
    int result = ctlr_copy_input_source(index, &source);
    if (result != CTLR_SELECT_OK) {
        return result;
    }
    ctlr_set_input_source_fn setter = ctlr_resolve_setter();
    if (setter) {
        *status = setter(source);
    }
    CFRelease(source);
    if (!setter) {
        return CTLR_SETTER_UNAVAILABLE;
    }
    return *status == 0 ? CTLR_SELECT_OK : CTLR_SETTER_FAILED;
}

static char *ctlr_copy_input_source_label(CFIndex index, int *result) {
    TISInputSourceRef source = NULL;
    *result = ctlr_copy_input_source(index, &source);
    if (*result != CTLR_SELECT_OK) {
        return NULL;
    }
    CFStringRef name = TISGetInputSourceProperty(source, kTISPropertyLocalizedName);
    if (!name || CFStringGetLength(name) == 0) {
        name = TISGetInputSourceProperty(source, kTISPropertyInputSourceID);
    }
    CFIndex size = CFStringGetMaximumSizeForEncoding(CFStringGetLength(name), kCFStringEncodingUTF8) + 1;
    char *label = size > 0 ? malloc(size) : NULL;
    if (label && !CFStringGetCString(name, label, size, kCFStringEncodingUTF8)) {
        free(label);
        label = NULL;
    }
    CFRelease(source);
    return label;
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

func inputSourceLabels(_ bool) ([2]string, string) {
	var labels [2]string
	for i := range labels {
		var result C.int
		label := C.ctlr_copy_input_source_label(C.CFIndex(i), &result)
		if label != nil {
			labels[i] = C.GoString(label)
			C.free(unsafe.Pointer(label))
		} else if result == C.CTLR_SOURCE_MISSING {
			labels[i] = "Not configured"
		}
	}
	return labels, ""
}

// switchLayout selects a zero-based position in the configured keyboard sources.
func switchLayout(group uint) error {
	if group > 1 {
		return fmt.Errorf("unsupported input source index %d", group)
	}

	var status C.OSStatus
	switch C.ctlr_select_input_source(C.CFIndex(group), &status) {
	case C.CTLR_SELECT_OK:
		return nil
	case C.CTLR_ORDER_UNAVAILABLE:
		return fmt.Errorf("could not confirm configured input source order from HIToolbox preferences and enabled TIS sources")
	case C.CTLR_SOURCE_MISSING:
		return fmt.Errorf("no input source configured at position %d", group+1)
	case C.CTLR_SOURCE_UNRESOLVED:
		return fmt.Errorf("could not match configured position %d to a unique enabled keyboard input source", group+1)
	case C.CTLR_SETTER_UNAVAILABLE:
		return fmt.Errorf("TISetCurrentKeyboardLayoutInputSource is unavailable on this version of macOS")
	default:
		return fmt.Errorf("TISetCurrentKeyboardLayoutInputSource failed (OSStatus %d)", status)
	}
}
