# cv gate (cvfile) is the only definition of green. The bullseye target
# exists solely so tools that call `make bullseye` (the bullseye/cv
# convergence hook) get the same oracle; never add a second gate recipe
# here (ENT-001).
#
# verify-release is not a gate: it checks the INSTALLED release on Colossus
# (Homebrew vellum + LaunchAgent vellum-view-release) after `brew upgrade
# vellum`. Override the expected version with VERSION=x.y.z (default: the
# latest git tag).
.PHONY: bullseye verify-release

# macOS: cgo and the viewer applet use Apple's clang unless CC is set
# (Homebrew llvm's clang can target an SDK the Command Line Tools lack).
ifeq ($(shell uname -s),Darwin)
ifeq ($(origin CC),default)
CC = /usr/bin/clang
endif
export CC
endif

bullseye:
	cv bullseye

verify-release:
	./scripts/verify-release.sh $(VERSION)

# Requires Playwright and Chrome; exercises the live viewer on an isolated port.
.PHONY: test-table-headers test-table-layout test-chrome test-editor test-t3 test-svg-fit test-raster-fit test-checklist

# The journeys below run a serve-view of their own. It must not advertise
# itself to a T3 Code running on this machine. The check fails the target
# when that server writes the user's served-folder list.
NO_T3 = VELLUM_T3_ADDR=off
ROOTS_CHECK = ./scripts/served-folder-list-check.sh
JOURNEY_BUILD_DIR ?= /tmp

test-table-headers:
	go build -o "$(JOURNEY_BUILD_DIR)/vellum-table-journey" ./cmd/vellum
	$(NO_T3) NODE_PATH=editor/node_modules VELLUM_BINARY="$(JOURNEY_BUILD_DIR)/vellum-table-journey" $(ROOTS_CHECK) node scripts/table-header-journey.cjs

# Requires `npm ci` in editor/, Chrome, and Playwright's Firefox
# (`cd editor && npx playwright install firefox`). Firefox is the browser
# that shows a table pushing the page into sideways scroll.
test-table-layout:
	go build -o "$(JOURNEY_BUILD_DIR)/vellum-table-layout-journey" ./cmd/vellum
	$(NO_T3) VELLUM_BINARY="$(JOURNEY_BUILD_DIR)/vellum-table-layout-journey" $(ROOTS_CHECK) node scripts/table-layout-journey.cjs

# Requires `npm ci` in editor/, Chrome, Playwright's Firefox, and mmdc. SVG
# images and diagrams are drawn as wide as the room allows and no larger
# than their text warrants; a cached diagram's placeholder holds its box.
test-svg-fit:
	go build -o "$(JOURNEY_BUILD_DIR)/vellum-svg-fit-journey" ./cmd/vellum
	$(NO_T3) VELLUM_BINARY="$(JOURNEY_BUILD_DIR)/vellum-svg-fit-journey" $(ROOTS_CHECK) node scripts/svg-fit-journey.cjs

# Requires `npm ci` in editor/, Chrome, and Playwright's Firefox. Checklists
# through the remote reader at phone width: a ticked item moves to a Done
# section and back, in file order, with write-back on (the file changes by
# markers only) and off (ticks stay in the browser).
test-checklist:
	go build -o "$(JOURNEY_BUILD_DIR)/vellum-checklist-journey" ./cmd/vellum
	$(NO_T3) VELLUM_BINARY="$(JOURNEY_BUILD_DIR)/vellum-checklist-journey" $(ROOTS_CHECK) node scripts/checklist-journey.cjs

# Requires `npm ci` in editor/, Chrome, and Playwright's Firefox. A standalone
# screenshot grows until its text is readable, and no further than 2:1 or the
# room; a photo does not. OCR is macOS Vision.
test-raster-fit:
	go build -o "$(JOURNEY_BUILD_DIR)/vellum-raster-fit-journey" ./cmd/vellum
	go build -o "$(JOURNEY_BUILD_DIR)/rasterpng" ./internal/rasterfit/cmd/rasterpng
	$(NO_T3) VELLUM_BINARY="$(JOURNEY_BUILD_DIR)/vellum-raster-fit-journey" RASTERPNG="$(JOURNEY_BUILD_DIR)/rasterpng" $(ROOTS_CHECK) node scripts/raster-fit-journey.cjs

# Requires Chrome, mmdc and, in editor/, `npm ci` and
# `npx playwright install firefox webkit`. WebKit runs the reader journey.
# The viewer's chrome in a real browser: the bar's name and title, the contents
# panel's section tracking and narrow-window drawer, themes, dark diagrams,
# the homepage link.
# VELLUM_JOURNEY_ONLY=drift runs just the rewrite checks from the same file.
test-chrome:
	node --check scripts/viewer-chrome-journey.cjs
	go build -o "$(JOURNEY_BUILD_DIR)/vellum-chrome-journey" ./cmd/vellum
	$(NO_T3) VELLUM_BINARY="$(JOURNEY_BUILD_DIR)/vellum-chrome-journey" $(ROOTS_CHECK) node scripts/viewer-chrome-journey.cjs

# Requires `npm ci` in editor/ (Playwright), Chrome, and node with katex and
# mmdc. Opens hostile documents in the viewer and checks nothing they carry
# runs, that the CSP refuses injected script on its own, and that the
# viewer's own features (theme, math, diagrams, editor) still work.
.PHONY: test-viewer-security
test-viewer-security:
	go build -o "$(JOURNEY_BUILD_DIR)/vellum-security-journey" ./cmd/vellum
	$(NO_T3) NODE_PATH=editor/node_modules VELLUM_BINARY="$(JOURNEY_BUILD_DIR)/vellum-security-journey" $(ROOTS_CHECK) node scripts/viewer-security-journey.cjs

# Requires `npm ci` in editor/, Chrome, Playwright's Firefox, and node with
# katex and mmdc. The viewer as T3 Code shows it: in a sandboxed frame,
# through a gateway that applies the rules of T3's plugin gateway.
test-t3:
	go build -o "$(JOURNEY_BUILD_DIR)/vellum-t3-journey" ./cmd/vellum
	VELLUM_BINARY="$(JOURNEY_BUILD_DIR)/vellum-t3-journey" $(ROOTS_CHECK) node scripts/viewer-t3-journey.cjs

# Requires `npm ci` in editor/ and Chrome; drives the source editor end to
# end (open, save, outside edits, conflict, close, theme, layout, offline).
# Rebuilds the embedded bundle first, so the journey never tests a stale one;
# commit viewer/editor/ when it changes.
test-editor:
	cd editor && npm run build
	go build -o "$(JOURNEY_BUILD_DIR)/vellum-editor-journey" ./cmd/vellum
	$(NO_T3) VELLUM_BINARY="$(JOURNEY_BUILD_DIR)/vellum-editor-journey" $(ROOTS_CHECK) node editor/journey.cjs
