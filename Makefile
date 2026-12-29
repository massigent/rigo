# Rigo — Makefile
# Minimalist, High-Performance Markdown Editor for All Platforms

GO ?= $(shell which go 2>/dev/null || echo $(HOME)/.local/go/bin/go)
APP_NAME := rigo
VERSION := 1.3.2
DIST_DIR ?= dist

# Override with a path to the executable if appimagetool is not on PATH.
APPIMAGETOOL ?= appimagetool
APPIMAGE_NAME := Rigo-x86_64.AppImage
SOURCE_APPDIR := Rigo.AppDir
# ICO stops at 256 (the format's maximum; NSIS rejects larger entries) and
# png2icns only accepts 16/32/48/128/256/512/1024. Generate the needed PNGs
# in each package's staging dir, not from untracked icons in the checkout.
ICON_SIZES_ICO := 16 32 48 64 128 256
ICON_SIZES_ICNS := 16 32 48 128 256 512 1024

GO_LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all build build-webview rpm-webview-preview windows-webview-preview macos-webview-preview test clean icons cross-compile dist-linux dist-windows dist-macos install-appdir appimage deb rpm linux-packages windows-installer macos-packages

all: build

icons:
	@echo "Generating the icon set from tools/icon..."
	$(GO) run ./tools/icon

