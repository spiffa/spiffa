# Builds spiffa: the page, the checks, then the release binary.
#
#   make            the page, the checks, then the release binary in dist/
#   make page       builds the page in page/ and copies it into web/dist/;
#                   a warning in the build fails it
#   make derive     installs the pinned tools in derive/ with npm ci, only
#                   when its package.json or package-lock.json changed
#   make check      the leak scan, vet-cross, the page, the thumbnail tools, the
#                   tests of tools/ and the page's unit tests, then gofmt, go
#                   vet and the tests under -race, which require the page just
#                   built to be the one embedded, and node, git, ffmpeg and
#                   ffprobe
#   make leaks      the leak scan (tools/leak-scan.mjs): home paths, private
#                   addresses, tunnel hosts, tokens, emails, plan ids, one
#                   kind of project's words (scenes stay generic) and,
#                   from SPIFFA_LEAK_NAMES, private names
#   make vet-cross  go vet of the code and its tests as Windows, macOS and
#                   Linux on arm64 compile them
#   make release    the page, then the binary of this machine,
#                   dist/spiffa-<os>-<arch>, such as dist/spiffa-linux-amd64;
#                   on Linux, when spiffa install's unit runs that file
#                   (~/.local/bin/spiffa links to it), it restarts
#                   spiffa.service on the new build if it is running
#   make binary     that binary alone, built into a temporary file beside it
#                   and renamed over it: a build that fails leaves the old
#                   file, which the links name, as it was
#   make dist       the spiffa that the installers for macOS and Windows carry,
#                   one file in dist/ for each of TARGETS, with the page that is
#                   built; it leaves every other file there as it is
#   make release-check
#                   rehearses a release as far as this machine can: whether
#                   VERSION can be released from this checkout, its notes, the
#                   tests of tools/release, then make dist and what its binaries
#                   hold. It asks GitHub nothing and changes nothing there
#
# The page is an npm project (run npm ci in page/ once); its build writes
# public/index.html and public/dist. Without a build in web/dist the binary
# serves web/placeholder.html.

VERSION  ?= 0.3.0
PAGE_DIR := page
# this machine, as Go names it: linux-amd64, darwin-arm64 ...
HOST     := $(shell printf '%s-%s' $$(go env GOHOSTOS GOHOSTARCH))
EXE      := $(if $(filter windows-%,$(HOST)),.exe)
RELEASE  := dist/spiffa-$(HOST)$(EXE)
# what make dist builds. There is none for Linux, where people build spiffa
# from source with make release
TARGETS  := darwin/amd64 darwin/arm64 windows/amd64
# the program spiffa install's unit, spiffa.service, runs
INSTALLED = $(HOME)/.local/bin/spiffa
LDFLAGS := -s -w -X main.version=$(VERSION)
BUILD    := CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)"
export GOFLAGS := -buildvcs=false

.PHONY: all page derive leaks vet-cross check release binary dist restart-unit clean notes release-check

all: check release

page:
	@out=$$(cd $(PAGE_DIR) && npm run build 2>&1); status=$$?; printf '%s\n' "$$out"; \
		test $$status -eq 0 || exit $$status; \
		if printf '%s\n' "$$out" | grep -vE '^(npm notice run |> )' | grep -qiE '\bwarn(ing)?\b'; then echo "the page build has warnings"; exit 1; fi
	@test -f $(PAGE_DIR)/public/index.html && test -d $(PAGE_DIR)/public/dist || { echo "the build wrote no public/index.html and public/dist"; exit 1; }
	find web/dist -mindepth 1 -maxdepth 1 ! -name .gitkeep -exec rm -rf {} +
	cp -R $(PAGE_DIR)/public/dist/. web/dist/
	cp $(PAGE_DIR)/public/index.html web/dist/index.html

derive: derive/node_modules/.package-lock.json

# npm ci writes node_modules/.package-lock.json last, so this file's time
# says when the tools were installed
derive/node_modules/.package-lock.json: derive/package-lock.json derive/package.json
	cd derive && npm ci

leaks:
	@node tools/leak-scan.mjs

# no release builds linux/arm64, so this is the one check that the build from
# source people make there compiles. The tag takes the test of a built binary
# along (internal/smoketest), which make check does not run
vet-cross:
	GOOS=windows GOARCH=amd64 go vet -tags smoke ./...
	GOOS=darwin GOARCH=arm64 go vet -tags smoke ./...
	GOOS=linux GOARCH=arm64 go vet -tags smoke ./...

