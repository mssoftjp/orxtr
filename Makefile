.PHONY: build install test cover lint deps ci hooks release-archive

GO ?= go
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
BIN ?= $(CURDIR)/orxtr
DIST_DIR ?= $(CURDIR)/dist
VERSION ?=
COMMIT ?=
DATE ?=
GOOS ?=
GOARCH ?=

build:
	GO="$(GO)" GOOS="$(GOOS)" GOARCH="$(GOARCH)" VERSION="$(VERSION)" COMMIT="$(COMMIT)" DATE="$(DATE)" \
		./scripts/build.sh --output "$(BIN)"

install:
	GO="$(GO)" GOOS="$(GOOS)" GOARCH="$(GOARCH)" VERSION="$(VERSION)" COMMIT="$(COMMIT)" DATE="$(DATE)" \
		./scripts/install.sh --bindir "$(BINDIR)"

test:
	$(GO) test ./... -count=1 -timeout=240s

cover:
	$(GO) test -p 1 ./... -coverprofile=coverage.out -count=1 -timeout=240s

lint:
	golangci-lint run --timeout=5m ./...

deps:
	$(GO) mod verify
	@cp go.mod go.mod.bak && cp go.sum go.sum.bak
	@$(GO) mod tidy
	@if ! diff -q go.mod go.mod.bak >/dev/null 2>&1 || ! diff -q go.sum go.sum.bak >/dev/null 2>&1; then \
		mv go.mod.bak go.mod; mv go.sum.bak go.sum; \
		echo "go.mod/go.sum would change after 'go mod tidy' — run it and commit"; \
		exit 1; \
	fi
	@rm -f go.mod.bak go.sum.bak

ci: lint test deps

hooks:
	git config core.hooksPath .githooks

release-archive:
	@[ -n "$(VERSION)" ] || (echo "VERSION is required, e.g. make release-archive VERSION=v0.1.0 GOOS=darwin GOARCH=arm64" >&2; exit 1)
	@[ -n "$(GOOS)" ] || (echo "GOOS is required" >&2; exit 1)
	@[ -n "$(GOARCH)" ] || (echo "GOARCH is required" >&2; exit 1)
	mkdir -p "$(DIST_DIR)"
	GO="$(GO)" GOOS="$(GOOS)" GOARCH="$(GOARCH)" VERSION="$(VERSION)" COMMIT="$(COMMIT)" DATE="$(DATE)" \
		./scripts/build.sh --output "$(DIST_DIR)/orxtr_$(VERSION)_$(GOOS)_$(GOARCH)"
	tar -C "$(DIST_DIR)" -czf "$(DIST_DIR)/orxtr_$(VERSION)_$(GOOS)_$(GOARCH).tar.gz" "orxtr_$(VERSION)_$(GOOS)_$(GOARCH)"
