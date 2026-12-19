# Build entrypoint for the Media-Player monorepo.
#
# Written for GNU make 3.81, which is what macOS ships. Nothing here may use
# .ONESHELL, .RECIPEPREFIX, !=, $(file ...), ::= or grouped targets (&:) — they
# are all 3.82-or-later and would break the default toolchain on a Mac.
#
# Two toolchains live under one roof. Go is driven with `go -C server` and npm
# from the repository root with --workspaces, so no recipe ever changes
# directory.
#
# Run `make` with no arguments for the target list.

# bash rather than sh for the compound recipes (fmt-check) and for `command -v`.
SHELL := /bin/bash

# Prerequisites of the same target otherwise run concurrently under -j, and
# `build` depends on build-web finishing before build-server starts —
# server/internal/webui embeds the bundle, so a race there ships a binary with a
# stale UI. Nothing here takes long enough for parallelism to be worth the
# hazard.
.NOTPARALLEL:

# The add-on ships as a static arm64 Linux binary, which is why SQLite goes
# through modernc.org/sqlite rather than the cgo driver. Forcing this for every
# go invocation means a cgo dependency fails here rather than at cross-compile
# time.
#
# It has to be `override` on its own line followed by a bare `export`. A plain
# assignment loses to `make CGO_ENABLED=1`, and on make 3.81 the combined
# `override export CGO_ENABLED := 0` loses to it as well — only the two-line
# form actually wins.
override CGO_ENABLED := 0
export CGO_ENABLED

# Override hooks, for pinning a toolchain without editing this file:
# `make GO=go1.27.4 build`.
GO         ?= go
GOFMT      ?= gofmt
NPM        ?= npm
DOCKER     ?= docker

SERVER_DIR := server
SERVER_PKG := ./cmd/mediaserver
# Absolute, and it has to stay that way: `go -C server` runs the compiler from
# server/, so a relative -o would put the binary in server/bin/ instead.
BIN_DIR    := $(CURDIR)/bin
BINARY     := $(BIN_DIR)/mediaserver
# Where the PWA bundle is copied for the server's `//go:embed all:dist`. It has
# to be inside the embedding package: go:embed cannot reach web/dist.
WEBUI_DIST := $(SERVER_DIR)/internal/webui/dist

# The repository root, taken from this Makefile's own path rather than from
# CURDIR, so the version below is computed the same way when another Makefile
# `include`s this one from elsewhere (server/makefile_version_test.go does).
# Captured before any include, while MAKEFILE_LIST ends with this file.
REPO_ROOT  := $(patsubst %/,%,$(dir $(abspath $(lastword $(MAKEFILE_LIST)))))

# addon_manifest_field reads one top-level scalar out of the add-on manifest,
# so ADDON_VERSION and ADDON_IMAGE share a single parse (#957):
# $(call addon_manifest_field,version) on `version: "0.3.1"` gives 0.3.1. The
# value may be double-quoted and may not contain spaces; a key the manifest
# lacks gives the empty string, which ADDON_RELEASE_GUARD refuses. Recursive,
# so $(1) is bound per call; each caller assigns with :=, so sed runs once per field.
addon_manifest_field = $(shell sed -n -e 's/^$(1): *"\{0,1\}\([^" ]*\)"\{0,1\} *$$/\1/p' $(REPO_ROOT)/deploy/addon/config.yaml)

