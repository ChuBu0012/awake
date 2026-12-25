# Makefile for Awake

SHELL := /usr/bin/env bash
APP_NAME := Awake
BUNDLE_NAME := $(APP_NAME).app
DMG_NAME := $(APP_NAME).dmg
ZIP_NAME := $(APP_NAME).zip
BUILD_DIR := build
BIN_SRC := bin/awake
GO_BIN := $(BUILD_DIR)/awake
GO_TOOLCHAIN := go1.26.4
GO_SOURCES := $(shell find cmd internal -name '*.go' 2>/dev/null)
SWIFT_SOURCES := $(wildcard src/*.swift)
SWIFT_TARGET ?= $(shell uname -m)-apple-macos12.0
PLIST_SRC := config/Info.plist
ICNS_SRC := config/AppIcon.icns

INSTALL_BIN_DIR := $(HOME)/.local/bin
INSTALL_LIB_DIR := $(HOME)/.local/lib/awake
INSTALL_APP_DIR := $(HOME)/Applications

.PHONY: all build universal cli cli-universal dmg zip preview icon test clean install setup uninstall rerun help

all: build

## icon: Generate AppIcon.icns from vector Swift renderer
icon:
	@echo "==> Generating AppIcon.icns..."
	@mkdir -p /tmp/swift-module-cache config
	swift -module-cache-path /tmp/swift-module-cache scripts/generate-icon.swift config

## build: Compile Native Swift Menu Bar App & package .app bundle
build: icon cli
	@echo "==> Building $(APP_NAME)..."
	@mkdir -p $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS
	@mkdir -p $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources
	@mkdir -p /tmp/swift-module-cache
	@chmod +x bin/awake scripts/setup-sudoers.sh scripts/atomic-install-file.sh scripts/create-dmg.sh
	swiftc -O -target $(SWIFT_TARGET) -module-cache-path /tmp/swift-module-cache $(SWIFT_SOURCES) -o $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME).new
	mv -f $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME).new $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME)
	cp $(PLIST_SRC) $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Info.plist
	cp $(GO_BIN) $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/awake.new
	mv -f $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/awake.new $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/awake
	cp scripts/setup-sudoers.sh $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/setup-sudoers.sh
	chmod +x $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/setup-sudoers.sh
	cp $(ICNS_SRC) $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/AppIcon.icns
	./scripts/verify-macos-target.sh $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME) $(GO_BIN) $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Info.plist
	@chmod +x $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME)
	@echo "==> Build successful: $(BUILD_DIR)/$(BUNDLE_NAME)"

## universal: Compile Universal (arm64 + x86_64) Swift Menu Bar App & Go CLI
universal: icon cli-universal
	@echo "==> Building Universal $(APP_NAME) (arm64 + x86_64)..."
	@mkdir -p $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS
	@mkdir -p $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources
	@mkdir -p /tmp/swift-module-cache
	@chmod +x bin/awake scripts/setup-sudoers.sh scripts/atomic-install-file.sh scripts/create-dmg.sh
	swiftc -O -target arm64-apple-macos12.0 -module-cache-path /tmp/swift-module-cache $(SWIFT_SOURCES) -o $(BUILD_DIR)/$(APP_NAME)-arm64
	swiftc -O -target x86_64-apple-macos12.0 -module-cache-path /tmp/swift-module-cache $(SWIFT_SOURCES) -o $(BUILD_DIR)/$(APP_NAME)-x86_64
	lipo -create $(BUILD_DIR)/$(APP_NAME)-arm64 $(BUILD_DIR)/$(APP_NAME)-x86_64 -output $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME).new
	mv -f $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME).new $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME)
	rm -f $(BUILD_DIR)/$(APP_NAME)-arm64 $(BUILD_DIR)/$(APP_NAME)-x86_64
	cp $(PLIST_SRC) $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Info.plist
	cp $(GO_BIN) $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/awake.new
	mv -f $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/awake.new $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/awake
	cp scripts/setup-sudoers.sh $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/setup-sudoers.sh
	chmod +x $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/setup-sudoers.sh
	cp $(ICNS_SRC) $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Resources/AppIcon.icns
	./scripts/verify-macos-target.sh --require-universal $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME) $(GO_BIN) $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/Info.plist
	@chmod +x $(BUILD_DIR)/$(BUNDLE_NAME)/Contents/MacOS/$(APP_NAME)
	@echo "==> Universal build successful: $(BUILD_DIR)/$(BUNDLE_NAME)"

PACKAGING_BUILD := $(if $(filter 1,$(UNIVERSAL)),universal,build)

## dmg: Package the .app bundle into a distributable compressed macOS .dmg archive (set UNIVERSAL=1 for arm64+x86_64)
dmg: $(PACKAGING_BUILD)
	@echo "==> Creating $(DMG_NAME)..."
	./scripts/create-dmg.sh

## zip: Package the .app bundle into a distributable .zip archive (set UNIVERSAL=1 for arm64+x86_64)
zip: $(PACKAGING_BUILD)
	@echo "==> Creating $(ZIP_NAME)..."
	@codesign -s - --force --deep --options runtime $(BUILD_DIR)/$(BUNDLE_NAME)
	@rm -f $(BUILD_DIR)/$(ZIP_NAME)
	@cd $(BUILD_DIR) && zip -r -y -q $(ZIP_NAME) $(BUNDLE_NAME)
	@echo "==> Created $(BUILD_DIR)/$(ZIP_NAME)"

## preview: Package Release Candidate (.dmg, .zip, CLI tarball, and SHA256SUMS.txt; set UNIVERSAL=1 for arm64+x86_64)
preview: $(PACKAGING_BUILD) dmg zip
	@echo "==> Creating CLI tarball and SHA-256 checksums..."
	@tar -czf $(BUILD_DIR)/awake-darwin-$(if $(filter 1,$(UNIVERSAL)),universal,$(shell uname -m)).tar.gz -C $(BUILD_DIR) awake
	@cd $(BUILD_DIR) && shasum -a 256 $(DMG_NAME) $(ZIP_NAME) awake-darwin-$(if $(filter 1,$(UNIVERSAL)),universal,$(shell uname -m)).tar.gz > SHA256SUMS.txt
	@echo ""
	@echo "========================================================"
	@echo "✅ Release Candidate Ready!"
	@echo "  • DMG: $(BUILD_DIR)/$(DMG_NAME)"
	@echo "  • ZIP: $(BUILD_DIR)/$(ZIP_NAME)"
	@echo "  • CLI: $(BUILD_DIR)/awake-darwin-$(if $(filter 1,$(UNIVERSAL)),universal,$(shell uname -m)).tar.gz"
	@echo "  • SHA: $(BUILD_DIR)/SHA256SUMS.txt"
	@echo "========================================================"

## cli: Build the shared Go engine and CLI for macOS 12+
cli: $(GO_BIN)

## cli-universal: Build a Universal (arm64 + x86_64) Go CLI binary for macOS 12+
cli-universal:
	@mkdir -p $(BUILD_DIR)
	@echo "==> Building Universal Awake CLI (arm64 + x86_64) with Go $(GO_TOOLCHAIN)..."
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 GOTOOLCHAIN=$(GO_TOOLCHAIN) MACOSX_DEPLOYMENT_TARGET=12.0 go build -trimpath -o $(BUILD_DIR)/awake-arm64 ./cmd/awake
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 GOTOOLCHAIN=$(GO_TOOLCHAIN) MACOSX_DEPLOYMENT_TARGET=12.0 go build -trimpath -o $(BUILD_DIR)/awake-x86_64 ./cmd/awake
	lipo -create $(BUILD_DIR)/awake-arm64 $(BUILD_DIR)/awake-x86_64 -output $(GO_BIN).new
	mv -f $(GO_BIN).new $(GO_BIN)
	rm -f $(BUILD_DIR)/awake-arm64 $(BUILD_DIR)/awake-x86_64

$(GO_BIN): go.mod $(GO_SOURCES)
	@mkdir -p $(BUILD_DIR)
	@echo "==> Building Awake CLI with Go $(GO_TOOLCHAIN)..."
	GOTOOLCHAIN=$(GO_TOOLCHAIN) MACOSX_DEPLOYMENT_TARGET=12.0 go build -trimpath -o $(GO_BIN).new ./cmd/awake
	mv -f $(GO_BIN).new $(GO_BIN)

## test: Validate shell scripts syntax and build status
test:
	@echo "==> Validating shell scripts syntax..."
	bash -n bin/awake
	bash -n scripts/setup-sudoers.sh
	bash -n scripts/atomic-install-file.sh
	bash -n scripts/verify-macos-target.sh
	bash -n scripts/test-swift-status.sh
	bash -n scripts/create-dmg.sh
	bash -n scripts/clean-run.sh
	bash -n scripts/toggle-appearance.sh
	bash -n scripts/sleep-test-counter.sh
	./scripts/test-swift-status.sh
	@echo "==> Running Go tests..."
	GOTOOLCHAIN=$(GO_TOOLCHAIN) go test ./...
	@echo "==> Running Go vet..."
	GOTOOLCHAIN=$(GO_TOOLCHAIN) go vet ./...
	@echo "==> Testing build..."
	@$(MAKE) build
	@echo "==> All checks passed!"

## setup: Configure passwordless sudo for pmset sleep toggle
setup:
	@./scripts/setup-sudoers.sh

## install: Install CLI to ~/.local/bin and Menu Bar app to ~/Applications
install: build
	@echo "==> Installing Awake CLI and App..."
	@mkdir -p $(INSTALL_BIN_DIR) $(INSTALL_LIB_DIR) $(INSTALL_APP_DIR)
	./scripts/atomic-install-file.sh $(GO_BIN) $(INSTALL_BIN_DIR)/awake 755
	./scripts/atomic-install-file.sh scripts/setup-sudoers.sh $(INSTALL_LIB_DIR)/setup-sudoers.sh 700
	@chmod +x $(INSTALL_BIN_DIR)/awake
	@chmod 700 $(INSTALL_LIB_DIR)
	@chmod 700 $(INSTALL_LIB_DIR)/setup-sudoers.sh
	@rm -rf $(INSTALL_APP_DIR)/$(BUNDLE_NAME)
	cp -R $(BUILD_DIR)/$(BUNDLE_NAME) $(INSTALL_APP_DIR)/
	@echo ""
	@echo "==> Installation complete!"
	@echo "  • CLI installed to: $(INSTALL_BIN_DIR)/awake"
	@echo "  • App installed to: $(INSTALL_APP_DIR)/$(BUNDLE_NAME)"
	@echo ""
	@echo "Next steps:"
	@echo "  1. If ~/.local/bin is not in your PATH, add: export PATH=\"\$$HOME/.local/bin:\$$PATH\""
	@echo "  2. Run 'make setup' (once) to configure passwordless sudo for sleep toggles"
	@echo "  3. Launch app: open $(INSTALL_APP_DIR)/$(BUNDLE_NAME)"

## clean: Remove build artifacts
clean:
	@rm -rf $(BUILD_DIR)
	@echo "==> Cleaned build directory."

## rerun: Clean runtime state, rebuild, and launch fresh from build/
rerun:
	@chmod +x scripts/clean-run.sh
	@./scripts/clean-run.sh

## uninstall: Remove installed app, CLI, and configuration
uninstall:
	@echo "==> Ending the menu bar session and checking active requests..."
	$(INSTALL_BIN_DIR)/awake session-end
	@if $(INSTALL_BIN_DIR)/awake status | grep -Eq '^Status: (Active|Suppressed)|^  • '; then \
		echo "An Awake command request is still active. Let 'awake run' finish, then run make uninstall again." >&2; \
		exit 1; \
	fi
	@echo "==> Removing installed files..."
	rm -f $(INSTALL_BIN_DIR)/awake
	rm -rf $(INSTALL_LIB_DIR)
	rm -rf $(INSTALL_APP_DIR)/$(BUNDLE_NAME)
	rm -rf $(HOME)/.config/awake $(HOME)/.config/mac-awake
	@if [ -f /etc/sudoers.d/awake ] || [ -f /etc/sudoers.d/mac-awake ]; then \
		echo "==> Removing sudoers rules (requires sudo)..."; \
		sudo rm -f /etc/sudoers.d/awake /etc/sudoers.d/mac-awake; \
		sudo visudo -c; \
	fi
	@echo "==> Uninstallation complete."

help:
	@echo "Awake Build System"
	@echo "Usage:"
	@echo "  make build      Build the .app bundle and CLI (host arch)"
	@echo "  make universal  Build Universal (arm64 + x86_64) .app bundle and CLI"
	@echo "  make cli        Build the shared CLI engine"
	@echo "  make dmg        Package the Universal .app bundle into a distributable .dmg"
	@echo "  make preview    Package Universal .dmg, .zip, CLI tarball, and SHA256SUMS.txt"
	@echo "  make setup      Configure passwordless sudo for pmset"
	@echo "  make install    Install to ~/.local/bin and ~/Applications"
	@echo "  make test       Validate script syntax and compile"
	@echo "  make clean      Remove build directory"
	@echo "  make uninstall  Uninstall everything and restore system"