build:
	@echo "Building local $(APP_NAME)..."
	$(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o $(APP_NAME) .

build-webview:
	@test "$$(uname -s)" = Linux && test "$$($(GO) env GOOS)" = linux || { echo "error: build-webview requires Linux" >&2; exit 1; }
	@mkdir -p $(DIST_DIR)
	@echo "Building experimental Linux WebKit window..."
	CGO_ENABLED=1 $(GO) build -tags webview -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o $(DIST_DIR)/rigo-webview .

# Separate local preview: never consumed by the stable release targets.
rpm-webview-preview:
	@test "$$(uname -s)" = Linux && test "$$(uname -m)" = x86_64 || { echo "error: preview RPM requires Linux x86_64" >&2; exit 1; }
	@set -eu; umask 022; \
	outdir='$(DIST_DIR)/preview'; mkdir -p -- "$$outdir"; \
	stage=$$(mktemp -d -- "$$outdir/.rigo-preview-build.XXXXXXXX"); \
	trap 'rm -rf -- "$$stage"' EXIT; trap 'exit 1' HUP INT TERM; \
	CGO_ENABLED=1 GOOS=linux GOARCH=amd64 $(GO) build -tags webview -trimpath -buildvcs=false \
		-ldflags "$(GO_LDFLAGS) -X main.stateDirectoryName=.rigo-webview-preview" -o "$$stage/rigo-webview-preview" .; \
	sh packaging/rpm-webview-preview.sh '$(VERSION)' "$$stage/rigo-webview-preview" "$$outdir"

# Windows/macOS preview packages use the pure-Go WebView2/WKWebView backend
# (glaze) so they cross-compile from Linux without a C toolchain.
windows-webview-preview:
	@set -eu; umask 022; \
	outdir='$(DIST_DIR)/preview'; mkdir -p -- "$$outdir"; \
	stage=$$(mktemp -d -- "$$outdir/.rigo-webview-windows.XXXXXXXX"); \
	trap 'rm -rf -- "$$stage"' EXIT; trap 'exit 1' HUP INT TERM; \
	stage=$$(cd "$$stage" && pwd -P); \
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -tags webview -trimpath -buildvcs=false \
		-ldflags "$(GO_LDFLAGS) -H=windowsgui -X main.stateDirectoryName=.rigo-webview-preview" -o "$$stage/rigo-webview-preview.exe" .; \
	$(GO) run ./tools/icon -png-dir "$$stage/icons"; \
	icotool -c -o "$$stage/Rigo.ico" $(foreach n,$(ICON_SIZES_ICO),"$$stage/icons/rigo-$(n).png"); \
	artifact='Rigo-WebView-Preview-$(VERSION)-windows-x64-setup.exe'; \
	makensis -V2 "-DVERSION=$(VERSION)" "-DOUTPUT=$$stage/$$artifact" "-DPAYLOAD=$$stage/rigo-webview-preview.exe" \
		"-DICON=$$stage/Rigo.ico" "-DNOTICE=$(CURDIR)/packaging/copyright" packaging/webview-preview.nsi; \
	test -s "$$stage/$$artifact"; \
	mv -fT -- "$$stage/$$artifact" "$$outdir/$$artifact"

macos-webview-preview:
	@set -eu; umask 022; \
	outdir='$(DIST_DIR)/preview'; mkdir -p -- "$$outdir"; \
	stage=$$(mktemp -d -- "$$outdir/.rigo-webview-macos.XXXXXXXX"); \
	trap 'rm -rf -- "$$stage"' EXIT; trap 'exit 1' HUP INT TERM; \
	$(GO) run ./tools/icon -png-dir "$$stage/icons"; \
	png2icns "$$stage/Rigo.icns" $(foreach n,$(ICON_SIZES_ICNS),"$$stage/icons/rigo-$(n).png"); \
	for arch in arm64 amd64; do \
		CGO_ENABLED=0 GOOS=darwin GOARCH="$$arch" $(GO) build -tags webview -trimpath -buildvcs=false \
			-ldflags "$(GO_LDFLAGS) -X main.stateDirectoryName=.rigo-webview-preview" -o "$$stage/rigo-webview-preview" .; \
		python3 packaging/macos-webview-preview-zip.py '$(VERSION)' "$$stage/rigo-webview-preview" "$$stage/Rigo.icns" packaging/copyright \
			"$$stage/Rigo-WebView-Preview-$(VERSION)-macos-$$arch.zip"; \
	done; \
	for arch in arm64 amd64; do \
		artifact="Rigo-WebView-Preview-$(VERSION)-macos-$$arch.zip"; \
		mv -fT -- "$$stage/$$artifact" "$$outdir/$$artifact"; \
	done

test:
	@echo "Running tests..."
	$(GO) test -v -race .

# Build a fresh Linux amd64 binary into the tracked AppDir template for local
# testing/desktop integration. Packaging does not consume this ignored binary.
install-appdir:
	@mkdir -p $(SOURCE_APPDIR)/usr/bin
	@echo "Building fresh Linux amd64 binary into $(SOURCE_APPDIR)/usr/bin/$(APP_NAME)..."
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o $(SOURCE_APPDIR)/usr/bin/$(APP_NAME) .
	@magic=$$(od -An -tx1 -N4 $(SOURCE_APPDIR)/usr/bin/$(APP_NAME) | tr -d ' \n'); \
	if [ "$$magic" != "7f454c46" ]; then \
		echo "error: $(SOURCE_APPDIR)/usr/bin/$(APP_NAME) is not a Linux ELF binary" >&2; \
		rm -f $(SOURCE_APPDIR)/usr/bin/$(APP_NAME); \
		exit 1; \
	fi

appimage:
	@set -eu; umask 022; \
	outdir='$(DIST_DIR)'; tool='$(APPIMAGETOOL)'; \
	if ! command -v "$$tool" >/dev/null 2>&1; then \
		echo "error: appimagetool not found: '$$tool'" >&2; \
		echo "       install it, put it on PATH, or set APPIMAGETOOL=/path/to/appimagetool" >&2; \
		exit 1; \
	fi; \
	mkdir -p -- "$$outdir"; \
	stage=$$(mktemp -d -- "$$outdir/.rigo-appimage.XXXXXXXX"); \
	trap 'rm -rf -- "$$stage"' EXIT; \
	trap 'exit 1' HUP INT TERM; \
	appdir="$$stage/Rigo.AppDir"; \
	tmpout="$$stage/$(APPIMAGE_NAME)"; output="$$outdir/$(APPIMAGE_NAME)"; \
	mkdir -p -- "$$appdir/usr/bin" \
		"$$appdir/usr/share/applications" \
		"$$appdir/usr/share/icons/hicolor/256x256/apps"; \
	echo "Building fresh Linux amd64 binary into AppDir..."; \
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o "$$appdir/usr/bin/$(APP_NAME)" .; \
	magic=$$(od -An -tx1 -N4 "$$appdir/usr/bin/$(APP_NAME)" | tr -d ' \n'); \
	if [ "$$magic" != "7f454c46" ]; then \
		echo "error: staged $(APP_NAME) is not a Linux ELF binary" >&2; \
		exit 1; \
	fi; \
	chmod 0755 "$$appdir/usr/bin/$(APP_NAME)"; \
	install -m 0755 $(SOURCE_APPDIR)/AppRun "$$appdir/AppRun"; \
	install -m 0644 rigo.desktop "$$appdir/$(APP_NAME).desktop"; \
	install -m 0644 rigo.desktop "$$appdir/usr/share/applications/$(APP_NAME).desktop"; \
	install -m 0644 $(SOURCE_APPDIR)/rigo.png "$$appdir/$(APP_NAME).png"; \
	install -m 0644 $(SOURCE_APPDIR)/rigo.png "$$appdir/.DirIcon"; \
	install -m 0644 $(SOURCE_APPDIR)/rigo.png "$$appdir/usr/share/icons/hicolor/256x256/apps/$(APP_NAME).png"; \
	install -D -m 0644 packaging/copyright "$$appdir/usr/share/licenses/$(APP_NAME)/copyright"; \
	find "$$appdir" -type d -exec chmod 0755 {} +; \
	echo "Packaging $(APPIMAGE_NAME) with '$$tool'..."; \
	ARCH=x86_64 "$$tool" "$$appdir" "$$tmpout"; \
	if [ ! -f "$$tmpout" ] || [ ! -s "$$tmpout" ]; then \
		echo "error: appimagetool did not create a non-empty AppImage" >&2; \
		exit 1; \
	fi; \
	chmod 0755 "$$tmpout"; \
	mv -fT -- "$$tmpout" "$$output"; \
	echo "Created $$output"

cross-compile: dist-linux dist-windows dist-macos
	@echo "Cross-compilation complete! Binaries are in $(DIST_DIR)/"
	@ls -lh $(DIST_DIR)/

dist-linux:
	@mkdir -p $(DIST_DIR)
	@echo "Compiling Linux (amd64 & arm64)..."
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o $(DIST_DIR)/$(APP_NAME)-linux-amd64 .
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o $(DIST_DIR)/$(APP_NAME)-linux-arm64 .

dist-windows:
	@mkdir -p $(DIST_DIR)
	@echo "Compiling Windows (x64)..."
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS) -H=windowsgui" -o $(DIST_DIR)/$(APP_NAME)-windows-amd64.exe .