# The version every build target links into main.version, which --version
# prints and getServerInfo reports (#91): the add-on manifest's `version:`,
# because that is the number Home Assistant shows, then `+` and the short
# commit, so two builds of the same add-on release can still be told apart,
# then `-dirty` when tracked files differ from that commit. Untracked files do
# not count: the build-web copy under internal/webui is ignored, and a stray
# scratch file changes nothing that is compiled. Outside a git checkout it is
# the manifest version alone. `make VERSION=1.2.3 build` replaces all of it.
# Simple-expanded, so git runs once per make invocation rather than once per
# reference. `go run` (the run target) and a bare `go build` stay unstamped
# and report a development build.
ADDON_VERSION := $(call addon_manifest_field,version)
# The registry image the manifest's `image:` names (#776), with the {arch}
# placeholder the Supervisor fills in resolved to the one arch the add-on ships.
ADDON_IMAGE   := $(subst {arch},aarch64,$(call addon_manifest_field,image))
# The local tag addon-image gives the image it builds and addon-tag-push
# retags as ADDON_IMAGE, the one name coupling the two targets since #954
# split them (#1054). publish-addon.yml's `docker save`, publishLocalImage and
# the `docker run` lines in deploy/addon/README.md and the media measurement
# harnesses spell the same default; TestAddonLocalImageCopiesMatchTheMakefile in
# server/publish_workflow_test.go fails when one of them drifts from it (#1064).
ADDON_LOCAL_IMAGE := mediaplayer-addon:dev
GIT_COMMIT    := $(shell git -C $(REPO_ROOT) rev-parse --short HEAD 2>/dev/null)
GIT_DIRTY     := $(if $(GIT_COMMIT),$(shell git -C $(REPO_ROOT) diff --quiet HEAD -- 2>/dev/null || echo -dirty))
# A plain assignment rather than ?=, so only the command line replaces it: an
# exported VERSION in a shell or CI environment is a generic name that means
# something else there, and make's own precedence (a makefile assignment beats
# the environment, unless `make -e`) keeps it out of the binary.
VERSION       := $(ADDON_VERSION)$(if $(GIT_COMMIT),+$(GIT_COMMIT)$(GIT_DIRTY))
GO_LDFLAGS    := -X main.version=$(VERSION)
# The compile every server binary shares: build-server and the two cross-builds
# differ only in GOOS/GOARCH and the -o path. -trimpath keeps the building
# machine's absolute paths out of the binary, which matters because the same
# flag set produces the artifact shipped to the Pi. Recursively expanded (=), so
# each recipe reads GO and GO_LDFLAGS when it runs, as a spelled-out line would.
GO_BUILD       = $(GO) build -C $(SERVER_DIR) -trimpath -ldflags '$(GO_LDFLAGS)'

# A bare `make` lists the targets rather than building anything.
.DEFAULT_GOAL := help

# No target here writes a file of its own name; build and test only aggregate.
.PHONY: help generate check-generated check-webui-embedded build build-server build-web build-linux-arm64 build-linux-amd64 \
        addon-context addon-manifest addon-image addon-publish addon-tag-push addon-push addon-push-measure addon-push-release image-context image \
        test test-server test-race test-root test-playback test-web test-hooks test-stories typecheck-web lint-web lint-contract storybook-web \
        check-binaries fmt fmt-check vet lint-go audit tidy run clean

# Prints one line per target, read from the `## name: summary` comments below.
# Adding a target without such a comment hides it from this list.
## help: list the available targets
help:
	@echo "Media-Player — available targets:"
	@grep -E '^## [a-z0-9-]+:' $(MAKEFILE_LIST) | sed -e 's/^## /  /' | sort

# Rewrites both generated trees from contracts/openapi.yaml: the Go
# request/response types and handler interfaces under server/internal/api/gen,
# and the TypeScript types in packages/api-client/src/generated. That output is
# committed, so run this and commit the result together with the contract change
# that produced it. Never hand-edit a generated tree.
#
# There is no Swift tree. swift-openapi-generator is a SwiftPM build plugin and
# generates at compile time into .build/, committing nothing — see ios/README.md.
#
# Needs `npm ci` to have been run: the TypeScript generator is a devDependency
# rather than something the script installs behind your back. It says so if it
# is missing.
## generate: regenerate the Go and TypeScript clients from the contract
generate:
	@bash tools/generate.sh

# Regenerates both trees and fails if the result differs from what is committed,
# so a contract change committed without its regenerated output, or a hand edit
# to a generated file, turns CI red (#36). Same prerequisites as `generate`.
# Kept out of `test`: it rewrites the trees in place (identically, when they
# match), and every target in the gate only reads. CI's test job runs it after
# `make test`.
## check-generated: regenerate the clients and fail if they differ from what is committed
check-generated:
	@bash tools/check-generated.sh

# Produces everything the add-on image needs: the PWA bundle the server embeds,
# then the host-platform binary in bin/. The order is load-bearing, which is
# what .NOTPARALLEL above guarantees.
## build: build the web assets and the server binary
build: build-web build-server

# Compiles the entrypoint into bin/mediaserver, with the flags of GO_BUILD.
## build-server: compile the server for this machine into bin/mediaserver
build-server:
	@mkdir -p $(BIN_DIR)
	$(GO_BUILD) -o $(BINARY) $(SERVER_PKG)

