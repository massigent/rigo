# Rigo 1.3.2 WebView preview

An experimental preview build that opens the Rigo editor in its own native
WebView window instead of opening a browser: WebKitGTK on Linux x86_64,
WebView2 on Windows x64 and WKWebView on macOS (Apple Silicon and Intel).
Typewriter mode starts off unless you turn it on. This pre-release does not
replace Rigo 1.3.2 stable.

### Fedora x86_64: install the RPM

Download `rigo-webview-preview-1.3.2-0.1.preview.x86_64.rpm` from **Assets**,
then run the following from your download directory. DNF uses your configured
repositories to resolve dependencies, including `webkit2gtk4.1`.

```sh
sudo dnf install ./rigo-webview-preview-1.3.2-0.1.preview.x86_64.rpm
```

Launch **Rigo anteprima WebView** from your app menu. The preview can run
alongside stable Rigo, registers no file associations, and keeps its data in
`~/.rigo-webview-preview`. To uninstall it, run
`sudo dnf remove rigo-webview-preview`; this leaves your preview data intact.

### Linux x86_64: try it without installing

Download and unpack `rigo-webview-linux-amd64.tar.gz`, then run
`sh ./prova-rigo.sh` from the extracted folder in a desktop terminal. The
launcher uses a temporary profile and creates sample documents. This version
still needs GTK 3, WebKitGTK 4.1 and glibc 2.34 or later.

### Windows x64: run the setup

Download `Rigo-WebView-Preview-1.3.2-windows-x64-setup.exe`, run it as your
ordinary user and launch **Rigo WebView Preview** from the Start menu. It
installs separately from stable Rigo and needs the Microsoft Edge WebView2
Runtime, which is already present on current Windows 10 and 11 systems. The
installer is not signed, so SmartScreen may warn.

### macOS (Apple Silicon and Intel): unzip the app

Download `Rigo-WebView-Preview-1.3.2-macos-arm64.zip` for Apple Silicon or
`Rigo-WebView-Preview-1.3.2-macos-amd64.zip` for Intel. Extract the ZIP, move
`Rigo WebView Preview.app` to Applications and open it. It has a separate bundle
identity from stable Rigo. The app is not signed or notarized, so Gatekeeper may
block it.

### What to test

Use copies of your documents. Try editing and saving, cancelling a close with
unsaved changes, opening a second file, and running alongside stable Rigo.
Please also check preferences, clipboard, exports and external links. Some
preferences may reset between launches. The Linux RPM was checked in an isolated
Linux environment; dependency resolution with DNF and behavior on a real Fedora
desktop still need testing. The Windows and macOS packages were cross-built and
their payloads inspected on Linux, not run on native systems: test them before
relying on them. All downloads are covered by `SHA256SUMS`. See the [test
checklist and build notes](https://github.com/massigent/rigo/blob/webview-preview-1.3.2/docs/webview-preview.md).
