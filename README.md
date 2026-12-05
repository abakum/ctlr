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
and `make p10` to build `dist/p10/ctlr`. This is a local build, not a GitHub
Actions release target. The executable requires glibc 2.32 and the `libX11`
and `libXtst` runtime packages.

## Run

Use `ctlr start` to run in the background, `ctlr stop` to stop it, and
`ctlr console` to diagnose input or layout-switching problems in the foreground.
On Linux and macOS, startup output shows the layout name or ID for each tap
key when it can be read from the current session.
Use `ctlr install` to set up autostart and start the program, and `ctlr uninstall`
to remove autostart and stop it. On Windows the executable is `ctlr.exe`.

`ctlr` records its most recent invocation in a log file:
`~/.local/state/ctlr/ctlr.log` (`$XDG_STATE_HOME/ctlr/ctlr.log`) on Linux,
`~/Library/Logs/ctlr.log` on macOS, and `%LocalAppData%\ctlr\ctlr.log` on
Windows. Every user command, including `console` and a launch without arguments,
shows the previous log, then replaces it with the current timestamp and arguments.
Errors follow the header; an internal background process inherits the log without
replacing it. If the file is unavailable, the switcher still starts. Routine
switching and key tracing are only shown by `ctlr console`. In the background,
repeated XRecord and layout-switching errors are logged once per category;
other startup errors are always reported.

When migrating, stop EnRu or c1c2 and disable its old autostart before
starting `ctlr`. Do not run both switchers at the same time.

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
permissions over granting access to the entire `input` group. XRecord also
accepts events in an X11 session, including
compatible remote sessions; it is not a native Wayland input backend.

Autostart uses `~/.config/autostart/ctlr.desktop` at graphical sign-in, not at
system boot before sign-in. It runs the switcher directly so the desktop session
can track it. To update an existing installation, replace the executable and
rerun `ctlr install` as your desktop user. Sign out and back in to verify
autostart without launching `ctlr` manually; `install` also starts a background
instance in the current session. Disable any duplicate KDE autostart entry or
custom service so only the intended desktop entry starts `ctlr`.

**TODO: Linux as an RDP client.** Detect when the focused window belongs to an
RDP client such as Remmina or FreeRDP. In that case, forward standalone left
and right Ctrl taps as `Ctrl+1` and `Ctrl+2` to select the remote layout instead
of switching the local layout. Keep local switching unchanged outside RDP
client windows.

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

At graphical sign-in, the LaunchAgent at
`~/Library/LaunchAgents/github.abakum.ctlr.plist` runs the switcher directly.
To update an existing installation, replace the executable and rerun
`ctlr install`. Sign out and back in without starting `ctlr` manually, then test
both bindings. A working `ctlr console` does not verify that the LaunchAgent
instance has permission to capture input. Use
`launchctl print "gui/$(id -u)/github.abakum.ctlr"` and `~/Library/Logs/ctlr.log`
to diagnose startup. `ctlr uninstall` unloads its agent and removes the plist.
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

`ctlr install` adds missing direct shortcuts without replacing existing
assignments. It also creates or updates the `ctlr-<SID>` task in Task Scheduler.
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
x86-64, Windows x86-64 and x86, and macOS Intel and Apple Silicon. To save
artifacts without publishing, clear the release checkbox and leave at least
one platform selected. Publishing requires all five platforms.

To prepare and publish a release:

1. From a clean worktree on a branch, run `make bump`. It increments the patch
   component of `cmd/ctlr/VERSION` (for example, `0.7.6` to `0.7.7`), regenerates
   the Windows resources, commits just those three files, and creates and
   pushes only the new tag to `origin`. To set a specific version, use
   `make bump VERSION=0.8.0`. The command does not push the branch. If the push
   fails, retry it with `git push origin refs/tags/v0.7.7-lw`, substituting your tag.
2. In **Build and Release**, select that tag as the ref and leave release and
   all five platforms checked. After all builds and checks pass, the workflow
   publishes the five archives and `SHA256SUMS`. It does not overwrite an existing release. To
   select the tag explicitly from the CLI, use
   `gh workflow run build.yml --ref v0.7.7-lw -f release=true`.

If a tagged build failed and no GitHub Release exists for that tag, push the
fix to a branch without changing `VERSION`. Run **Build and Release** on that
branch with all platforms, `release`, and `recover_tag` enabled. For example:

```sh
gh workflow run build.yml --ref main -f release=true -f recover_tag=true
```

After all five archives are built and checked, the workflow moves the existing
tag to the fixed commit before publishing. It refuses to move a tag with an
existing release (including a draft) or one that changed during the build. If
publishing fails after the move, retry the normal release on the updated tag.

For a manual release, edit `cmd/ctlr/VERSION`, run `make resources`, review and
commit the three files, then run `make release` to create the local tag without
pushing it. These commands require Go, GNU Make, and a POSIX shell.

Windows executables are not Authenticode-signed and macOS executables are not
Developer ID-signed or notarized. SmartScreen or Gatekeeper may warn or block
them. The builds do not test keyboard capture in a live desktop session.

Linux and macOS are based on `cmd/EnRu`, and Windows on `cmd/c1c2`, from
[EnRu at 8fe887a](https://github.com/abakum/EnRu/tree/8fe887abb2f4c6cab1c01c20aae02ee79d4e2eea).
