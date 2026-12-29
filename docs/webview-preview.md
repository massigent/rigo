# Linux WebKit window preview

The [experimental pre-release](https://github.com/massigent/rigo/releases/tag/webview-preview-1.3.2)
offers a Fedora x86_64 RPM and a portable test archive. It does not replace
stable Rigo. Both builds use the existing server and editor.

To build the prototype binary on Linux, install Go, a C compiler, `pkg-config`,
GTK 3 and WebKitGTK 4.1 development files, then run:

```sh
make build-webview
```

The result is `dist/rigo-webview`; ordinary `make build`, cross-builds and
packages are unchanged. The prototype uses the native window by default;
`-app=false` selects the existing default-browser path and `-no-browser`
starts only the server. GTK initialization failure is reported, with no
browser fallback. No WebKit sandbox settings are disabled.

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
  ./dist/rigo-webview "$scratch/test.md"
# After all prototype processes have exited:
rm -rf "$scratch"
```

Check the editor loads and can edit/save the copy, then close a clean window
and check process and lock cleanup. With unsaved changes, test X and Alt-F4,
confirm the beforeunload warning can be cancelled, and verify that accepting
it closes. Check Ctrl+C/server failure closes the window, and that starting
without a display reports failure without leaving a listener/lock or opening a
browser. Check `-no-browser` and `-app=false` separately. Test a second launch
using the same disposable HOME while the window is open, and verify external
links/new windows cannot replace the editor. Run the normal Go and frontend
suites as well. Desktop session, display backend and WebKit versions can affect
these checks; they must be validated on the target machine.

PDF downloads, clipboard integration, preference migration and other browser
integration differences are intentionally outside this prototype. The native
view uses WebKit's own data storage, not the Chromium profile. Navigation is
restricted to the editor root and new windows are refused. The prototype has not been audited as a replacement for the normal app.

## Fedora x86_64 RPM preview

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
The preview can coexist with stable Rigo: its application state, lock/port,
recents, drafts, history and Chromium fallback profile are under
`~/.rigo-webview-preview`, without migrating `~/.typecraft`. WebKit website
data and cache are explicitly rooted in that directory too. Removing the RPM
does not remove user data; after exiting the preview, remove that directory
manually only if its drafts and history are no longer needed. The default
browser selected by `-app=false` is external and retains its own profile and
storage, outside this isolation. System GTK/WebKit services and caches may also
exist outside the application directory. Each launch normally uses a random
HTTP port, creating a new origin, so localStorage-backed preferences (such as
Typewriter) may not carry across launches.

The earlier Fedora desktop trial confirmed startup, not the full workflow of
this separately packaged build. On Fedora test editing and saving copies,
unsaved-close cancellation, concurrent stable/preview operation, second-launch
forwarding, preferences, clipboard, exports and external links. Verify RPM
install, dependency resolution and removal on the target machine. Wayland/X11,
other Fedora versions and other distributions remain unverified.
