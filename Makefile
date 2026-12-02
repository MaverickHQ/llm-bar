# llm-bar's everyday commands. `make help` lists them.
#
# The firmware targets load ESP-IDF 5.5.6 from IDF_EXPORT, the kit v0.2.2's (phase 3's decision 13),
# with its tools from IDF_TOOLS_PATH: ~/.espressif-v5.5.6 where that folder exists, as on a Mac
# that keeps v5.5.5 beside it, or ESP-IDF's default ~/.espressif.
# Nothing here flashes a board, erases flash or reaches the network, except `security`
# (govulncheck reads vuln.go.dev) and `tools`.

IDF_EXPORT ?= $(HOME)/esp/v5.5.6/esp-idf/export.sh
IDF_TOOLS_PATH ?= $(if $(wildcard $(HOME)/.espressif-v5.5.6),$(HOME)/.espressif-v5.5.6,$(HOME)/.espressif)
export IDF_TOOLS_PATH
IDF        := . "$(IDF_EXPORT)" >/dev/null &&
GOBIN      ?= $(HOME)/go/bin
VALVUR     ?= uvx --from valvur==1.3.1 valvur

.DEFAULT_GOAL := help
.PHONY: help build check vet test host-test emu e2e board-build board-size image-check \
        gate lint security tools media clean-emu dist

help: ## List the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z0-9-]+:.*## / {printf "  %-12s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the host binary to build/llm-bar
	go build -o build/llm-bar ./cmd/llm-bar

# make dist's options: DIST_OUT is where the archive goes; DIST_FIRMWARE, an ESP-IDF build directory
# to take the firmware from instead of building it with idf.py into build/dist-firmware (e2e's
# TestArchive gives a fixture one).
DIST_OUT      ?= dist
DIST_FIRMWARE ?=

dist: ## The archive, dist/llm-bar-<version>-darwin-arm64.tar.gz and its sha256 (phase 3's D50); never uploaded
	go run ./tools/dist -out "$(DIST_OUT)" $(if $(DIST_FIRMWARE),-firmware "$(DIST_FIRMWARE)",-idf-export "$(IDF_EXPORT)")

check: vet test host-test ## The everyday check: vet, the Go tests, the firmware's host tests

vet: ## go vet over the host
	go vet ./...

test: ## The Go tests: temp HOME, fixturesrv and fakellm; no network, no board
	go test ./...

host-test: ## The firmware's app core under Unity on the host (S1-9)
	$(IDF) device/test_host/run.sh

emu: ## Build the firmware for the kit's emulator
	$(IDF) lcd349 build -C device

e2e: emu ## The firmware in the emulator end to end, against the goldens (S1-10)
	LLMBAR_EMUTEST=1 go test -count=1 -timeout 30m ./e2e/... ./device/tests/...

board-build: ## Build the board image (no flash); it must fit the 1.5 MB app partition
	$(IDF) idf.py -C device set-target esp32s3 build

board-size: ## The board image's size by component
	$(IDF) idf.py -C device size

image-check: ## No credential in the board image (N6)
	go run ./tools/imagecheck

gate: check e2e board-build image-check ## Everything the phase gate runs that doesn't need the board

lint: ## staticcheck and shellcheck
	$(GOBIN)/staticcheck ./...
	git ls-files '*.sh' | xargs shellcheck -x

security: ## govulncheck, then a valvur scan (results in .security-scan/, never committed)
	$(GOBIN)/govulncheck ./...
	$(VALVUR) scan --sbom .

tools: ## Install the analysis tools into GOBIN (checked by hand: Go team's, BSD-3; MIT)
	GOBIN=$(GOBIN) go install golang.org/x/vuln/cmd/govulncheck@v1.9.0
	GOBIN=$(GOBIN) go install honnef.co/go/tools/cmd/staticcheck@v0.8.2

media: ## The README's images, from the goldens (Pillow, macOS's fonts)
	python3 tools/media/compose.py

clean-emu: ## Remove the emulator's build tree, so the next build takes sdkconfig.defaults afresh
	rm -rf device/build-emu