check: leaks vet-cross page derive/node_modules/.package-lock.json
	node --test tools/*.test.mjs
	node --test $(PAGE_DIR)/tests/*.test.mjs
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "gofmt: the files above need formatting"; exit 1; }
	go vet -tags smoke ./...
	SPIFFA_REQUIRE_BUILD=1 SPIFFA_REQUIRE_TOOLS=1 go test -race -timeout 40m ./...

release: page
	@$(MAKE) --no-print-directory binary
	@du -h $(RELEASE)
	@$(MAKE) --no-print-directory restart-unit

# ~/.local/bin/spiffa and spiffa.service run $(RELEASE): it is replaced by a
# rename, never removed first, and dist/ is never deleted, so the old build
# runs on until the new one is whole (a running server keeps its file)
binary:
	@mkdir -p $(dir $(RELEASE))
	@tmp=$(dir $(RELEASE)).$(notdir $(RELEASE)).$$$$; \
	echo "building $(RELEASE) ($(VERSION)) in $$tmp"; \
	if GOOS=$(firstword $(subst -, ,$(HOST))) GOARCH=$(lastword $(subst -, ,$(HOST))) $(BUILD) -o "$$tmp" . && chmod 755 "$$tmp"; then mv -f "$$tmp" $(RELEASE); \
	else status=$$?; rm -f "$$tmp"; exit $$status; fi

# what the page is built from
PAGE_SOURCES := $(PAGE_DIR)/src $(PAGE_DIR)/public/index.html $(PAGE_DIR)/package.json $(PAGE_DIR)/package-lock.json

# each target is built as binary builds this machine's, with a page that is not
# older than its sources: people get these binaries
dist:
	@test -f web/dist/index.html || { echo "make dist: there is no page in web/dist to build in: run make page first"; exit 1; }
	@newer=$$(find $(wildcard $(PAGE_SOURCES)) -type f -newer web/dist/index.html | head -n 1); \
	test -z "$$newer" || { echo "make dist: the page in web/dist is older than $$newer: run make page first"; exit 1; }
	@set -e; for target in $(TARGETS); do \
		$(MAKE) --no-print-directory binary HOST="$${target%/*}-$${target#*/}"; \
	done

# a server spiffa.service runs from the file just rebuilt runs the old build
# until it restarts; try-restart leaves a unit that is not running stopped.
# Only Linux has units, and not every Linux
restart-unit:
	@test "$$(uname -s)" = Linux && command -v systemctl >/dev/null || exit 0; \
	built=$$(readlink -e "$(RELEASE)") || exit 0; \
	if [ "$$(readlink -e "$(INSTALLED)")" = "$$built" ]; then \
		systemctl --user try-restart spiffa.service && echo "spiffa.service runs $(RELEASE): restarted on this build if it was running"; \
	fi

clean:
	rm -rf dist

# make version prints the version this checkout builds
.PHONY: version
version:
	@echo $(VERSION)

# make cloudflared-pin asks GitHub whether the cloudflared that Spiffa downloads
# for a quick tunnel (internal/cloudflared/pin.go) is what its release says, and
# whether a newer one is out; with DOWNLOAD=1 it also downloads its files, about
# 180 MB, and checks them. It needs the network, so it is no part of make check:
# run it before a release, as Cloudflare supports one of its own for a year only
.PHONY: cloudflared-pin
cloudflared-pin:
	@go run ./tools/cloudflared $(if $(DOWNLOAD),-download)

# the release notes of $(VERSION): CHANGELOG.md's "## $(VERSION)" section, its
# relative links made absolute into the repository at the tag v$(VERSION)
notes:
	go run ./tools/release notes $(VERSION)

# the steps of .github/workflows/release.yml that need neither GitHub nor
# another system, in the workflow's order
release-check: page
	go run ./tools/release preflight --version $(VERSION)
	go run ./tools/release notes $(VERSION)
	go test ./tools/release/
	@$(MAKE) --no-print-directory dist
	go run ./tools/release verify --version $(VERSION) --cli dist

# ---- the website
#   make site-deps     installs the site's pinned tools in site/ with npm ci, only
#                      when its package.json or package-lock.json changed
#   make site          the site's pages from the repo's Markdown (site/sync.mjs),
#                      then the Starlight build into site/dist, ready for GitHub
#                      Pages with a manifest of its sources (site/finish.mjs)
#   make site-check    builds the site, then finds in it what the build does not:
#                      addresses without the base path, leaks, the demo clips'
#                      limits, stray copies of the site's address (site/check.mjs)
#   make site-preview  serves site/dist at http://127.0.0.1:4321/ until
#                      stopped, in the foreground (Astro would move it into the
#                      background when an agent runs it)
#   make site-shots    pictures of the built site's main pages, at a desktop's
#                      and a phone's width in both themes, into site/.preview,
#                      and what is wrong with the pages in them
#                      (site/preview.mjs); needs make derive
#   make site-publish [PUBLISH=ID]
#                      after site-check, commits the site to the gh-pages branch
#                      here and prints its id; with the id, pushes that commit
#                      (site/publish.mjs)
#   make site-status [LIVE=1]
#                      whether the published site is what HEAD would publish, and
#                      what changed; LIVE=1 asks the live address too. It fails
#                      when the site is stale or was never published
#                      (site/status.mjs)
.PHONY: site-deps site site-check site-preview site-shots site-publish site-status

site-deps: site/node_modules/.package-lock.json

site/node_modules/.package-lock.json: site/package.json site/package-lock.json
	cd site && npm ci

# Astro's telemetry stays off: the site is built on this machine and sends nothing
site: site-deps
	node site/sync.mjs
	cd site && ASTRO_TELEMETRY_DISABLED=1 npx astro build
	node site/finish.mjs

site-check: site
	node site/check.mjs

site-shots: site
	node site/preview.mjs

site-publish: site-check
	node site/publish.mjs $(if $(PUBLISH),--push $(PUBLISH))

site-status: site-deps
	@node site/status.mjs $(if $(LIVE),--live)

site-preview:
	cd site && ASTRO_TELEMETRY_DISABLED=1 ASTRO_PREVIEW_BACKGROUND=0 npx astro preview --host 127.0.0.1 --port 4321
