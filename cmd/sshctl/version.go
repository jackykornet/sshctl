package main

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/sshctl/sshctl/internal/update"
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

// versionCommand prints the version and, with --check, runs the Update
// check (ADR-0013): it asks GitHub for the latest release, says whether it
// is newer, and caches a successful answer in state.json. A failed check
// is an error; a build that is not a release has no check.
func (a *app) versionCommand(in input) error {
	if len(in.args) > 0 {
		return errUsage
	}
	v := buildVersion()
	if !in.flag("check") {
		fmt.Fprintln(a.out, "sshctl "+v)
		return nil
	}
	if !update.Checkable(v) {
		fmt.Fprintf(a.out, "sshctl %s is not a release build and has no update check\n", v)
		return nil
	}
	rel, err := update.Latest(context.Background(), a.httpClient, v)
	if err != nil {
		return err
	}
	if err := a.catalog().RecordUpdateCheck(rel.Tag, time.Now()); err != nil {
		return err
	}
	if update.Newer(rel.Tag, v) {
		fmt.Fprintf(a.out, "sshctl %s, %s is available: %s\n", v, rel.Tag, rel.URL)
		return nil
	}
	fmt.Fprintf(a.out, "sshctl %s (latest)\n", v)
	return nil
}
