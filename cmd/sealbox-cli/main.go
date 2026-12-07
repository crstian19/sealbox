// Command sealbox-cli is the sealbox terminal client: share, open, request,
// respond and answer. The commands live in internal/cli; this file stays thin.
package main

import (
	"context"
	"os"
	"runtime/debug"

	"github.com/crstian19/sealbox/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=...". Without it
// (a plain `go install`), the module version the toolchain recorded is used
// instead of "dev".
var version = ""

// buildVersion prefers the injected version, then the module version.
func buildVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

func main() {
	err := cli.Execute(context.Background(), buildVersion(), os.Args[1:], cli.Options{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Getenv: os.Getenv,
	})
	os.Exit(cli.ExitCode(err))
}
