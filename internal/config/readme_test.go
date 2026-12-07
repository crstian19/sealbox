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

// TestReadmeDocumentsEnvVars keeps README.md › Configuration in sync with the
// code. It collects every SEALBOX_* name that appears in a string literal of
// the loader sources and every variable documented in a README table row, then
// fails on either difference.
//
// Scanning string literals (instead of getenv calls) keeps the names read by
// the table-driven loaders (loadSecretLimits, loadRateLimits), by the secret
// helper (readSecret, including the _FILE variants) and by the GitHub URL
// helper (loadGitHubBaseURL) in the set, without a list to maintain by hand.
func TestReadmeDocumentsEnvVars(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	code := loaderEnvVars(t)
	doc := readmeEnvVars(t, readme)

	if len(code) == 0 {
		t.Fatal("no SEALBOX_* name found in the loader sources: the scan is broken")
	}

	for _, name := range missingFrom(code, doc) {
		t.Errorf("config reads %s but it is not documented: document it in README.md › Configuration", name)
	}
	for _, name := range missingFrom(doc, code) {
		t.Errorf("README.md › Configuration documents %s but internal/config no longer reads it: remove the row or read it again", name)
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

// readmeEnvVars returns every SEALBOX_* name in the first cell of a table row
// of the README Configuration section. The section ends at the next level-two
// heading, so a variable named elsewhere in the README (SEALBOX_SERVER, the
// terminal client's) is not part of the configuration reference.
func readmeEnvVars(t *testing.T, readme []byte) map[string]bool {
	t.Helper()
	names := make(map[string]bool)
	inSection, sawSection := false, false
	for _, line := range strings.Split(string(readme), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "## ") {
			inSection = line == "## Configuration"
			sawSection = sawSection || inSection
			continue
		}
		if !inSection || !strings.HasPrefix(line, "|") {
			continue
		}
		// cells[0] is the empty text before the leading pipe.
		if cells := strings.Split(line, "|"); len(cells) > 1 {
			for _, found := range envNameRE.FindAllString(cells[1], -1) {
				names[found] = true
			}
		}
	}
	if !sawSection {
		t.Fatal("README.md: no \"## Configuration\" section")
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
