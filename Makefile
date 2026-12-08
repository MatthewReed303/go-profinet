# HELP
# This will output the help for each task
# thanks to https://marmelab.com/blog/2016/02/29/auto-documented-makefile.html

.DEFAULT_GOAL := help

.PHONY: gsdml-corpus gsdml-schemas gsdml-schemas-verify gsdml-differential gsdml-generate gsdml-generate-check gsdml-schemas-check help all build examples fmt fmt-check lint lint-ci vet vuln test test-e2e coverage cover coverage-check bench fuzz check clean release-notes-check generate generate-check coverpkg-check l2-test interop interop-images test-interop interop-matrix cross e2e docs-check

help: ## This help
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z0-9_-]+:.*?## / {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# Parent otfabric/go.work does not list this module; isolate toolchain commands.
export GOWORK := off

# docsync release of docs-check (DOC-008).
DOCSYNC_VERSION := v0.4.0

# CI formats and lints with the Go version from go.mod, not with the toolchain installed here.
GO_MOD_VERSION := $(shell sed -nE 's/^go ([0-9]+\.[0-9]+).*/\1/p' go.mod | head -n1)
GOFMT_CI = $(shell GOTOOLCHAIN=go$(GO_MOD_VERSION).0 go env GOROOT)/bin/gofmt

BIN_DIR := bin
# Packages whose tests run by default (examples are run by make examples).
TEST_PKGS := $(shell go list ./... | grep -v '/examples')
# Packages whose coverage counts, including what the e2e suite exercises.
# The raw-socket backends (l2/afpacket, l2/bpf, l2/npcap) need privileges
# and a platform: make l2-test and the L2 workflow measure them.
COVER_PKGS := $(shell go list ./... | grep -v '/examples' | grep -v '/internal/cmd' | grep -v '/interop' | grep -v '/e2e' | grep -v '/l2/afpacket' | grep -v '/l2/bpf' | grep -v '/l2/npcap' | paste -sd, -)
# The minimum total statement coverage (make coverage-check, CI).
COVER_MIN := 90
# Per-package floor (TEST-012); needs the -coverpkg coverage.out of `make coverage`.
COVER_PKG_MIN := 85

all: build ## Default target: build the examples

