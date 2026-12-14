package main

import (
	"context"
	"fmt"
	"io"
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

// printVersion prints the line sshctl version and --version print.
func printVersion(w io.Writer) {
	fmt.Fprintln(w, "sshctl "+buildVersion())
}

// versionCommand is sshctl version. With --check it runs the Update check
// (ADR-0013): it asks GitHub for the latest release, says whether it is
// newer, and caches a successful answer in state.json. A failed check is
// an error; a build that is not a release has no check.
func (a *app) versionCommand(in input) error {
	if len(in.args) > 0 {
		return errUsage
	}
	if !in.flag("check") {
		printVersion(a.out)
		return nil
	}
	v := buildVersion()
	if !update.Checkable(v) {
		fmt.Fprintf(a.out, "sshctl %s is not a release build and has no update check\n", v)
		return nil
	}
	rel, err := a.latestRelease()
	if err != nil {
		return err
	}
	if update.Newer(rel.Tag, v) {
		fmt.Fprintf(a.out, "sshctl %s, %s is available: %s\n", v, rel.Tag, rel.URL)
	} else {
		fmt.Fprintf(a.out, "sshctl %s (latest)\n", v)
	}
	// The answer stands even when it cannot be cached.
	return a.catalog().RecordUpdateCheck(rel.Tag, time.Now())
}

// latestRelease asks GitHub for the latest release, with a's client, as
// this build.
func (a *app) latestRelease() (update.Release, error) {
	return update.Latest(context.Background(), a.httpClient, buildVersion())
}
