package store

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// hashHelpers builds the SHA-256 of a token, the value the server compares a
// request token against. A comparison of one of these values with == / != is a
// timing oracle, so the guard below rejects it: use subtle.ConstantTimeCompare,
// or the hashHexEq / hashEq helpers built on it.
var hashHelpers = map[string]bool{
	"hashHex":   true,
	"hashToken": true,
	"TokenHash": true,
}

// TestTokenComparisonsAreConstantTime enforces the Mandatory rule "constant
// time comparison for every token" over the server sources: a token
// or a token hash must never meet == , != , bytes.Equal or slices.Equal.
//
// It is a test and not a golangci-lint rule because the rule spans two shapes:
// golangci's forbidigo has no per-path rules, so forbidding bytes.Equal there
// would fire on the fixture helpers under internal/store/storetest, and no
// linter flags "compared the result of a hash helper with !=" at all.
//
// Packages whose name ends in "test" hold conformance fixtures: they compare
// envelopes and tokens with each other, never a token with a stored hash.
func TestTokenComparisonsAreConstantTime(t *testing.T) {
	fset := token.NewFileSet()
	root := filepath.Join("..", "..")
	var files, constantTime int

	for _, dir := range []string{"internal", "cmd"} {
		walkErr := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if strings.HasSuffix(d.Name(), "test") {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			files++
			ast.Inspect(file, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.BinaryExpr:
					if v.Op != token.EQL && v.Op != token.NEQ {
						return true
					}
					if hashesToken(v.X) || hashesToken(v.Y) {
						t.Errorf("%s: %s compares a token hash outside constant time; use subtle.ConstantTimeCompare (or hashHexEq)",
							fset.Position(v.Pos()), source(fset, v))
					}
				case *ast.CallExpr:
					if name, ok := byteCompare(v); ok {
						t.Errorf("%s: %s compares bytes outside constant time; use subtle.ConstantTimeCompare",
							fset.Position(v.Pos()), name)
					}
					if isConstantTimeCompare(v) {
						constantTime++
					}
				}
				return true
			})
			return nil
		})
		if walkErr != nil {
			t.Fatalf("scan %s: %v", dir, walkErr)
		}
	}

	// A scan that reads nothing passes every rule: prove it saw the token code.
	if files == 0 || constantTime == 0 {
		t.Fatalf("scan read %d files and %d constant-time comparisons; the guard is broken", files, constantTime)
	}
}

// hashesToken reports whether e is (or contains) a call to a hash helper.
func hashesToken(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		var name string
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			name = fun.Name
		case *ast.SelectorExpr:
			name = fun.Sel.Name
		}
		if hashHelpers[name] {
			found = true
			return false
		}
		return true
	})
	return found
}

// byteCompare reports whether call is bytes.Equal, bytes.Compare or
// slices.Equal, with the name to print.
func byteCompare(call *ast.CallExpr) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	switch {
	case pkg.Name == "bytes" && (sel.Sel.Name == "Equal" || sel.Sel.Name == "Compare"):
		return pkg.Name + "." + sel.Sel.Name, true
	case pkg.Name == "slices" && sel.Sel.Name == "Equal":
		return pkg.Name + "." + sel.Sel.Name, true
	}
	return "", false
}

// isConstantTimeCompare reports whether call is subtle.ConstantTimeCompare,
// the shape the guard exists to keep.
func isConstantTimeCompare(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "subtle" && sel.Sel.Name == "ConstantTimeCompare"
}

// source prints one expression for the failure message.
func source(fset *token.FileSet, e ast.Expr) string {
	var b strings.Builder
	if err := printer.Fprint(&b, fset, e); err != nil {
		return "<unprintable>"
	}
	return b.String()
}
