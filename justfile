# sealbox task runner. `just` lists the recipes.

default:
    @just --list

# Install hooks, toolchain and web dependencies
setup:
    mise install
    lefthook install
    just web-install

# Lint Go and web code
lint: go-lint web-lint

# Run Go and web tests
test: go-test web-test

# Build the web UI, then the server binary with the UI embedded
build: web-build
    go build -trimpath -o bin/sealbox ./cmd/sealbox

# Look for known vulnerabilities in Go dependencies
vuln:
    go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...

go-lint:
    golangci-lint run ./...

go-test:
    go test -race ./...

web-install:
    cd web && bun install --frozen-lockfile

web-lint:
    cd web && bun run lint && bun run check

web-test:
    cd web && bun run test

web-build:
    cd web && bun run build && touch build/.gitkeep