# Builds every workspace that defines a build script. Silently does nothing
# while web/ is still a stub, and skips the npm build, with a message, where npm
# is not installed so a Go-only contributor can still run the rest.
#
# The guard and the command must share one recipe line: each line gets its own
# shell, so a guard that `exit`s on its own line only ends that shell and make
# runs npm on the next line anyway.
#
# --if-present tolerates a workspace with no build script, but npm still aborts
# with "No workspaces found" if the globs in package.json resolve to nothing —
# the web/package.json stub is what keeps this target green.
#
# Then the bundle is copied next to the server's go:embed directive. The copy
# replaces the previous one rather than merging into it, so a file an earlier
# build emitted and this one did not is never embedded; a failed npm build stops
# make before that, leaving the previous copy in place. .gitkeep is recreated
# because the directive needs the directory to hold a file even with no bundle
# in it — it is tracked and empty, so recreating it leaves git clean. Without
# npm, whatever web/dist already holds is copied as it stands, and the recipe
# says so; with no web/dist at all, the server embeds only the placeholder and
# says so when it starts. `cp -R dir/. dest/` copies the contents, dotfiles
# included, on both BSD and GNU cp.
## build-web: build the PWA bundle and copy it where the server embeds it
build-web:
	@if command -v $(NPM) >/dev/null 2>&1; then \
	  $(NPM) run build --workspaces --if-present; \
	else \
	  echo "npm not found — skipping web build; embedding web/dist as it stands, if any"; \
	fi
	@rm -rf $(WEBUI_DIST)
	@mkdir -p $(WEBUI_DIST)
	@touch $(WEBUI_DIST)/.gitkeep
	@if [ -f web/dist/index.html ]; then \
	  cp -R web/dist/. $(WEBUI_DIST)/; \
	else \
	  echo "web/dist/index.html not found — the server will embed no web client"; \
	fi

# Builds, then fails unless the bundle actually landed next to the go:embed
# directive (#723). build-web only prints a message and carries on when the npm
# build left no web/dist/index.html, so a broken bundle would otherwise still
# produce a green build with a server that embeds no web client. CI's test job
# runs this after `make test`. The path is relative to the directory make runs
# in, so server/ci_workflow_test.go can exercise the check on its own with
# `make -o build` in a temporary directory.
## check-webui-embedded: build, then fail if the server would embed no web client
check-webui-embedded: build
	@test -f $(WEBUI_DIST)/index.html || { echo "$(WEBUI_DIST)/index.html not found: the server would embed no web client" >&2; exit 1; }

# The deployment target: a Raspberry Pi 4 running a Home Assistant add-on.
# Kept in the default toolchain rather than behind Docker so the no-cgo
# constraint is verifiable on any machine. Depends on build-web for the same
# reason `build` does — server/internal/webui embeds the bundle, so an arm64
# build without it would ship a server with no UI.
#
# build-linux-amd64 is the amd64 half of the development image (deploy/image),
# for a laptop or a server that is not a Pi; nothing ships that binary to Home
# Assistant.
#
# One static pattern rule builds both: the stem ($*) is the architecture, used
# as GOARCH and as the suffix of the binary's name. The list in front names the
# only two targets the rule applies to, so build-linux-<anything else> has no
# rule.
## build-linux-arm64: cross-compile the add-on binary for the Raspberry Pi
## build-linux-amd64: cross-compile the server for linux/amd64 (development image)
build-linux-arm64 build-linux-amd64: build-linux-%: build-web
	@mkdir -p $(BIN_DIR)
	GOOS=linux GOARCH=$* $(GO_BUILD) -o $(BINARY)-linux-$* $(SERVER_PKG)

# The add-on folder, assembled flat in bin/addon/: the manifest, the Dockerfile,
# run.sh, the jq program and the binary. It is the Docker build context for
# both addon-image and the Supervisor (addon-push copies it as it is), so the
# image is built locally from exactly what a Home Assistant host gets. Rebuilt
# from scratch each time, so a file dropped from the add-on never lingers.
# The manifest comes last, as a sub-make of addon-manifest rather than a
# prerequisite: a prerequisite would run before the rm -rf and be wiped.
## addon-context: assemble the add-on folder (build context) in bin/addon
addon-context: build-linux-arm64
	rm -rf $(BIN_DIR)/addon
	mkdir -p $(BIN_DIR)/addon
	cp deploy/addon/Dockerfile deploy/addon/run.sh deploy/addon/options-to-config.jq $(BINARY)-linux-arm64 $(BIN_DIR)/addon/
	$(MAKE) --no-print-directory BIN_DIR=$(BIN_DIR) addon-manifest

