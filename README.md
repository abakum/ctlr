# ctlr

**Ctrl Left Ctrl Right** selects the first configured input source with a left
modifier tap and the second with a right modifier tap. Linux and Windows use
`Ctrl`; macOS defaults to `Command`. A tone confirms that the tap was
recognized, not that the layout switch succeeded. A tap does not count if
another modifier is already held or is pressed before the tap key is released.
Caps Lock already held before a tap, or its enabled lock state, does not block
the tap. Pressing Caps Lock while the tap key is held cancels the tap.

To mute or unmute the tone, hold one tap key and press the other. This does
not change the layout. Release both keys before repeating the gesture.
Sound is enabled again each time `ctlr` starts.

## Install

[Step-by-step installation instructions for Windows, macOS, and Linux, including Homebrew](RELEASE.md).

## Build

Use Go 1.21.4 or later. On Linux or macOS, build on the target OS with cgo
enabled: `make linux` or `make darwin`. On Linux, install a C compiler,
`pkg-config`, the X11 protocol headers, and XCB development files first
(`x11proto-dev` and `libxcb1-dev` on Debian/Ubuntu). On macOS, install Xcode
Command Line Tools (`xcode-select --install`). Use `make darwin-app` to build
the ad hoc-signed `dist/darwin/ctlr.app` bundle.
`make windows` cross-builds `ctlr.exe` for amd64 and 386 without cgo. The
Makefile puts executables under `dist/`. With the corresponding build
prerequisites in place, use `go install .` to install for your own OS.

On Linux, `make linux` and `make install` try `/usr/bin/go` first, then
Homebrew Go if the system toolchain is missing or fails. If neither is
installed, they use `go` from `PATH`. These automatic attempts use the
system C compiler, linker, and XCB, even with Homebrew Go. On ALT Linux,
install `gcc`, `pkg-config`, `xorg-proto-devel`, and `libxcb-devel` for cgo.
Set `GO=/path/to/go` on either target to use only that Go in your shell's
build environment. `make install` builds before stopping and restarting `ctlr`.

On ALT Linux p10, `make p10` runs `make install` natively, without Docker.
On other hosts, run `make ip10` to prepare the Docker build image, then
`make p10` to build `dist/p10/ctlr` for ALT Linux p10 (x86-64). This is a local
build, not a GitHub Actions release target. The executable requires glibc 2.32
and the `libxcb` runtime package.

The optional `CTLR_TEST_XRECORD=1 go test -run TestXRecordLive .`
check requires `xdotool`, `xmodmap`, and a disposable X11 display with RECORD
enabled. It injects input and changes the keymap; do not run it on your desktop.
Set `CTLR_TEST_XVFB` to an `Xvfb` executable to enable `TestXRecordDisplayLoss`,
which starts and stops its own disposable display.

## Run

Use `ctlr start` to run in the background, `ctlr stop` to stop it, and
`ctlr console` to diagnose input or layout-switching problems in the foreground.
On Linux and macOS, startup output shows the layout name or ID for each tap
key when it can be read from the current session.
Use `ctlr install` to set up autostart and start the program, and `ctlr uninstall`
to remove autostart and stop it. On Windows the executable is `ctlr.exe`.
On Linux and macOS, run `ctlr uninstall` in your graphical session without
`sudo`. It also removes the run log if autostart cleanup and stopping succeed.
Homebrew calls the same cleanup before removing the cask files.

`ctlr` records its most recent invocation in a log file:
`~/.local/state/ctlr/ctlr.log` (`$XDG_STATE_HOME/ctlr/ctlr.log`) on Linux,
`~/Library/Logs/ctlr.log` on macOS, and `%LocalAppData%\ctlr\ctlr.log` on
Windows. Except for `uninstall` on Linux and macOS, user commands show the
previous log, then replace it with the current timestamp, arguments, executable
path, ctlr and Go versions, OS version, and architecture. On Linux the OS
version includes the distribution and kernel; on macOS it includes the OS build.
Errors follow the header; an internal background process inherits the log without
replacing it. If the file is unavailable, the switcher still starts. Routine
switching and key tracing are only shown by `ctlr console`. In the background,
repeated XRecord and layout-switching errors are logged once per category;
other startup errors are always reported.