build: ## Build the examples into ./bin
	@mkdir -p $(BIN_DIR)
	@for dir in examples/*/; do \
		name="$$(basename "$$dir")"; \
		go build -o "$(BIN_DIR)/example-$$name" "./$$dir"; \
	done

# The self-contained examples: each starts both sides on a virtual network and exits by itself.
RUN_EXAMPLES := quickstart discovery hello alarms gsdml records topology chaos gsdmlimport gsdx gsdmltyped observability mrp

examples: ## Run the self-contained examples (each must exit successfully)
	@for e in $(RUN_EXAMPLES); do \
		echo "Running example $$e"; \
		go run ./examples/$$e >/dev/null || { echo "example $$e failed"; exit 1; }; \
	done

fmt: ## Format Go code with the gofmt of the Go version in go.mod (what CI uses)
	@$(GOFMT_CI) -w .

fmt-check: ## Fail if the go.mod-version gofmt or the local gofmt would change any file
	@ci="$$($(GOFMT_CI) -l .)"; loc="$$(gofmt -l .)"; \
	if [ -n "$$ci$$loc" ]; then \
		[ -z "$$ci" ] || { echo "Not formatted for gofmt go$(GO_MOD_VERSION) (CI):"; echo "$$ci"; }; \
		[ -z "$$loc" ] || { echo "Not formatted for the local gofmt:"; echo "$$loc"; }; \
		exit 1; \
	fi

lint: ## Run staticcheck
	@staticcheck ./...

lint-ci: ## Run golangci-lint (see .golangci.yml)
	@golangci-lint run ./...

vet: ## Run go vet on every supported OS (the raw-socket backends are per OS)
	@for os in linux darwin windows freebsd; do GOOS=$$os go vet ./... || exit 1; done

vuln: ## Run govulncheck
	@govulncheck ./...

test: ## Run the tests with the race detector
	@go test -count=1 -race $(TEST_PKGS)

test-32bit: ## Run the tests as linux/386 (32-bit int; needs Linux or Docker: scripts/l2-test.sh's image)
	@GOOS=linux GOARCH=386 CGO_ENABLED=0 go test -count=1 $(TEST_PKGS)

test-e2e: ## Run the end-to-end suite on the virtual network (race detector, three chaos seeds)
	@go test -count=1 -race -v ./e2e/...

coverage: ## Run tests with coverage across the library packages (writes coverage.out)
	@go test -count=1 -race -covermode=atomic -coverpkg=$(COVER_PKGS) -coverprofile=coverage.out $(TEST_PKGS)
	@go tool cover -func=coverage.out | tail -1

coverage-check: coverage ## Fail when total coverage is below COVER_MIN
	@total=$$(go tool cover -func=coverage.out | awk '/^total:/ {sub(/%/,"",$$3); print $$3}'); \
	echo "total coverage $$total% (minimum $(COVER_MIN)%)"; \
	awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN { exit (t+0 < m+0) }' || { echo "coverage below $(COVER_MIN)%"; exit 1; }

coverage-pkg-check: coverage ## Fail when a package is below COVER_PKG_MIN
	@awk -v m="$(COVER_PKG_MIN)" 'NR > 1 { n[$$1] = $$2; if ($$3 > 0) h[$$1] = 1 } \
	END { for (k in n) { p = k; sub(/\/[^\/]*$$/, "", p); s[p] += n[k]; if (k in h) c[p] += n[k] } \
	for (p in s) { v = 100 * c[p] / s[p]; if (v < m) { printf "%s: %.1f%% < %s%%\n", p, v, m; bad = 1 } } exit bad }' coverage.out

cover: coverage ## Open coverage report in browser
	@go tool cover -html=coverage.out

bench: ## Run the codec and cyclic benchmarks
	@go test -count=1 -run='^$$' -bench=. -benchmem ./ethernet ./dcp ./lldp ./rpc ./pnio ./rt ./alarm ./gsdml ./vnet ./l2

# Duration each fuzz target runs. Override with FUZZTIME=... (e.g. FUZZTIME=5m).
FUZZTIME ?= 30s
fuzz: ## Run every fuzz target for FUZZTIME each (default 30s)
	@for pkg in $$(go list ./...); do \
		for target in $$(go test -list '^Fuzz' $$pkg 2>/dev/null | grep '^Fuzz'); do \
			echo "Fuzzing $$pkg $$target ($(FUZZTIME))"; \
			go test -run='^$$' -fuzz="^$$target\$$" -fuzztime=$(FUZZTIME) $$pkg || exit 1; \
		done; \
	done

gsdml-schemas: ## Fetch the GSDML reference schemas (private otfabric/profinet-gsdml-schema) at the pinned commit
	@sh scripts/gsdml-schemas.sh fetch

gsdml-schemas-verify: ## Check the fetched GSDML schemas: pinned commit, checksums, well-formedness, every DeviceProfile compiles (needs xmllint)
	@sh scripts/gsdml-schemas.sh verify

gsdml-corpus: ## Run the GSDML pipeline over a local corpus: GSDML_CORPUS_CACHE (profinet-interop corpus-fetch cache) or GSDML_CORPUS (a directory); writes gsdml-corpus.json and gsdml-corpus.md (internal/cmd/gsdmlcorpus)
	@test -n "$(GSDML_CORPUS_CACHE)$(GSDML_CORPUS)" || { echo "set GSDML_CORPUS_CACHE=dir or GSDML_CORPUS=dir"; exit 2; }
	@go build -o bin/gsdmlcorpus ./internal/cmd/gsdmlcorpus
	@bin/gsdmlcorpus $(if $(GSDML_CORPUS_CACHE),-cache "$(GSDML_CORPUS_CACHE)",-dir "$(GSDML_CORPUS)") -out gsdml-corpus.json -md gsdml-corpus.md

gsdml-differential: ## Validate the fixtures (and GSDML_CORPUS, a directory, if set) with xmllint, gsdml.Validate and gsdml/typed; fail on any difference
	@sh scripts/gsdml-schemas.sh differential

gsdml-generate: ## Generate gsdml/typed and gsdml/versions from the GSDML reference schemas (internal/cmd/gsdmlc)
	@sh scripts/gsdml-schemas.sh generate

gsdml-generate-check: ## Fail when gsdml/typed or gsdml/versions differ from what the reference schemas generate
	@sh scripts/gsdml-schemas.sh generate -check

gsdml-schemas-check: gsdml-schemas-verify gsdml-generate-check gsdml-differential ## Everything that needs the GSDML schemas: verify them, the generated code, the differential tests, the committed registry and audit against them
	@sh scripts/gsdml-xsd-audit.sh -check

generate: ## Generate the GSDML types and SCHEMA.md from gsdml/schema/catalog.json
	@go generate ./gsdml

generate-check: ## Fail when the generated files differ from what the catalog generates
	@go run ./internal/cmd/gengsdml -check

release-notes-check: ## Fail when RELEASE.md is not in the otfabric release-notes format (## vX.Y.Z sections ending with ---)
	@scripts/release-notes.sh --check

coverpkg-check: ## Fail when CI's coverpkg (.github/workflows/ci.yml) is not COVER_PKGS
	@grep -qF -- "$(COVER_PKGS)" .github/workflows/ci.yml || { echo "coverpkg in .github/workflows/ci.yml must be: $(COVER_PKGS)"; exit 1; }

l2-test: ## Run the real Layer 2 tests on a veth pair in a privileged container (needs Docker)
	@scripts/l2-test.sh

# Reference implementations for 'make interop': otfabric/profinet-interop.
# Its images are built locally (p-net and profinet-py are GPL and are not
# published): make interop-images clones profinet-interop at
# INTEROP_REF into PROFINET_INTEROP_DIR and builds every adapter image as
# profinet-interop-<adapter>:dev. An existing directory is built as it is,
# unless INTEROP_PIN=1 (CI): then it is checked out at INTEROP_REF and
# verified on every attempt (scripts/interop-checkout.sh).
INTEROP_REPO          ?= https://github.com/otfabric/profinet-interop.git
INTEROP_REF           ?= v0.20.0
INTEROP_PIN           ?= 0
PROFINET_INTEROP_DIR  ?= ../profinet-interop
PROFINET_INTEROP_RESULTS ?= interop-results

interop-images: ## Build the profinet-interop reference images (needs Docker)
	@scripts/interop-checkout.sh "$(PROFINET_INTEROP_DIR)" "$(INTEROP_REPO)" "$(INTEROP_REF)" "$(INTEROP_PIN)"
	@$(MAKE) -C "$(PROFINET_INTEROP_DIR)" images
	@$(MAKE) -C "$(PROFINET_INTEROP_DIR)" image-pnet-profile

test-interop: ## Run the interop suite against the profinet-interop images (needs Docker; make interop-images first)
	@mkdir -p "$(PROFINET_INTEROP_RESULTS)"
	PROFINET_INTEROP_RESULTS="$(abspath $(PROFINET_INTEROP_RESULTS))" \
		go test -tags=interop -count=1 -timeout=40m -v ./interop/...

interop: test-interop ## Alias for test-interop

# The go-profinet that ran, as profinet-interop's matrix (v0.9.0 and later)
# records it: the nearest tag and the commit (a shallow checkout gives the
# commit alone).
SUT_VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null)
SUT_REVISION ?= $(shell git rev-parse HEAD 2>/dev/null)

interop-matrix: ## Regenerate profinet-interop's matrix from the results of make test-interop
	@$(MAKE) -C "$(PROFINET_INTEROP_DIR)" matrix RESULTS="$(abspath $(PROFINET_INTEROP_RESULTS))" \
		SOURCE="go-profinet $(SUT_VERSION) against profinet-interop $(INTEROP_REF)" \
		SUT_VERSION="$(SUT_VERSION)" SUT_REVISION="$(SUT_REVISION)"

cross: ## Build every package for the supported platforms
	@for p in linux/amd64 linux/arm64 linux/386 linux/arm darwin/amd64 darwin/arm64 windows/amd64 windows/arm64 freebsd/amd64; do \
		echo "Building $$p"; GOOS=$${p%/*} GOARCH=$${p#*/} go build ./... || exit 1; \
	done

e2e: test-e2e ## Alias of test-e2e

check: generate-check coverpkg-check release-notes-check fmt fmt-check lint lint-ci vet vuln test coverage-check coverage-pkg-check examples docs-check ## Run everything CI runs, except the Docker-based suites

clean: ## Remove generated binaries and coverage artifacts
	@rm -rf $(BIN_DIR) coverage.out coverage.html

# The documents against the code (DOC-008): docsync, as docs.yml runs it.
docs-check: ## Check that the documents agree with the code (docsync)
	@go run github.com/otfabric/docsync@$(DOCSYNC_VERSION) check .