# The add-on folder's manifest: deploy/addon/config.yaml without its `image:`
# line (#776). With `image:` set the Supervisor pulls the published image and
# never builds, so a pushed folder would run the last release rather than the
# binary beside it. No prerequisite, so it can run without a build.
## addon-manifest: write the local add-on manifest (config.yaml without image:) to bin/addon
addon-manifest:
	mkdir -p $(BIN_DIR)/addon
	grep -v -e '^image:' deploy/addon/config.yaml > $(BIN_DIR)/addon/config.yaml

# The add-on image, built locally for checking it starts and serves, from the
# folder addon-context assembles; deploy/addon/README.md covers what goes into
# the image and why. Not part of `test`: it needs Docker with BuildKit (COPY
# --chmod), and its RUN steps execute arm64 binaries, so a non-arm64 host needs
# QEMU binfmt emulation even to build it. CI's addon-image job runs it on every
# push, beside `test`. The base is multi-arch, so --platform is all that selects
# its arm64 half on an amd64 runner; TestAddonImageTargetBuildsArm64 in
# server/addon_test.go fails without it (#1582).
## addon-image: build the Home Assistant add-on image (needs Docker)
addon-image: addon-context
	$(DOCKER) build --platform linux/arm64 -t $(ADDON_LOCAL_IMAGE) $(BIN_DIR)/addon

# The release guard addon-publish and addon-tag-push both run first (#776).
# TAG is the git tag being released and must be exactly v<version>, so a tag
# never publishes an image the manifest does not name. make compares the two
# itself, never a shell, because a git tag name may hold `"`, `$` or `;`, and
# reads it with $(value) so make never expands one either; the `_` brackets make
# an empty TAG unequal, and git refuses a space in a tag name. Recursive (`=`),
# so $@ names whichever target is refusing. make expands every recipe line
# before it runs the first, so a failing guard builds, tags and pushes nothing.
ADDON_RELEASE_GUARD = $(if $(and $(ADDON_VERSION),$(ADDON_IMAGE)),,$(error $@: no version or image: found in deploy/addon/config.yaml))$(if $(filter-out _v$(ADDON_VERSION)_,_$(value TAG)_),$(error $@: TAG=$(value TAG) does not match the manifest version, want TAG=v$(ADDON_VERSION)))

# Builds the add-on image and pushes it as the manifest's `image:` at its
# `version`: addon-image, then addon-tag-push, which gets TAG, and any ADDON_LOCAL_IMAGE
# override, through MAKEFLAGS.
# Needs a prior `docker login ghcr.io`. deploy/addon/README.md, "Publishing a
# release", covers the rest.
## addon-publish: build and push the add-on image to ghcr.io (TAG=v<manifest version>)
addon-publish:
	$(ADDON_RELEASE_GUARD)
	$(MAKE) --no-print-directory addon-image
	$(MAKE) --no-print-directory addon-tag-push

# The push half of addon-publish, building nothing: retags the image a prior
# `make addon-image` left as $(ADDON_LOCAL_IMAGE) and pushes it (#954).
# .github/workflows/publish-addon.yml builds in a read-only job and runs this
# in a separate packages:write job, after loading the image that job handed
# over, so npm, Vite and the Go toolchain never run beside the token (#1051).
# Needs a prior `docker login ghcr.io`. It pushes whatever $(ADDON_LOCAL_IMAGE)
# the local store holds, built from any commit, so by hand run addon-publish,
# which builds it from this checkout first.
# A version the registry already has is refused before the retag, so a re-run
# tag never replaces an image a host may be running (#955): bump `version`
# instead. An accident guard, not a control: only a successful inspect refuses,
# and any other failure falls through to the push, which uses the same
# credentials and network and reports its own error. deploy/addon/README.md,
# "Publishing a release", names the tag ruleset that is the real control.
## addon-tag-push: push an already built add-on image to ghcr.io (TAG=v<manifest version>)
addon-tag-push:
	$(ADDON_RELEASE_GUARD)
	@if $(DOCKER) manifest inspect $(ADDON_IMAGE):$(ADDON_VERSION) >/dev/null 2>&1; then \
		echo "$@: $(ADDON_IMAGE):$(ADDON_VERSION) is already published; bump version in deploy/addon/config.yaml" >&2; \
		exit 1; \
	fi
	$(DOCKER) tag $(ADDON_LOCAL_IMAGE) $(ADDON_IMAGE):$(ADDON_VERSION)
	$(DOCKER) push $(ADDON_IMAGE):$(ADDON_VERSION)

