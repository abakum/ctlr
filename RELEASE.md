## Install With Go

Use Go 1.21.4 or later. On Linux and macOS, enable cgo and install the
platform build prerequisites: a C compiler, `pkg-config`, X11 protocol headers,
and XCB development files on Linux, or Xcode Command Line Tools on macOS.

Once a release newer than `v0.7.18-lw` is tagged with the executable at the
module root, install the latest version with:

```sh
go install github.com/abakum/ctlr@latest
```

Until then, or to install `v0.7.18-lw` specifically, use the old path with an
explicit tag:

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
an archive. Run Homebrew and `ctlr` from a terminal in your graphical desktop
session, without `sudo`. To install the prebuilt executable on macOS or x86-64
Linux, run:

```sh
brew install abakum/tap/ctlr
```

If Homebrew reports `Installing Cask ctlr`, it attempts to configure autostart
and start the switcher. If it warns that setup failed, run `ctlr install` from
your graphical terminal after addressing the reported problem. If the tap
still installs `ctlr` as a formula, run `ctlr install` yourself.

Alternatively, build from source on macOS or Linux using `go-ctlr`. Homebrew
installs Go as a build dependency, so you do not need to install it separately.

```sh
brew install abakum/tap/go-ctlr
ctlr install
```

If Homebrew installed Go only for this build, you can remove it afterward with
`brew uninstall go` if nothing else needs it. Building or upgrading `go-ctlr`
from source will install Go again if needed.

Install only one package: both provide the `ctlr` executable.

Follow the platform-specific keyboard and permission instructions below.
Homebrew does not grant Accessibility on macOS or configure input-device
permissions on Linux. Do not also copy an archive version into another folder
or use `brew services`. The tap may lag the latest GitHub release. The prebuilt
Linux executable requires x86-64, system glibc 2.34 or newer, and `libxcb.so.1`.

For the cask, update or remove it using the following commands. An upgrade
refreshes autostart; uninstall removes autostart and stops the switcher before
removing the executable. If cleanup fails, resolve the reported error and
retry `brew uninstall ctlr` from your graphical terminal.

```sh
brew upgrade ctlr
brew uninstall ctlr
```

For a formula installation, update and refresh autostart manually:

```sh
ctlr stop
brew upgrade abakum/tap/ctlr
ctlr install
```

To remove it, remove autostart before removing the executable:

```sh
ctlr uninstall
brew uninstall ctlr
```

If you installed `go-ctlr`, use `brew upgrade abakum/tap/go-ctlr` and
`brew uninstall go-ctlr` in place of the corresponding `brew` commands above.

On macOS and Linux, releases that support `ctlr install --non-interactive`
and `ctlr uninstall --non-interactive` can use those forms for package hooks.
They do not prompt for key rebinding or offer to restart the display manager,
and they return a nonzero status on lifecycle errors. They still require the
desktop account and its graphical session; they do not grant input access.

For releases after 0.7.16, `ctlr uninstall` and its non-interactive form remove
the run log after successful desktop cleanup. On macOS they also remove a
saved key pair that matches the built-in defaults and keep custom bindings.
The cask delegates this cleanup to the installed version of `ctlr`; it does
not remove those files itself.

On Linux, if the immediate X11 connection fails after autostart was configured,
the non-interactive installer leaves autostart in place and skips starting a
new process. Retry from a working graphical terminal using the absolute path
shown by Homebrew, for example `/home/linuxbrew/.linuxbrew/bin/ctlr install`.
Wayland sessions do not require an XWayland connection for this check.

For Homebrew installations, use `ctlr` in place of the full executable paths
in the manual instructions.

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

1. Open **Apple menu > About This Mac**. If it lists an Apple **Chip** (M1, M2,
   or later), choose the `macos-arm64.tar.gz` asset. If it lists an Intel
   **Processor**, choose `macos-amd64.tar.gz`.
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
location. On macOS, recheck privacy permissions if input capture stops after an
update. The version printed at startup identifies the release; source changes
are not present until a new executable has been built and installed.
