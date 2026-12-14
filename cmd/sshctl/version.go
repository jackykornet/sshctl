package main

import (
	"fmt"
	"io"
	"runtime/debug"
)

// version is the release tag, set at build time by the release workflow
// with -ldflags "-X main.version=<tag>".
var version string

// buildVersion is what --version prints: the release tag, or the module
// version Go recorded (go install), or "dev" for a local build.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// printVersion prints the line sshctl version and --version print.
func printVersion(w io.Writer) {
	fmt.Fprintln(w, "sshctl "+buildVersion())
}

// versionCommand is sshctl version.
func (a *app) versionCommand(in input) error {
	if len(in.args) > 0 {
		return errUsage
	}
	printVersion(a.out)
	return nil
}