# The HOST guard every addon-push target runs first (#1073). Recursive (`=`), so
# $@ names whichever target is refusing; make expands every recipe line before
# it runs the first, so without HOST push.sh never starts. make tests HOST
# itself, never a shell, so no quoting is needed and a blank HOST is refused too.
ADDON_HOST_GUARD = $(if $(HOST),,$(error $@: set HOST, e.g. make $@ HOST=root@homeassistant.local))

# Copies the add-on onto a Home Assistant host as a local add-on, for the
# Supervisor to build there. The script assembles the add-on folder itself
# (make addon-context) before it connects, so this target has no prerequisite. HOST is required; PORT is the
# SSH add-on's port. deploy/addon/README.md covers the host-side setup.
## addon-push: copy the add-on to a Home Assistant host over scp (HOST=root@homeassistant.local)
addon-push:
	$(ADDON_HOST_GUARD)
	deploy/addon/push.sh $(HOST) $(or $(PORT),22)

# Copies the media package's linux/arm64 test binary to a Home Assistant host's
# /addons/mediaplayer-measure, so the memory-ceiling harness can run inside the
# installed add-on on the Pi itself (#742). deploy/addon/README.md, "The ffmpeg
# build", has the commands that run it there.
## addon-push-measure: copy the memory-ceiling harness to a Home Assistant host (HOST=root@homeassistant.local)
addon-push-measure:
	$(ADDON_HOST_GUARD)
	deploy/addon/push.sh --measure $(HOST) $(or $(PORT),22)

# A release install (#956): copies deploy/addon/config.yaml as it is, image:
# line included, to the host's /addons/mediaplayer so the Supervisor pulls the
# published image, and removes the build inputs a development push left there.
# Nothing is built. deploy/addon/README.md, "Install on the Pi", covers it.
## addon-push-release: install the published add-on image on a Home Assistant host (HOST=root@homeassistant.local)
addon-push-release:
	$(ADDON_HOST_GUARD)
	deploy/addon/push.sh --release $(HOST) $(or $(PORT),22)

# The development image's build context, assembled flat in bin/image/: its
# Dockerfile and one binary per platform, which the Dockerfile picks by
# TARGETARCH. Rebuilt from scratch like addon-context. Both binaries depend on
# build-web; make runs it once per invocation, so they embed the same bundle.
## image-context: assemble the development image's build context in bin/image
image-context: build-linux-arm64 build-linux-amd64
	rm -rf $(BIN_DIR)/image
	mkdir -p $(BIN_DIR)/image
	cp deploy/image/Dockerfile $(BINARY)-linux-arm64 $(BINARY)-linux-amd64 $(BIN_DIR)/image/

# The development image for linux/arm64 and linux/amd64; deploy/image/README.md
# covers what it is for. A two-platform build needs a buildx builder with the
# docker-container driver (`docker buildx create --use`), and the foreign
# platform's RUN steps need QEMU binfmt emulation. The result stays in the
# build cache: buildx cannot --load a multi-platform image into the classic
# image store, so run a single platform with --load to start a container.
# CI's image job runs it on every push, beside addon-image.
## image: build the multi-arch development image (needs Docker buildx)
image: image-context
	$(DOCKER) buildx build --platform linux/arm64,linux/amd64 -t mediaplayer:dev $(BIN_DIR)/image

# Everything a change has to pass before it is committed. fmt-check and vet are
# part of the gate rather than optional extras: a constraint nobody runs is not
# a constraint.
## test: check formatting, vet, lint and type-check, lint the contract, run the Go and web suites, reject tracked binaries
test: fmt-check vet lint-go test-server typecheck-web lint-web lint-contract test-web check-binaries

# Covers the whole module, including the repo-level checks that live at the
# module root because this is the only Go module in the tree.
#
# -count=1 disables the test cache, and it is load-bearing rather than
# defensive. Those repo-level checks read files outside the module —
# tools/generate.sh and the generated TypeScript in
# packages/api-client/src/generated. The contract is no longer one of them: it is
# opened through server/testdata/openapi.yaml, an in-module symlink the cache
# does see (#33, server/README.md).
#
# The cache does track files a test opens at runtime, so the flag looks
# redundant until you know the exception: `go test` deliberately drops any
# opened path that lies outside the *module* root from the cache key, and caches
# the result anyway. Both files are above server/. A fixture inside the module
# but outside the package directory would still invalidate correctly — it is the
# module boundary that matters, not the package one. Verified rather than
# assumed: breaking the contract and re-running reports `ok (cached)`, and keeps
# reporting it until an unrelated Go change happens to evict the entry.
#
# It disables caching for the whole suite, not just those two checks — most of
# it still runs in well under a second, and the one scenario that does not
# (internal/scanner's own proof that a walk genuinely stops at its own size
# bound, rather than merely asserting the arithmetic that is supposed to make
# it stop) is not worth a special case just to get its result cached. Note
# this only fixes `make test`: a bare `go test ./...` still caches, so an edit
# to generate.sh or the generated TypeScript verified that way can report a
# stale pass.
## test-server: run the Go test suite
test-server:
	$(GO) test -C $(SERVER_DIR) -count=1 ./...

