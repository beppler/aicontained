# Cross-compiles the aicontained binary for every supported platform.
# Pure Go cross-compilation (CGO disabled) — no platform toolchains needed.
# Output lands in dist/, gitignored.
#
# Requires GNU make. Recipes avoid shell-specific syntax so this works the
# same from sh (Linux/macOS/Git Bash) and cmd.exe on Windows.
#
#   make                               # build every platform + dist/checksums.txt
#   make dist/aicontained-linux-amd64  # build a single platform (checksums.txt is not updated)
#   make clean                         # remove dist/
#   make install                       # install binary + tool links on this machine
#   make image                         # rebuild image from scratch, prune dangling ones

BIN       := aicontained
PKG       := ./cmd/aicontained
DIST      := dist
PLATFORMS := windows/amd64 windows/arm64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64

export CGO_ENABLED := 0

.DEFAULT_GOAL := cross-build

# $(call platform-rule,os,arch): one binary target with its own GOOS/GOARCH.
define platform-rule
$(DIST)/$(BIN)-$(1)-$(2)$(if $(filter windows,$(1)),.exe): export GOOS := $(1)
$(DIST)/$(BIN)-$(1)-$(2)$(if $(filter windows,$(1)),.exe): export GOARCH := $(2)
TARGETS += $(DIST)/$(BIN)-$(1)-$(2)$(if $(filter windows,$(1)),.exe)
endef

$(foreach p,$(PLATFORMS),$(eval $(call platform-rule,$(word 1,$(subst /, ,$(p))),$(word 2,$(subst /, ,$(p))))))

# Always invoke go build; Go's build cache makes no-op rebuilds cheap and
# tracks source dependencies better than make could.
.PHONY: cross-build $(TARGETS) clean install images

cross-build: $(TARGETS)
	go run ./scripts/sha256sums.go $(TARGETS) > $(DIST)/checksums.txt

# go build -o creates $(DIST) itself, so no mkdir is needed.
$(TARGETS):
	go build -o $@ $(PKG)

clean:
ifeq ($(OS),Windows_NT)
	if exist $(DIST) rmdir /s /q $(DIST)
else
	rm -rf $(DIST)
endif

install:
ifeq ($(OS),Windows_NT)
	go build -o $(USERPROFILE)/.local/bin/aicontained.exe ./cmd/aicontained
else
	go build -o $(HOME)/.local/bin/aicontained ./cmd/aicontained
endif

image:
	go run ./cmd/aicontained build --no-cache --prune-images