dist-macos:
	@mkdir -p $(DIST_DIR)
	@echo "Compiling macOS (Intel & Apple Silicon)..."
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o $(DIST_DIR)/$(APP_NAME)-macos-amd64 .
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o $(DIST_DIR)/$(APP_NAME)-macos-arm64 .

linux-packages: deb rpm appimage

# Native x86_64 packages; no package-manager operations or downloads at build time.
deb rpm:
	@set -eu; \
	outdir='$(DIST_DIR)'; \
	mkdir -p -- "$$outdir"; \
	stage=$$(mktemp -d -- "$$outdir/.rigo-build.XXXXXXXX"); \
	trap 'rm -rf -- "$$stage"' EXIT; \
	trap 'exit 1' HUP INT TERM; \
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o "$$stage/$(APP_NAME)" .; \
	sh packaging/native.sh "$@" '$(VERSION)' "$$stage/$(APP_NAME)" "$$outdir"

# Cross-package on Linux; no signing keys or native hosts are required.
windows-installer:
	@set -eu; \
	outdir='$(DIST_DIR)'; mkdir -p -- "$$outdir"; \
	stage=$$(mktemp -d -- "$$outdir/.rigo-windows.XXXXXXXX"); \
	trap 'rm -rf -- "$$stage"' EXIT; trap 'exit 1' HUP INT TERM; \
	stage=$$(cd "$$stage" && pwd -P); \
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS) -H=windowsgui" -o "$$stage/rigo.exe" .; \
	$(GO) run ./tools/icon -png-dir "$$stage/icons"; \
	icotool -c -o "$$stage/Rigo.ico" $(foreach n,$(ICON_SIZES_ICO),"$$stage/icons/rigo-$(n).png"); \
	artifact='Rigo-$(VERSION)-windows-x64-setup.exe'; \
	makensis -V2 "-DVERSION=$(VERSION)" "-DOUTPUT=$$stage/$$artifact" "-DPAYLOAD=$$stage/rigo.exe" \
		"-DICON=$$stage/Rigo.ico" "-DNOTICE=$(CURDIR)/packaging/copyright" packaging/rigo.nsi; \
	test -s "$$stage/$$artifact"; \
	mv -fT -- "$$stage/$$artifact" "$$outdir/$$artifact"

macos-packages:
	@set -eu; \
	outdir='$(DIST_DIR)'; mkdir -p -- "$$outdir"; \
	stage=$$(mktemp -d -- "$$outdir/.rigo-macos.XXXXXXXX"); \
	trap 'rm -rf -- "$$stage"' EXIT; trap 'exit 1' HUP INT TERM; \
	$(GO) run ./tools/icon -png-dir "$$stage/icons"; \
	png2icns "$$stage/Rigo.icns" $(foreach n,$(ICON_SIZES_ICNS),"$$stage/icons/rigo-$(n).png"); \
	for arch in arm64 amd64; do \
		CGO_ENABLED=0 GOOS=darwin GOARCH="$$arch" $(GO) build -trimpath -buildvcs=false -ldflags "$(GO_LDFLAGS)" -o "$$stage/rigo" .; \
		python3 packaging/macos-zip.py '$(VERSION)' "$$stage/rigo" "$$stage/Rigo.icns" packaging/copyright \
			"$$stage/Rigo-$(VERSION)-macos-$$arch.zip"; \
	done; \
	for arch in arm64 amd64; do \
		artifact="Rigo-$(VERSION)-macos-$$arch.zip"; \
		mv -fT -- "$$stage/$$artifact" "$$outdir/$$artifact"; \
	done

clean:
	@echo "Cleaning up..."
	@rm -f $(APP_NAME)
	@rm -f -- '$(DIST_DIR)/$(APP_NAME)-linux-amd64' '$(DIST_DIR)/$(APP_NAME)-linux-arm64' \
		'$(DIST_DIR)/$(APP_NAME)-windows-amd64.exe' '$(DIST_DIR)/$(APP_NAME)-macos-amd64' \
		'$(DIST_DIR)/$(APP_NAME)-macos-arm64' '$(DIST_DIR)/$(APPIMAGE_NAME)' \
		'$(DIST_DIR)/$(APP_NAME)_$(VERSION)-1_amd64.deb' '$(DIST_DIR)/$(APP_NAME)-$(VERSION)-1.x86_64.rpm' \
		'$(DIST_DIR)/Rigo-$(VERSION)-windows-x64-setup.exe' \
		'$(DIST_DIR)/Rigo-$(VERSION)-macos-arm64.zip' '$(DIST_DIR)/Rigo-$(VERSION)-macos-amd64.zip'
