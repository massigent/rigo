# Package a locally built Linux amd64 WebView binary, retaining ELF dependency detection.
%global debug_package %{nil}

Name:           rigo-webview-preview
Version:        %{tc_version}
Release:        0.1.preview
Summary:        Experimental Rigo WebView editor preview
License:        MIT AND BSD-3-Clause
URL:            https://github.com/massigent/rigo
ExclusiveArch:  x86_64
Requires:       webkit2gtk4.1
Requires:       xdg-utils
Source0:        rigo-webview-preview
Source1:        rigo-webview-preview.desktop
Source2:        rigo.png
Source3:        copyright

%description
An experimental, separately installed WebKitGTK window for Rigo. This local
preview does not replace the stable package.

%install
install -D -m 0755 "%{SOURCE0}" "%{buildroot}%{_bindir}/rigo-webview-preview"
install -D -m 0644 "%{SOURCE1}" "%{buildroot}%{_datadir}/applications/rigo-webview-preview.desktop"
install -D -m 0644 "%{SOURCE2}" "%{buildroot}%{_datadir}/icons/hicolor/256x256/apps/rigo-webview-preview.png"
install -D -m 0644 "%{SOURCE3}" "%{buildroot}%{_datadir}/licenses/rigo-webview-preview/copyright"

%files
%{_bindir}/rigo-webview-preview
%{_datadir}/applications/rigo-webview-preview.desktop
%{_datadir}/icons/hicolor/256x256/apps/rigo-webview-preview.png
%dir %{_datadir}/licenses/rigo-webview-preview
%license %{_datadir}/licenses/rigo-webview-preview/copyright
