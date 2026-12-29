# WebView window preview

The [experimental pre-release](https://github.com/massigent/rigo/releases/tag/webview-preview-1.3.2)
offers a separate native-window build for Linux x86_64, Windows x64 and macOS
(Apple Silicon and Intel). It does not replace stable Rigo: the preview opens
the existing server and editor in the system WebView instead of a browser.

Linux uses the GTK 3 / WebKitGTK 4.1 window (built with cgo); Windows uses
WebView2 and macOS uses WKWebView through a pure-Go backend
(`github.com/crgimenes/glaze`, CGO disabled). The prototype uses the native
window by default; `-app=false` selects the existing default-browser path and
`-no-browser` starts only the server. Failure to initialize the native window
is reported, with no browser fallback.

## Isolated testing

For isolated testing, use a disposable HOME and a **copy** of a Markdown file,
not your working document. This also isolates the instance lock and recents
from a running ordinary Rigo. Preserve the desktop session's display and D-Bus
settings as appropriate for your environment:

```sh
scratch=$(mktemp -d)
mkdir "$scratch/home"
cp /path/to/example.md "$scratch/test.md"
HOME="$scratch/home" XDG_CONFIG_HOME="$scratch/home/.config" \
  XDG_CACHE_HOME="$scratch/home/.cache" XDG_DATA_HOME="$scratch/home/.local/share" \
  ./rigo-webview "$scratch/test.md"
# After all prototype processes have exited:
rm -rf "$scratch"
```

On Windows and macOS the preview binary is named `rigo-webview-preview` and its
state directory is `.rigo-webview-preview` (under the user's home), separate
from stable Rigo. The Windows WebView2 profile is kept under
`%APPDATA%\rigo-webview-preview.exe`; the macOS preview uses an ephemeral
WebKit data store, so its WebKit preferences and cache are not kept between
launches. The preview can coexist with stable Rigo.

Check the editor loads and can edit/save the copy, then close a clean window
and check process and lock cleanup. With unsaved changes, test the close
button and Alt+F4/Cmd+W, confirm the beforeunload warning can be cancelled, and
verify that accepting it closes. Check Ctrl+C/server failure closes the
window, and that starting without a display reports failure without leaving a
listener/lock or opening a browser. Check `-no-browser` and `-app=false`
separately. Test a second launch using the same disposable HOME while the
window is open, and verify external links/new windows cannot replace the
editor. Run the normal Go and frontend suites as well. Desktop session, display
backend, WebView version and (on Windows) the WebView2 Runtime can affect these
checks; they must be validated on the target machine.

PDF downloads, clipboard integration, preference migration and other browser
integration differences are intentionally outside this prototype. The native
view uses the operating system's WebView storage, not the Chromium profile.
Navigation and new-window behavior are platform-specific and must be checked
on the target machine: the Linux window restricts navigation to the editor
root and refuses new windows; the Windows/macOS preview blocks `window.open`
from page scripts. The prototype has not been audited as a replacement for the
normal app.

## Linux builds

To build the Linux prototype binary, install Go, a C compiler, `pkg-config`,
GTK 3 and WebKitGTK 4.1 development files, then run:

```sh
make build-webview
```

The result is `dist/rigo-webview`; ordinary `make build`, cross-builds and
packages are unchanged.

### Fedora x86_64 RPM preview

`make rpm-webview-preview` builds a fresh CGO WebView executable and packages
`dist/preview/rigo-webview-preview-1.3.2-0.1.preview.x86_64.rpm` (or under
`$(DIST_DIR)/preview`). It requires Linux x86_64, Go, a C compiler,
`pkg-config`, GTK 3 and WebKitGTK 4.1 development files, and `rpmbuild` with
its ELF dependency generator. It performs no downloads or package-manager
operations. The RPM declares Fedora's `webkit2gtk4.1` runtime package as well
as generated ELF requirements. A binary built on Debian is not Fedora-built;
its library versions and generated requirements must be checked on Fedora.
This target is separate from all stable packaging and release targets.

For a Fedora trial, download the RPM from the pre-release or build it locally,
then run these commands from the directory containing it:

```sh
sudo dnf install ./rigo-webview-preview-1.3.2-0.1.preview.x86_64.rpm
rigo-webview-preview /path/to/a-copy.md
sudo dnf remove rigo-webview-preview
```

DNF may need configured repositories to resolve dependencies. The desktop entry
is named “Rigo anteprima WebView”; it does not register file associations.
The preview's application state, lock/port, recents, drafts, history and
Chromium fallback profile are under `~/.rigo-webview-preview`, without
migrating `~/.typecraft`. WebKit website data and cache are explicitly rooted
in that directory too. Removing the RPM does not remove user data; after
exiting the preview, remove that directory manually only if its drafts and
history are no longer needed. The default browser selected by `-app=false` is
external and retains its own profile and storage, outside this isolation.
System GTK/WebKit services and caches may also exist outside the application
directory. Each launch normally uses a random HTTP port, creating a new origin,
so localStorage-backed preferences (such as Typewriter) may not carry across
launches.

## Windows and macOS preview packages

The Windows and macOS packages are built from Linux with `CGO_ENABLED=0`; they
need no C cross-compiler. `make windows-webview-preview` produces
`dist/preview/Rigo-WebView-Preview-1.3.2-windows-x64-setup.exe` and needs
`makensis` and `icotool`. `make macos-webview-preview` produces
`dist/preview/Rigo-WebView-Preview-1.3.2-macos-arm64.zip` and
`dist/preview/Rigo-WebView-Preview-1.3.2-macos-amd64.zip` and needs `png2icns`
and `python3`. Both targets generate the icon set from `tools/icon` and are
separate from the stable `windows-installer` and `macos-packages` targets.

The Windows installer places `rigo-webview-preview.exe` in a separate Start
menu entry and install directory; it requires Windows 10 or later on x64 and the
WebView2 Runtime. The macOS archives contain `Rigo WebView Preview.app` with
bundle identifier `io.github.massigent.rigo.webview-preview`. Neither package is
signed or notarized.

These packages were cross-built and their payloads inspected on Linux, not run
on native Windows or macOS hosts. Before relying on them, test editing and
saving copies, unsaved-close cancellation, concurrent stable/preview operation,
second-launch forwarding, preferences, clipboard, exports and external links on
the target systems; verify WebView2 runtime availability on Windows, and
Gatekeeper/unquarantine behavior on macOS.
