package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// envNameRE matches an environment variable name in a Go string literal or in
// a README table cell.
var envNameRE = regexp.MustCompile(`SEALBOX_[A-Z0-9_]+`)

// loaderDirs are the directories that read the server environment. The config
// package owns every setting; cmd/sealbox is the entrypoint that passes the
// environment to Load and must not grow a setting of its own.
var loaderDirs = []string{".", filepath.Join("..", "..", "cmd", "sealbox")}

// TestConfigReferenceDocumentsEnvVars keeps the configuration reference in sync
// with the code. The reference lives with the docs at
// site/src/content/docs/reference/configuration.md, which the docs site renders
// and the README links to. It collects every SEALBOX_* name in a string literal
// of the loader sources and every variable documented in a table row of that
// file, then fails on either difference.
//
// Scanning string literals (instead of getenv calls) keeps the names read by
// the table-driven loaders (loadSecretLimits, loadRateLimits), by the secret
// helper (readSecret, including the _FILE variants) and by the GitHub URL
// helper (loadGitHubBaseURL) in the set, without a list to maintain by hand.
func TestConfigReferenceDocumentsEnvVars(t *testing.T) {
	const ref = "../../site/src/content/docs/reference/configuration.md"
	doc, err := os.ReadFile(ref)
	if err != nil {
		t.Fatalf("read %s: %v", ref, err)
	}
	code := loaderEnvVars(t)
	documented := docEnvVars(doc)

	if len(code) == 0 {
		t.Fatal("no SEALBOX_* name found in the loader sources: the scan is broken")
	}

	for _, name := range missingFrom(code, documented) {
		t.Errorf("config reads %s but it is not documented: add a row to %s", name, ref)
	}
	for _, name := range missingFrom(documented, code) {
		t.Errorf("%s documents %s but internal/config no longer reads it: remove the row or read it again", ref, name)
	}
}

// loaderEnvVars returns every SEALBOX_* name found in a string literal of the
// non-test .go files under loaderDirs.
func loaderEnvVars(t *testing.T) map[string]bool {
	t.Helper()
	names := make(map[string]bool)
	for _, dir := range loaderDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			path := filepath.Join(dir, name)
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				for _, found := range envNameRE.FindAllString(value, -1) {
					names[found] = true
				}
				return true
			})
		}
	}
	return names
}

// docEnvVars returns every SEALBOX_* name in the first cell of a table row of
// the configuration reference. Every table in that file is part of the
// reference, so there is no section to scope to.
func docEnvVars(doc []byte) map[string]bool {
	names := make(map[string]bool)
	for _, line := range strings.Split(string(doc), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		// cells[0] is the empty text before the leading pipe; cells[1] is the
		// Variable column.
		if cells := strings.Split(line, "|"); len(cells) > 1 {
			for _, found := range envNameRE.FindAllString(cells[1], -1) {
				names[found] = true
			}
		}
	}
	return names
}

// missingFrom returns the names of want that are absent from got, sorted.
func missingFrom(want, got map[string]bool) []string {
	var missing []string
	for name := range want {
		if !got[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	return missing
}
