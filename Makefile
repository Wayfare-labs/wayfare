GO      ?= go
BIN     := bin
PKGS    := ./...

# Provenance stamps live here once. Dockerfile and CI run `build-stamped`
# instead of spelling the -X flags out again, so a package rename cannot leave
# one build path silently unstamped.
COMMIT      := $(shell git rev-parse HEAD)
DATA_COMMIT := $(shell git log -1 --format=%H -- data/)
LDFLAGS     := -s -w \
	-X github.com/Wayfare-labs/wayfare/buildinfo.codeCommit=$(COMMIT) \
	-X github.com/Wayfare-labs/wayfare/buildinfo.dataCommit=$(DATA_COMMIT)

# The image the deployment runs, and the scanner CI inspects it with.
# Both are variables so a version can be bumped in one place.
#
# Note the tag forms, which differ: the scanner's GitHub release is tagged
# `v0.74.0` (that is what CI pins in its `version:` input) while its container
# image is tagged `0.74.0`. A `v` here fails to pull.
IMAGE       ?= wayfare:local
TRIVY_IMAGE ?= aquasec/trivy:0.74.0

.PHONY: all build build-stamped test race lint fmt vet cover coverage-floors run clean help offline-test offline-test-docker docker-build image-scan build-reproducible hadolint mutation test-ui

all: fmt vet test build ## Format, vet, test and build

build: ## Build all binaries into bin/
	@mkdir -p $(BIN)
	$(GO) build -o $(BIN)/ $(PKGS)

build-reproducible: ## Build wayfared reproducibly with the shared recipe (scripts/build-reproducible.sh)
	@# Flags and provenance handling live in scripts/build-reproducible.sh so
	@# the Makefile, the Dockerfile and CI build with one recipe (#1068).
	@mkdir -p $(BIN)
	./scripts/build-reproducible.sh $(BIN)/wayfared ./cmd/wayfared

hadolint: ## Lint the Dockerfile with hadolint (config in .hadolint.yaml)
	@command -v hadolint >/dev/null 2>&1 || { \
		echo "hadolint not found; see https://github.com/hadolint/hadolint"; \
		exit 1; \
	}
	hadolint Dockerfile

mutation: ## Run the pricing path mutation catalogue
	$(GO) run scripts/mutation/main.go

build-stamped: ## Build all binaries with build provenance stamped via -ldflags
	@mkdir -p $(BIN)
	@# Flags precede $(PKGS), because `go build` stops parsing flags at the
	@# first non-flag argument and would otherwise take -ldflags as an import
	@# path. -trimpath matches the reproducible and Docker builds. The stamp
	@# values carry no quotes of their own: the whole -ldflags string is
	@# already double-quoted, and a shell keeps single quotes inside double
	@# quotes literally.
	$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(BIN)/ $(PKGS)

test: ## Run tests
	$(GO) test $(PKGS)

test-ui: ## Unit-test the UI's pure JavaScript helpers (node --test, no npm)
	node --test server/helpers.test.js

race: ## Run tests with the race detector
	$(GO) test -race $(PKGS)

vet: ## Run go vet
	$(GO) vet $(PKGS)

fmt: ## Format all Go source
	$(GO) fmt $(PKGS)

lint: ## Run golangci-lint (install: https://golangci-lint.run/welcome/install/)
	@command -v golangci-lint >/dev/null 2>&1 || { \
		echo "golangci-lint not found; see https://golangci-lint.run/welcome/install/"; \
		exit 1; \
	}
	golangci-lint run

offline-test: ## Run the test suite with no external network (mirrors the CI job)
	@# A user namespace with no route out, but loopback up. Loopback matters:
	@# the tests stand up httptest servers on 127.0.0.1, and tearing it down
	@# would fail them for a reason that has nothing to do with egress.
	@#
	@# CI blocks ports 80 and 443 with iptables instead, which leaves the
	@# ephemeral ports httptest uses untouched and reaches the same end.
	$(GO) build $(PKGS)
	unshare -rn bash -c 'ip link set lo up 2>/dev/null; $(GO) test -count=3 -shuffle=on $(PKGS)'