### Linux

Set the order in your desktop's keyboard settings. On GNOME, `ctlr` uses its
bundled extension to select a source by index and keep the panel indicator in
sync. `ctlr install` automatically installs and enables it for GNOME Shell
43, 45, or 48 from a local ZIP; no download is needed.
Run it as your desktop user in the active GNOME session. A single
run is enough: if the extension is loaded, ctlr checks and sets up available
layout shortcuts immediately. Otherwise it enables the extension for the next
login and checks the shortcuts at autostart. It offers to restart the graphical
session only after autostart is configured, and never restarts it without
consent. To replace an older bundle, run `ctlr uninstall` and then
`ctlr install`. Other extensions are not modified. When the bundled API is not
available, GNOME on X11 can temporarily
apply configured XKB sources with `setxkbmap`; the indicator may not update.
Each tap checks for the extension again. There is no fallback on Wayland,
for IBus input sources, or when a working extension rejects the selection.

Outside GNOME, the switcher tries KDE D-Bus, IBus, and `setxkbmap`, in that order.
Standalone IBus reads the order configured in IBus Preferences through
`gsettings`. The X11 fallback saves the server's configured layout and variant
order in memory before replacing the keymap. If it left a single-layout map,
reapply your full X11 configuration before restarting `ctlr` so it can recover
the original order. This fallback is not used in Wayland sessions. There is no
default language pair. The optional `paplay` or `aplay` provides the tone.
Physical keyboard input requires access to the appropriate evdev devices as
the desktop user. The current evdev library opens devices for reading and
writing. On Wayland, run `ctlr console` to see which devices cannot be opened
and whether keyboard or pointer capture is unavailable. Prefer device-specific
permissions over granting access to the entire `input` group. On X11, `ctlr`
prefers XRecord, which also sees input from compatible remote sessions, and
falls back to evdev if XRecord is unavailable. XRecord is not used on Wayland.

Autostart uses `~/.config/autostart/ctlr.desktop` at graphical sign-in, not at
system boot before sign-in. It runs the switcher directly so the desktop session
can track it. To update an existing installation, replace the executable and
rerun `ctlr install` as your desktop user. Sign out and back in to verify
autostart without launching `ctlr` manually; `install` also starts a background
instance in the current session. Disable any duplicate KDE autostart entry or
custom service so only the intended desktop entry starts `ctlr`.

On a local X11 session, a standalone left or right Ctrl tap in a focused
Remmina connection window also attempts to send `Ctrl+1` or `Ctrl+2`.
Window detection cannot identify the active protocol in a tabbed window.
`ctlr` injects X11 key events via XTest; Remmina handles forwarding them over
RDP. Local layout switching still runs if forwarding is skipped or fails.
Forwarding is skipped on local Wayland and on TCP or SSH-forwarded X displays.

Detection requires `_NET_WM_PID` to name a local `remmina` process
and a matching, complete two-string `WM_CLASS`. Remmina accepts `remmina` or
`org.remmina.Remmina` in each string (all name comparisons are case-insensitive).
Detection requires a normal, non-transient window
consistent with keyboard focus. Remmina's existing decoration check excludes
its profile manager. Focus, process/window identity, and held modifiers or
digit keys are rechecked before injection and between Ctrl and digit presses.

The remote GNOME session needs the `Ctrl+1` and `Ctrl+2` shortcuts and the
enabled `ctlr` Shell extension; it does not need a running `ctlr` process for
these shortcuts. KDE and GNOME can also have those chords registered globally
on the local X11 session, including through `ctlr install`.

Configure Remmina on the **local client**, not the remote desktop. The following
labels are from Remmina 1.4.29's English UI:

1. If **Host key** is Right Ctrl (the default), open the main window's menu,
   select **Preferences → Keyboard**, and click the current binding beside
   **Host key**. In **Choose a new key**, press a different key, for example
   `F11`, then close Preferences. This is needed to forward `Right Ctrl+2`;
   keyboard grabbing alone does not prevent Remmina from consuming its Host key.