# Host-only: -race needs cgo, which the top-of-file override forces off for
# every other target. That override wins over a command-line reassignment
# (`make CGO_ENABLED=1 test-race` would still get 0), but a plain shell-level
# prefix on this one recipe line overrides the inherited exported value for
# just that command, so this stays the one place cgo is opted back in.
# Deliberately kept out of the `test` gate and the default CGO_ENABLED=0 above
# it: the Pi target never runs -race, and `test` must keep passing on a
# cgo-less cross-compiler.
## test-race: run the Go test suite with the race detector (host-only, needs cgo)
test-race:
# cgo also means a host C toolchain (Xcode CLT on macOS); unlike the npm-guarded
# targets this fails loudly rather than skipping.
# -count=1 is load-bearing here for test-server's reason and for one of its own:
# the detector only reports races it observes, so a cached green run proves nothing.
# -timeout 45m: the scanner package's cap-sized fixtures (200,000-entry walks,
# pruned-byte floods) run several times slower under the detector and take the
# package past go test's 10m default; test-server keeps that default as its guard.
# They also take turns on one slot (serializeHeavyFixture), so the package's wall
# time is their sum: 20-28 minutes on a hosted runner by December 2026, which
# crossed the 30m this was set to before.
	CGO_ENABLED=1 $(GO) test -C $(SERVER_DIR) -race -count=1 -timeout 45m ./...

# The media tests that need uid 0 (#1162): the child-uid, readability and
# descriptor-confirmation scenarios skip themselves for any other user, and CI
# runs as the non-root `runner`, so `make test` never exercised them there.
# `go test -exec sudo` compiles the test binary as the invoking user, so the
# build cache and module cache stay that user's, and runs only the binary as
# root, from the package directory like a plain `go test`. Linux-only in effect:
# the guards skip everywhere else, and the sudo prompt makes it a host target,
# kept out of `test`. Tests that skip under root (permission-denied cases)
# skip here and run in `make test`, so the two runs cover each other.
## test-root: run the internal/media tests as root so the root-only cases run (linux, needs sudo)
test-root:
	$(GO) test -C $(SERVER_DIR) -exec sudo -count=1 ./internal/media

# Plays a title from the development container in headless Google Chrome
# (#902): builds the image for this machine's platform, generates a clip with
# its ffmpeg, starts it through compose, pairs, and asserts the <video>
# element's currentTime advances. The logic lives in a script, as check-binaries'
# does, so it can use pipefail and an EXIT trap; web/e2e/README.md describes the
# browser half.
# Kept out of `test` because it needs Docker and Chrome; CI's playback job runs
# it on every push. image-context because compose builds from bin/image.
## test-playback: play a scanned clip from the dev container in headless Chrome (needs Docker, Chrome)
test-playback: image-context
	@bash tools/playback-check.sh

# The gate for the generated TypeScript. `make generate` can rewrite
# packages/api-client/src/generated/schema.ts into something that does not
# compile, and nothing else would notice: test-web only fans out to `test`
# scripts, and that package deliberately defines none so a contributor without
# npm still gets a green `make test`.
#
# Guarded on node_modules rather than on npm alone, which is the difference from
# test-web below: the script exists in package.json, so --if-present would run it
# and fail on a missing tsc rather than skip. Same check tools/generate.sh makes,
# for the same reason — npm workspaces hoist the devDependency to the root bin.
#
# Skipping when the toolchain is absent keeps `make test` honest for a Go-only
# contributor. It also means the gate silently does nothing on a machine that has
# never run `npm ci`, which is why it says which of the two it did.
## typecheck-web: type-check the npm workspaces, including the generated client
typecheck-web:
	@if [ -x node_modules/.bin/tsc ]; then \
	  $(NPM) run typecheck --workspaces --if-present; \
	else \
	  echo "node_modules not installed — skipping web type-check (run 'npm ci')"; \
	fi

