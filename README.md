# ctlr

**Ctrl Left Ctrl Right** selects the first configured input source with a left
modifier tap and the second with a right modifier tap. Linux and Windows use
`Ctrl`; macOS defaults to `Command`. A tone confirms that the tap was
recognized, not that the layout switch succeeded.

## Build

Use Go 1.21.4 or later. On Linux or macOS, build on the target OS with cgo
enabled: `make linux` or `make darwin`. On Linux, install a C compiler and the
X11 and Xtst development libraries first (`libx11-dev` and `libxtst-dev` on
Debian/Ubuntu). On macOS, install Xcode Command Line Tools (`xcode-select --install`).
`make windows` cross-builds `ctlr.exe` for amd64 and 386 without cgo. The
Makefile puts executables under `dist/`. With the corresponding build
prerequisites in place, use `go install ./cmd/ctlr` to install for your own OS.

For ALT Linux p10 (x86-64), run `make ip10` to prepare the Docker build image
and `make p10` to build `dist/p10/ctlr`. The executable requires
glibc 2.32 and the `libX11` and `libXtst` runtime packages.

## Run

Use `ctlr start` to run in the background, `ctlr stop` to stop it, and
`ctlr console` to diagnose input or layout-switching problems in the foreground.
On Linux and macOS, startup output shows the layout name or ID for each tap
key when it can be read from the current session.
Use `ctlr install` to set up autostart and start the program, and `ctlr uninstall`
to remove autostart and stop it. On Windows the executable is `ctlr.exe`.

When migrating, stop EnRu or c1c2 and disable its old autostart before
starting `ctlr`. Do not run both switchers at the same time.

### Linux

Set the order in your desktop's keyboard settings. The switcher tries KDE
D-Bus, GNOME Shell Eval (where permitted), IBus, and `setxkbmap`, in that order.
Standalone IBus reads the order configured in IBus Preferences through
`gsettings`. The X11 fallback saves the server's configured layout and variant
order in memory before replacing the keymap. If it left a single-layout map,
reapply your full X11 configuration before restarting `ctlr` so it can recover
the original order. This fallback is not used in Wayland sessions. There is no
default language pair. The optional `paplay` or `aplay` provides the tone.
Physical keyboard input requires read access to the appropriate evdev devices
as the desktop user. XRecord also accepts events in an X11 session, including
compatible remote sessions; it is not a native Wayland input backend.
Autostart uses `~/.config/autostart/ctlr.desktop`.

### macOS

Configure your input sources in System Settings > Keyboard > Input Sources.
By default, tap left `Command` for the first source and right `Command` for
the second. Run `ctlr install` in a terminal to keep these bindings or choose
`Command` or `Control` separately for each side. Noninteractive installs use
the saved bindings or defaults without prompting. `ctlr console` shows the
current bindings but does not change them.

Keyboard shortcuts (such as `Command+C`), other modifier keys, mouse button
events, and scrolling cancel a pending tap without blocking the original input.
Grant Accessibility permission in System Settings > Privacy & Security >
Accessibility, then restart `ctlr`. The switcher uses a listen-only event tap
and a private TIS function that may change in future macOS releases.
It takes the order from the system's enabled input source preferences, not
from recently used sources. If that order cannot be matched to the enabled
keyboard sources, it skips the switch; use `ctlr console` for diagnostics.

Autostart uses `~/Library/LaunchAgents/github.abakum.ctlr.plist`. If a launch
agent is still loaded when removing it, unload it with
`launchctl bootout "gui/$(id -u)/github.abakum.ctlr"`. When migrating from
EnRu, use its old label, `github.abakum.EnRu`, instead.

### Windows

Left/right `Ctrl` selects the first/second input method in the Windows profile.
The switcher uses direct keyboard shortcuts and sends one `Win+Space` as a
fallback only when it verifies exactly two methods and the other is active.
The taskbar fallback is experimental. Restart after changing input order or
shortcuts. The executable keeps c1c2's `highest available` execution level.

`install` adds missing direct shortcuts without replacing existing assignments
and creates `ctlr.lnk` in the current user's Startup folder. `uninstall` removes
the Startup shortcut and opens Advanced Key Settings without clearing bindings.

## Release

1. Edit `cmd/ctlr/VERSION` (format `X.Y.Z`).
2. Run `make resources` to regenerate the two Windows `.syso` files. This uses
   the same version as the CLI and requires Go, GNU Make, and a POSIX shell.
3. Review and commit `VERSION` and both generated files.
4. Run `make release` in the clean worktree. It rechecks the resources and sets
   the local `vX.Y.Z-lw` tag on `HEAD`. It never moves an existing tag or pushes
   it; publishing the tag is a separate action.

Linux and macOS are based on `cmd/EnRu`, and Windows on `cmd/c1c2`, from
[EnRu at 8fe887a](https://github.com/abakum/EnRu/tree/8fe887abb2f4c6cab1c01c20aae02ee79d4e2eea).
