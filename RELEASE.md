## Install With Go

Use Go 1.21.4 or later. On Linux and macOS, enable cgo and install the
platform build prerequisites: a C compiler, `pkg-config`, X11 protocol headers,
and XCB development files on Linux, or Xcode Command Line Tools on macOS.

Install the latest version from the module root:

```sh
go install github.com/abakum/ctlr@latest
```

For `v0.7.18-lw` specifically, use the old package path:

```sh
go install github.com/abakum/ctlr/cmd/ctlr@v0.7.18-lw
```

Run `ctlr install` under your desktop account to start the switcher and set up
autostart. If `ctlr` is not on your PATH, run it from `GOBIN` or, if unset,
from the `bin` directory under `GOPATH`. Follow the keyboard and permission
instructions for your platform below, using the Go-installed executable in
place of the archive paths.

## Install Without Go

Go and a compiler are not needed to run a downloaded release. Open
[Releases](https://github.com/abakum/ctlr/releases), choose a release, expand
**Assets**, and download the archive for your computer, not the **Source code**
archives. Windows uses `.zip`; Linux and macOS use `.tar.gz`.

Choose your instructions: [Windows](#windows-installation),
[macOS](#macos-installation), or [Linux](#linux-installation).

### Homebrew Installation

If you already have Homebrew, use the
[Homebrew tap](https://github.com/abakum/homebrew-tap) instead of downloading
an archive. Run these commands from your graphical desktop session without
`sudo`. Choose only one of `ctlr`, `go-ctlr`, or `app-ctlr`. The first two
provide the same command, and all three share settings and autostart on macOS.

#### Prebuilt CLI Cask

Use `ctlr` for the standalone executable on macOS or x86-64 Linux:

```sh
brew install abakum/tap/ctlr
```

To update:

```sh
brew upgrade ctlr
```

Install and upgrade configure autostart and start the switcher. If Homebrew
warns that setup did not complete, address the reported problem and run
`ctlr install`. `brew uninstall ctlr` stops the switcher and removes autostart
before removing the binary. If cleanup fails, resolve the reported error and retry
`brew uninstall ctlr` from your graphical terminal.

On Linux, this cask requires system glibc 2.34 or newer and `libxcb.so.1`.

#### Source Formula

Use `go-ctlr` to build from source on macOS or Linux. Homebrew installs Go as a
build dependency. Set up autostart after installing the formula:

```sh
brew install abakum/tap/go-ctlr && ctlr install
```

To update and refresh autostart, run `brew upgrade go-ctlr && ctlr install`.
To remove the formula, run `ctlr uninstall && brew uninstall go-ctlr` so the
switcher stops and autostart is removed before Homebrew removes the executable.

If Homebrew installed Go only for this build, you can remove it afterward with
`brew uninstall go` if nothing else needs it. Building or upgrading `go-ctlr`
from source will install Go again if needed.

#### Experimental macOS App Cask

```sh
brew install abakum/tap/app-ctlr
```

`app-ctlr` installs `ctlr.app` in `/Applications` by default, manages autostart,
and does not add `ctlr` to `PATH`. Use `brew upgrade app-ctlr` to update or
`brew uninstall app-ctlr` to remove it. Grant Accessibility to `ctlr.app`. If setup
does not complete, use `"/Applications/ctlr.app/Contents/MacOS/ctlr" install`
(adjust the path if you used `--appdir`). See the
[tap's app-ctlr instructions](https://github.com/abakum/homebrew-tap#app-ctlr-macos-experiment)
for switching packages and troubleshooting upgrades. macOS may ask for privacy
permissions again after an update.

Follow the platform-specific keyboard and permission instructions below.
Homebrew does not grant Accessibility on macOS or configure input-device
permissions on Linux. Do not also install a downloaded copy or use `brew services`.
The tap may lag the latest GitHub release.

On macOS and Linux, package hooks use `ctlr install --non-interactive` and
`ctlr uninstall`. The install flag skips key-rebinding prompts and offers to
restart the display manager; uninstall does not prompt. Both commands return
a nonzero status on lifecycle errors and require the desktop account and its
graphical session. They do not grant input access.

For releases after 0.7.16, `ctlr uninstall` removes the run log after
successful desktop cleanup. On macOS it also removes a
saved key pair that matches the built-in defaults and keep custom bindings.
The cask delegates this cleanup to the installed version of `ctlr`; it does
not remove those files itself.

On Linux, if the immediate X11 connection fails after autostart was configured,
the non-interactive installer leaves autostart in place and skips starting a
new process. Retry from a working graphical terminal using the absolute path
shown by Homebrew, for example `/home/linuxbrew/.linuxbrew/bin/ctlr install`.
Wayland sessions do not require an XWayland connection for this check.

For Homebrew CLI installations, use `ctlr` in place of the full executable paths
in the manual instructions. For `app-ctlr`, use the executable inside the app.

Keep the extracted executable in a permanent folder before running `install`:
autostart records its location. Do not run it from inside an archive or leave
it in a temporary extraction folder. `ctlr` is a background utility, not an app
with a settings window. The commands below use its full path, so changing PATH
is not necessary. Run them under your own desktop account.

### Windows Installation

#### Install With Scoop

If you already have [Scoop](https://scoop.sh/), open PowerShell under your
desktop account and run:

```powershell
scoop bucket add abakum https://github.com/abakum/homebrew-tap
scoop install abakum/ctlr
```

Skip `scoop bucket add` if the `abakum` bucket is already configured. Scoop
selects the 64-bit or 32-bit x86 release archive. With the current bucket
manifest, a per-user installation configures autostart and starts the switcher.
For a global installation or a manifest without hooks, run `ctlr install`
manually. If Scoop warns that autostart setup failed, run `ctlr install` under
the same desktop account, from an elevated terminal if needed. Set up and test
your keyboard languages as described in the manual instructions below.

To update and refresh autostart:

```powershell
scoop update ctlr
```

For a per-user installation with hooks, the uninstall hook stops the switcher
and the install hook refreshes autostart. Without hooks, run `ctlr install`
again to refresh the task.

Use `scoop uninstall ctlr` to remove the package. The per-user uninstall hook
stops the switcher and removes its sign-in task. For a global installation or
an installed manifest without hooks, run `ctlr uninstall` first.

For automation, `ctlr install --non-interactive` and
`ctlr uninstall --non-interactive` skip the keyboard settings dialog and the
keypress prompt. They return an error if the sign-in task cannot be configured
or removed. Run them under the desktop account that will use `ctlr`.

#### Install From a ZIP Archive

1. Open **Settings > System > About** and check **System type**. Choose the
   `windows-amd64.zip` asset for 64-bit Windows or `windows-386.zip` for 32-bit
   Windows. These builds target x86 PCs, not native Windows ARM64.
2. Right-click the downloaded ZIP and select **Extract All**. Create a `ctlr`
   folder inside your user folder and put `ctlr.exe` there. For example, the
   resulting path is `C:\Users\YourName\ctlr\ctlr.exe`.
3. Open **Settings > Time & language** and configure your keyboard languages
   and layouts in the desired order. Left Ctrl selects the first input method;
   right Ctrl selects the second.
4. Open **PowerShell** or **Windows Terminal** and run:

```powershell
& "$HOME\ctlr\ctlr.exe" install
```

5. Follow any shortcut setup messages. Installation configures startup at
   sign-in and starts the switcher. In a text editor, press and release left
   Ctrl by itself, then right Ctrl, and check the input-language indicator.
6. Sign out and sign in again, then repeat the test without manually starting
   the program. No permanent console window needs to stay open.

The executable is not signed. If SmartScreen blocks it, verify that the file
came from this project's release before choosing **More info > Run anyway**,
if that option is available. Do not disable antivirus or organizational policy.
If Windows refuses to launch it from an administrator account's normal
terminal, use **Run as administrator** on the terminal under that same account.

For diagnostics, run `& "$HOME\ctlr\ctlr.exe" console`. To stop it, run
`& "$HOME\ctlr\ctlr.exe" stop`. To remove autostart and stop it, run
`& "$HOME\ctlr\ctlr.exe" uninstall`, then delete the folder if no longer needed.

### macOS Installation

Choose either the standalone executable or the experimental app bundle. Use
the `arm64` asset for Apple Silicon (listed as **Chip** in **About This Mac**)
or `amd64` for Intel (listed as **Processor**).

#### Install the Standalone Executable

1. Download `macos-arm64.tar.gz` or `macos-amd64.tar.gz` for your Mac.
2. Double-click the downloaded archive in Finder to extract it. Open
   **Applications > Utilities > Terminal** and create a permanent folder:

```sh
mkdir -p "$HOME/.local/bin"
```

3. In Finder, choose **Go > Go to Folder**, enter `~/.local/bin`, and move the
   extracted `ctlr` file into that folder. Then run in Terminal:

```sh
chmod +x "$HOME/.local/bin/ctlr"
"$HOME/.local/bin/ctlr" install
```

4. The executable is not Developer ID-signed or notarized. If macOS blocks the
   first attempt, verify its source, then open **System Settings > Privacy &
   Security** and use **Open Anyway** if offered. Retry the command. Do not
   disable Gatekeeper. Menu labels may differ on older macOS versions.
5. Follow the prompts to choose left and right Command or Control. In
   **System Settings > Keyboard > Input Sources** (under **Text Input > Edit**
   on newer versions), put your input sources in the desired order.
6. Grant the requested access in **System Settings > Privacy & Security >
   Accessibility**; check **Input Monitoring** as well if the diagnostic asks
   for it. If needed, use the **+** button and **Command+Shift+G** in the file
   chooser to locate `~/.local/bin/ctlr`. Grant access to the actual `ctlr`
   executable, not only Terminal. Restart the switcher after changing access:

```sh
"$HOME/.local/bin/ctlr" stop
"$HOME/.local/bin/ctlr" start
```

7. Test both standalone taps in a text editor. Sign out and sign in again and
   test once more without running the command manually. This also checks
   permissions for the login-started process.

For diagnostics, run `"$HOME/.local/bin/ctlr" console`. To remove autostart and
stop it, run `"$HOME/.local/bin/ctlr" uninstall`, then delete the executable if
no longer needed. Keep the executable in place until after uninstalling.

#### Install the App Bundle

1. Download `macos-arm64-app.tar.gz` or `macos-amd64-app.tar.gz` for your Mac.
   Extract the archive and move `ctlr.app` to `/Applications` or another
   permanent location. Do not keep a second `ctlr` installation active.
2. In **System Settings > Privacy & Security > Accessibility**, add and enable
   `ctlr.app`. Check **Input Monitoring** as well if diagnostics ask for it.
3. From Terminal, run the following command, adjusting the path if needed:

```sh
"/Applications/ctlr.app/Contents/MacOS/ctlr" install
```

4. Follow the binding prompts and configure your input-source order as in the
   standalone instructions. Test both taps, then sign out and sign back in to
   verify autostart.

The bundle is ad hoc-signed, not Developer ID-signed or notarized. If Gatekeeper
blocks it, verify that it came from the project's release, open the app in Finder,
and use **Open Anyway** in **Privacy & Security** if offered before retrying
`install`. Do not disable Gatekeeper.

For diagnostics, run the same executable with `console`. To remove the app,
run it with `uninstall` before deleting `ctlr.app`.

### Linux Installation

1. Open a terminal inside your GNOME, KDE, or other graphical desktop, not via
   SSH or `sudo`. Run `uname -m`: the published `linux-amd64.tar.gz` build is
   for `x86_64`. Other architectures need a separate build.
2. Extract the archive with your file manager. Create a permanent folder:

```sh
mkdir -p "$HOME/.local/bin"
```

3. Show hidden folders in your file manager (usually **Ctrl+H**), open
   `.local/bin` inside your home folder, and move the extracted `ctlr` there.
   In the terminal, run:

```sh
chmod +x "$HOME/.local/bin/ctlr"
"$HOME/.local/bin/ctlr" install
```

4. Follow the installation messages. On supported GNOME versions, installation
   also enables the bundled Shell extension; save your work before accepting
   any suggested session restart. Set your input-source order in the desktop's
   keyboard settings. Left Ctrl selects the first source, right Ctrl the second.
5. Test both standalone Ctrl taps. Sign out and sign in again, then test
   without manually starting the program.

If a library is missing, install the package named in the error through your
distribution's package manager. Current source builds use the XCB runtime;
older releases may also require X11 and Xtst. If the executable reports a
missing `GLIBC_*` version, that release is not compatible with your system;
do not replace the system glibc manually. Use a compatible build instead.

On Wayland, access to keyboard input devices may need additional setup. Run
`"$HOME/.local/bin/ctlr" console` and read its device-access diagnostics. Do not
run the whole switcher as root or give all users access to input devices;
device permissions should be configured for your user and hardware. See the
[Linux details](https://github.com/abakum/ctlr/blob/main/README.md#linux).
A tone also depends on an available audio playback tool.

To stop it, run `"$HOME/.local/bin/ctlr" stop`. To remove autostart and stop it,
run `"$HOME/.local/bin/ctlr" uninstall`, then delete the executable if desired.

### Updating a Downloaded Installation

Run `stop` using the installed executable's full path, replace it with the new
release for the same OS and architecture, and run `install` again from the same
location. For `ctlr.app`, replace the entire bundle, not just the executable
inside it. On macOS, recheck privacy permissions if input capture stops after
an update. The version printed at startup identifies the release; source
changes are not present until a new executable has been built and installed.