offline-test-docker: ## Run the test suite with no external network inside Docker (macOS/Windows alternative to unshare)
	@# The module cache is warmed in a named volume with network, then the
	@# tests run with --network none and that volume mounted read-only. The
	@# Go image tag comes from the Dockerfile's build stage, so the offline
	@# recipe cannot drift from the image this project builds.
	@image=$$(sed -n 's/^FROM \(golang:[^@ ]*\).*/\1/p' Dockerfile | head -n 1); \
	[ -n "$$image" ] || { echo "offline-test-docker: no golang build image found in Dockerfile"; exit 1; }; \
	docker volume create wayfare-offline-modcache >/dev/null; \
	docker run --rm --network bridge \
		-v "$$(pwd)":/src -w /src \
		-v wayfare-offline-modcache:/gomodcache \
		-e GOMODCACHE=/gomodcache \
		"$$image" go mod download; \
	docker run --rm --network none \
		-v "$$(pwd)":/src -w /src \
		-v wayfare-offline-modcache:/gomodcache:ro \
		-e GOMODCACHE=/gomodcache -e GOFLAGS=-mod=mod -e GOTOOLCHAIN=local \
		"$$image" go test -count=3 -shuffle=on ./...

docker-build: ## Build the container image (mirrors the CI job)
	docker build -t $(IMAGE) .

image-scan: ## Scan the built image for known vulnerabilities (mirrors the CI job; needs docker)
	@# The scanner runs from its own image, so nothing has to be installed
	@# locally, and the socket mount lets it read the local image store rather
	@# than pulling from a registry. The release is pinned to the same one CI
	@# pins — a scanner that moved under us would change what "clean" means.
	@#
	@# Two invocations, mirroring CI: the first reports every advisory in the
	@# image (OS packages and language packages, which means the Go standard
	@# library compiled into /wayfared) and never fails; the second fails on a
	@# fixable finding in the image's own packages, which is the part a change
	@# here can act on.
	@# `--scanners vuln` is passed explicitly so this matches the CI step:
	@# trivy also scans for secrets and misconfiguration by default, which would
	@# make the local output a different report from the one CI produces.
	docker run --rm -v /var/run/docker.sock:/var/run/docker.sock $(TRIVY_IMAGE) image \
		--scanners vuln --severity HIGH,CRITICAL --ignore-unfixed --vuln-type os,library $(IMAGE)
	docker run --rm -v /var/run/docker.sock:/var/run/docker.sock $(TRIVY_IMAGE) image \
		--scanners vuln --severity HIGH,CRITICAL --ignore-unfixed --vuln-type os --exit-code 1 $(IMAGE)

cover: ## Run tests with coverage and write coverage.html
	$(GO) test -coverprofile=coverage.out $(PKGS)
	$(GO) tool cover -html=coverage.out -o coverage.html
	@$(GO) tool cover -func=coverage.out | tail -1

# The four packages that publish numbers under the project's name. Their floors
# live in coverage-floors.txt and the policy is docs/coverage-floors.md (#666).
coverage-floors: ## Fail if a maintainer-owned package is below its committed coverage floor
	$(GO) test -coverprofile=coverage.out -covermode=atomic \
		./route/... ./dex/... ./refrate/... ./sep38/...
	scripts/check-coverage-floors.sh coverage.out coverage-floors.txt

run: ## Measure the default corridor (USDC -> NGNC) against live mainnet
	$(GO) run ./cmd/ladder

clean: ## Remove build and coverage artifacts
	rm -rf $(BIN) coverage.out coverage.html

help: ## List available targets
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) \
		| awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-8s\033[0m %s\n", $$1, $$2}'