# ESLint and the Prettier check over every workspace that defines a lint script
# (web/ and packages/api-client; one root eslint.config.mjs and .prettierrc.json
# serve both). Guarded on node_modules for typecheck-web's reason: the scripts
# exist, so --if-present would run them and fail on a missing eslint rather
# than skip. A Prettier failure is fixed with `npm run format`.
## lint-web: lint and format-check the npm workspaces
lint-web:
	@if [ -x node_modules/.bin/eslint ]; then \
	  $(NPM) run lint --workspaces --if-present; \
	else \
	  echo "node_modules not installed — skipping web lint (run 'npm ci')"; \
	fi

# Structural validation of contracts/openapi.yaml: Redocly's `recommended`
# ruleset checks that the document is valid OpenAPI and that its references
# resolve. server/contract_test.go covers what a linter cannot — the
# repository's own per-operation conventions — and leaves structure to this
# target. --extends is spelled out rather than left to Redocly's default so a
# CLI release that changes the default cannot quietly change the gate; the CLI
# itself is pinned in the root package.json. Warnings print but do not fail;
# only errors do.
#
# By default the CLI reports usage telemetry and checks the registry for a
# newer release on every run. REDOCLY_TELEMETRY=off and
# REDOCLY_SUPPRESS_UPDATE_NOTICE=true turn both off, so the gate sends nothing
# anywhere and works offline like the rest of `make test` — for as long as the
# contract has no remote $ref, which the linter would fetch.
#
# Guarded on node_modules for typecheck-web's reason: @redocly/cli is a root
# devDependency, so without `npm ci` there is nothing to run, and the target
# says it skipped rather than reading as a clean lint. The guard and message
# name the CLI rather than node_modules: a node_modules installed before the
# CLI joined package.json takes this branch too, until `npm ci` runs again.
## lint-contract: lint contracts/openapi.yaml with Redocly
lint-contract:
	@if [ -x node_modules/.bin/redocly ]; then \
	  REDOCLY_TELEMETRY=off REDOCLY_SUPPRESS_UPDATE_NOTICE=true \
	    node_modules/.bin/redocly lint --extends=recommended contracts/openapi.yaml; \
	else \
	  echo "@redocly/cli not installed — skipping contract lint (run 'npm ci')"; \
	fi

# Runs every workspace that defines a test script; see build-web for why the
# guard and the command share a line, and why web/package.json has to exist.
## test-web: run the npm workspace test suites
test-web:
	@if command -v $(NPM) >/dev/null 2>&1; then \
	  $(NPM) run test --workspaces --if-present; \
	else \
	  echo "npm not found — skipping web tests"; \
	fi

# The component workshop: Storybook's dev server on 127.0.0.1:6006, for checking
# a component by eye in each of its states. Runs until interrupted, so it is in
# neither `build` nor `test`. Needs `npm ci` to have run, since storybook is a
# web devDependency. Fails rather than skips without npm or node_modules, since
# there is nothing useful to do instead. Its static build (`npm -w web run
# build-storybook`) lands in web/storybook-static, which build-web never copies
# into the embedded bundle.
## storybook-web: serve the component workshop on 127.0.0.1:6006
storybook-web:
	$(NPM) -w web run storybook

# Every Storybook story as a test in headless Chromium (#647): each story is
# rendered, its play function run, and the a11y addon fails it on any axe
# violation (`a11y.test: "error"`). web/vitest.storybook.config.ts keeps this
# out of web/vite.config.ts, so `make test` and `npm -w web run test` never
# need a browser; CI's stories job runs it on every push. Needs Playwright's
# Chromium once per machine: `npm -w web exec -- playwright install chromium`
# (web/.storybook/README.md). Fails rather than skips, like storybook-web.
## test-stories: run every Storybook story as a browser test with a11y checks (needs Chromium)
test-stories:
	$(NPM) -w web run test:stories

# The Claude Code hooks under .claude/hooks are guards on what the agent may run;
# a guard that silently stopped guarding is worse than none, so they have a
# table-driven suite of their own (.claude/hooks/test/cases.jsonl, one JSON case
# per line naming a hook, a tool input and the decision it must produce). Kept
# out of the `test` gate because it needs jq and perl rather than the Go or npm
# toolchain, and because the hooks are not shipped.
## test-hooks: run the Claude Code hook cases in .claude/hooks/test
test-hooks:
	@bash .claude/hooks/test/run-cases.sh