2. Connect to the remote desktop and focus the remote view. Manually press
   `Left Ctrl+1` and `Right Ctrl+2`. If they change the local layout instead of
   the remote layout, enable keyboard grabbing: click the keyboard button on
   the **connection window's toolbar**, with tooltip **Grab all keyboard
   events**. In fullscreen, reveal the connection toolbar at the top edge.
   This toggle is also available through **Host key + Grab keyboard**, as
   configured in **Preferences → Keyboard**. After changing only Host key to
   `F11`, the default grab shortcut is `F11+Right Ctrl`.
3. Repeat the manual chord test, then test standalone left and right Ctrl taps.
   Enable grabbing whenever local desktop shortcuts intercept the chords;
   leave it off if both chords already reach the remote desktop. Use the same
   toolbar button or grab shortcut to release the keyboard when local desktop
   shortcuts are needed again. If neither chord works even with grabbing,
   check the remote shortcuts and Shell extension rather than the tap detector.

The **Appearance** preference for the **“Grab all keyboard events” status
colour** only changes the indicator colour; it does not enable grabbing.

### macOS

The instructions below use `ctlr` as the command name. If you installed
`ctlr.app`, use its executable instead (for example,
`/Applications/ctlr.app/Contents/MacOS/ctlr`). Grant privacy permissions to the
app rather than the standalone executable. See
[macOS installation](RELEASE.md#macos-installation).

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
and selects sources with the public `TISSelectInputSource` API.
It uses HIToolbox preferences and layout metadata to match the configured
order, not the order of recently used sources. Each tap switches only if its
configured position matches an enabled keyboard source; extra sources found
only by TIS do not change those positions. Use `ctlr console` for diagnostics.

At graphical sign-in, the LaunchAgent at
`~/Library/LaunchAgents/github.abakum.ctlr.plist` runs the switcher directly.
To update an existing installation, replace the executable and rerun
`ctlr install`. Sign out and back in without starting `ctlr` manually, then test
both bindings. A working `ctlr console` does not verify that the LaunchAgent
instance has permission to capture input. Use
`launchctl print "gui/$(id -u)/github.abakum.ctlr"` and `~/Library/Logs/ctlr.log`
to diagnose startup. `ctlr uninstall` unloads its agent and removes the plist.
It also removes a saved binding file if both keys match the built-in defaults
(left and right Command), but keeps custom bindings and system input sources.
When migrating from EnRu, unload its old agent separately with
`launchctl bootout "gui/$(id -u)/github.abakum.EnRu"`.

### Windows

Left/right `Ctrl` selects the first/second input method in the Windows profile.
The switcher uses direct keyboard shortcuts and sends one `Win+Space` as a
fallback only when it verifies exactly two methods and the other is active.
The taskbar fallback is experimental. Restart after changing input order or
shortcuts. The `highestAvailable` manifest lets Windows request elevation on
manual launches by administrators, so `stop` and `console` can stop an existing
elevated instance. It does not elevate standard users.

Other applications can register global hotkeys that intercept layout shortcuts
without changing their Windows assignments. For example, Electerm uses
`Ctrl+2` by default to show or hide its window. If `Ctrl+2` is assigned to the
second input method, Electerm can interfere with both pressing it directly and
tapping right `Ctrl` when `ctlr` sends that shortcut. Clear or change the
`Hotkey` setting in Electerm, or assign a different layout shortcut in Windows.
`ctlr` does not reserve layout shortcuts through `RegisterHotKey`.

On Windows 10 before version 1809 (build 17763), `ctlr` tries to register
`Win+Shift+S` at startup to open the classic Snipping Tool. It skips registration
if `%windir%\System32\SnippingTool.exe` is missing or the `DisabledHotkeys`
value under `HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`
contains `S` (case-insensitive). If the shortcut is already taken, layout
switching continues and `ctlr.exe console` reports the registration failure.
On version 1809 and later, `ctlr` leaves the Windows shortcut alone.

`ctlr install` adds missing direct shortcuts only when the slot and combination
are free in both the active and saved tables. An existing assignment reserves
its combination even if its target layout is not loaded. `ctlr` does not remove
existing assignments. It also creates or updates the `ctlr-<SID>` task in Task Scheduler.
After verifying the account and layout pair, `install` tries to start the
switcher even if shortcut setup or task registration fails. It returns an
error for failed steps; see the run log for the outcome of each step.
Interactive `install` opens Advanced Key Settings on shortcut setup errors.
The task starts `ctlr` at sign-in in the current user's interactive session.
The switcher runs in the task's own process, so ending the task stops it.
Manual `ctlr start` still launches a background process.
An elevated `install` tries `HighestAvailable` and retries with `LeastPrivilege`
if Task Scheduler rejects registration because of permissions. An unelevated
`install` requests `LeastPrivilege` directly. Windows may block simulated
keystrokes sent from a non-elevated switcher to elevated applications.
Run `ctlr.exe install` under the same account that will use `ctlr`, not as a
different administrator. If your administrator account's terminal refuses to
start the executable, open an elevated terminal under the same account and retry.

If an older version created `ctlr.lnk`, remove it manually from `shell:startup`.
`ctlr uninstall` stops `ctlr`, removes the scheduled task, and opens Advanced
Key Settings without clearing bindings. Neither command changes Startup shortcuts.

## Release

In GitHub, open **Actions > Build and Release > Run workflow**. The release
checkbox and all five platform checkboxes are selected by default: Linux
x86-64, Windows x86-64 and x86, and macOS Intel and Apple Silicon. For a
release, select at least one OS: either Windows checkbox selects both Windows
architectures, and either macOS checkbox selects both macOS architectures.
To build only the checked architectures without publishing, clear the release
checkbox and leave at least one platform selected.

To prepare and publish a release:

1. From a clean worktree on a branch, run `make bump`. It increments the patch
   component of `VERSION` (for example, `0.7.6` to `0.7.7`), regenerates
   the Windows resources, commits just those three files, and creates and
   pushes only the new tag to `origin`. To set a specific version, use
   `make bump VERSION=0.8.0`. The command does not push the branch. If the push
   fails, retry it with `git push origin refs/tags/v0.7.7-lw`, substituting your tag.
2. In **Build and Release**, select that tag as the ref, enable release, and
   select the desired OSes. A full release contains seven archives (five with
   standalone executables and two with macOS app bundles). Every release
   includes `SHA256SUMS` for the uploaded archives. A partial release does not
   become GitHub's Latest release. The workflow does not overwrite an existing
   release. To select the tag from the CLI, use
   `gh workflow run build.yml --ref v0.7.7-lw -f release=true`.
3. To update the Homebrew and Scoop packages after publication, run
   [Update via GitHub API](https://github.com/abakum/homebrew-tap/actions/workflows/latest.yml)
   in `homebrew-tap`. It is not triggered by publishing a `ctlr` release.

If a tagged build failed and no GitHub Release exists for that tag, push the
fix to a branch without changing `VERSION`. Run **Build and Release** on that
branch with all platforms, `release`, and `recover_tag` enabled. For example:

```sh
gh workflow run build.yml --ref main -f release=true -f recover_tag=true
```

After all seven archives are built and checked, the workflow moves the existing
tag to the fixed commit before publishing. It refuses to move a tag with an
existing release (including a draft) or one that changed during the build. If
publishing fails after the move, retry the normal release on the updated tag.

For a manual release, edit `VERSION`, run `make resources`, review and
commit the three files, then run `make release` to create the local tag without
pushing it. These commands require Go, GNU Make, and a POSIX shell.

Windows executables are not Authenticode-signed. The macOS app bundles are ad
hoc-signed; neither macOS distribution is Developer ID-signed or notarized.
SmartScreen or Gatekeeper may warn or block them. The builds do not test
keyboard capture in a live desktop session.

Linux and macOS are based on `cmd/EnRu`, and Windows on `cmd/c1c2`, from
[EnRu at 8fe887a](https://github.com/abakum/EnRu/tree/8fe887abb2f4c6cab1c01c20aae02ee79d4e2eea).
