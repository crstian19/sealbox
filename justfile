# sealbox task runner. `just` lists the recipes.

default:
    @just --list

# Install hooks, toolchain and web dependencies
setup:
    mise install
    lefthook install
    just web-install

# Check formatting without applying changes
fmt-check:
    golangci-lint fmt --diff

# Apply formatting fixes
fmt:
    golangci-lint fmt

# Lint Go and web code
lint: go-lint web-lint

# Run all checks: format, lint, tests
check: fmt-check go-lint go-test web-lint web-test

# Run Go and web tests
test: go-test web-test

# Build the web UI, then the server binary with the UI embedded and the CLI.
# The version comes from git describe so releases carry a real tag.
build: web-build
    go build -trimpath -ldflags "-X github.com/crstian19/sealbox/internal/server.Version=$(git describe --tags --always --dirty)" -o bin/sealbox ./cmd/sealbox
    go build -trimpath -ldflags "-X main.version=$(git describe --tags --always --dirty)" -o bin/sealbox-cli ./cmd/sealbox-cli

# Build only the Go CLI (the e2e suite uses it against ../bin/sealbox)
build-cli:
    go build -trimpath -ldflags "-X main.version=$(git describe --tags --always --dirty)" -o bin/sealbox-cli ./cmd/sealbox-cli

# Look for known vulnerabilities in Go dependencies
vuln:
    go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...

go-lint:
    golangci-lint run ./...

go-test:
    go test -race ./...

# Run integration tests (requires Docker)
test-integration:
    go test -race -count=1 -tags=integration ./...

web-install:
    cd web && bun install --frozen-lockfile

web-lint:
    cd web && bun run lint && bun run check

web-test:
    cd web && bun run test

# End-to-end tests in a real browser against the built binary (run `just build` first)
web-e2e:
    cd web && bunx playwright test

# Focused end-to-end subset on Firefox and WebKit (install those browsers first)
web-e2e-browsers:
    cd web && SEALBOX_E2E_BROWSERS=1 SEALBOX_E2E_BROWSER=firefox bunx playwright test --project=chromium
    cd web && SEALBOX_E2E_BROWSERS=1 SEALBOX_E2E_BROWSER=webkit bunx playwright test --project=chromium

web-build:
    cd web && bun run build && touch build/.gitkeep

# Run the Go server and the Vite dev server together for local development
# (one shell for the whole recipe, so the trap stops the Go server on Ctrl-C)
dev:
    #!/usr/bin/env bash
    set -euo pipefail
    trap 'kill 0' EXIT
    go run ./cmd/sealbox &
    cd web && bun run dev


# Validate the Helm chart: lint, unittest, kubeconform, pod checksum
chart:
    helm lint --strict charts/sealbox
    helm unittest charts/sealbox
    ./scripts/kubeconform-chart.sh
    ./scripts/chart-pod-checksum.sh
    ./scripts/chart-valkey-password.sh