# .gitignore only helps for the paths it anticipates, so this checks what git
# actually tracks. The logic lives in a script rather than a recipe so it can
# use pipefail and a real exit status, the same way `generate` does.
## check-binaries: fail if git tracks a compiled binary or a base64 payload in a text file
check-binaries:
	@bash tools/check-binaries.sh

# The only target that rewrites tracked files; every other quality target is
# read-only.
## fmt: rewrite the Go sources in canonical format
fmt:
	$(GOFMT) -w $(SERVER_DIR)

# The counterpart to fmt, for the commit gate: -w rewrites and always succeeds,
# -l only lists, so this is the form that can fail a build.
## fmt-check: fail if any Go source is not in canonical format
fmt-check:
	@unformatted=$$($(GOFMT) -l $(SERVER_DIR)); \
	if [ -n "$$unformatted" ]; then \
	  echo "not gofmt-clean — run 'make fmt':"; \
	  echo "$$unformatted"; \
	  exit 1; \
	fi

# The read-only counterpart to fmt, and part of the `test` gate.
## vet: run the Go static checks
vet:
	$(GO) vet -C $(SERVER_DIR) ./...

# golangci-lint with the checked-in .golangci.yml, which it finds by searching
# upward from server/. It runs as a Go tool from server/golangci-lint.mod rather
# than from PATH, so every machine and CI lint with the same pinned release
# and nobody installs anything; the first run downloads and builds it. The pin
# lives in its own modfile, not go.mod, so the linter's ~200 modules never
# enter the server's build list. Never skips, unlike lint-web: the Go
# toolchain it needs is the one vet already requires. Part of the `test` gate.
## lint-go: run golangci-lint over the Go server
lint-go:
	$(GO) -C $(SERVER_DIR) tool -modfile=golangci-lint.mod golangci-lint run ./...

# Checks every dependency against the public advisory databases: npm audit over
# the root lockfile (which covers every workspace, so no --workspaces), failing
# on moderate, high or critical advisories in dev tooling too (#1022; a dev
# advisory is cleared with a root override, as #912 did), then govulncheck over
# the server module,
# which only reports vulnerable code the server actually calls. govulncheck
# runs as a Go tool pinned in server/govulncheck.mod, for lint-go's reasons.
# The root .npmrc's audit=false only quiets the summary `npm install` prints;
# it does not touch the `npm audit` command.
#
# Deliberately not part of `test`. Both checks query a database over the
# network, so `make test` would stop working offline, and both can turn red
# overnight when an advisory is published against code nobody changed — a gate
# that fails every unrelated branch at once. Instead CI runs this target on a
# weekly schedule and on demand (.github/workflows/audit.yml), where a new
# advisory is reported without blocking merges. Unlike the npm-guarded test
# targets it never skips: it is only ever run on purpose, and a skip would
# read as a clean audit.
#
# Both checks share one recipe line so a failing npm audit does not stop make
# before govulncheck reports too: each records its failure and the line exits
# non-zero if either one failed. Separate lines would hide every Go advisory
# for as long as an npm one stays open.
## audit: check npm and Go dependencies for known vulnerabilities (needs network)
audit:
	@failed=0; \
	$(NPM) audit --audit-level=moderate || failed=1; \
	$(GO) -C $(SERVER_DIR) tool -modfile=govulncheck.mod govulncheck ./... || failed=1; \
	exit $$failed

# Edits go.mod and go.sum and may reach the network to do it, which is why it
# is not part of `test`.
## tidy: reconcile server/go.mod and go.sum with the imports in the tree
tidy:
	$(GO) mod tidy -C $(SERVER_DIR)

# Runs from source rather than from bin/, so there is nothing to rebuild first.
## run: start the server from source
run:
	$(GO) run -C $(SERVER_DIR) $(SERVER_PKG)

# Removes build output only. Generated clients are committed and survive.
# web/dist is Vite's output and internal/webui/dist the copy go:embed reads;
# web/storybook-static is the workshop build, which nothing ever embeds. Any of
# them may be missing, which rm -rf tolerates. The tracked .gitkeep is put back,
# so the tree stays clean and the server still compiles against the placeholder.
## clean: remove build output
clean:
	rm -rf $(BIN_DIR) web/dist web/storybook-static $(WEBUI_DIST)
	mkdir -p $(WEBUI_DIST)
	touch $(WEBUI_DIST)/.gitkeep
