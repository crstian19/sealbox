# sealbox task runner. `just` lists the recipes.

default:
    @just --list

# Install hooks and toolchain
setup:
    mise install
    lefthook install

# Lint Go code (web lint is added with the frontend in phase 1)
lint:
    golangci-lint run ./...

# Run Go tests with the race detector
test:
    go test -race ./...

# Build the server binary
build:
    go build ./...

# Look for known vulnerabilities in dependencies
vuln:
    go run golang.org/x/vuln/cmd/govulncheck@latest ./...
