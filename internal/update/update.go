// Package update is the Update check (ADR-0013): it asks GitHub for the
// latest sshctl release and compares its tag with the running version. It
// only reports; it never installs anything.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// latestURL is the GitHub API endpoint of the latest release, which skips
// drafts and pre-releases.
const latestURL = "https://api.github.com/repos/jackykornet/sshctl/releases/latest"

// Timeout is how long Latest waits for GitHub.
const Timeout = 5 * time.Second

// Interval is how long a successful check stays fresh: the Workspace checks
// at most once per Interval.
const Interval = 24 * time.Hour

// Release is a published sshctl release.
type Release struct {
	// Tag is its version tag, such as v0.8.0.
	Tag string
	// URL is its page on GitHub.
	URL string
}

// InstallURL is the Install guide, which says how to upgrade sshctl the way
// it was installed.
const InstallURL = "https://github.com/jackykornet/sshctl/blob/main/docs/install.md"

// releaseURL is the GitHub page of the release tagged tag.
func releaseURL(tag string) string {
	return "https://github.com/jackykornet/sshctl/releases/tag/" + tag
}

// Latest asks GitHub for the latest release, as sshctl version (sent as
// User-Agent sshctl/<version>). A nil client means one on the default
// transport, which honours the proxy environment. It gives up after
// Timeout, or sooner when ctx ends.
func Latest(ctx context.Context, client *http.Client, version string) (Release, error) {
	if client == nil {
		client = &http.Client{}
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("User-Agent", "sshctl/"+version)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return Release{}, fmt.Errorf("checking for updates: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("checking for updates: GitHub answered %s", resp.Status)
	}
	var body struct {
		Tag string `json:"tag_name"`
		URL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return Release{}, fmt.Errorf("checking for updates: reading the latest release: %w", err)
	}
	if body.Tag == "" {
		return Release{}, errors.New("checking for updates: the latest release has no tag")
	}
	if body.URL == "" {
		body.URL = releaseURL(body.Tag)
	}
	return Release{Tag: body.Tag, URL: body.URL}, nil
}

// Checkable reports whether version is a clean release version, vX.Y.Z,
// the only kind the Update check compares; dev builds, pre-releases and Go
// pseudo-versions are not.
func Checkable(version string) bool {
	_, ok := parse(version)
	return ok
}

// Newer reports whether latest is a later release than current. Both must
// be Checkable; otherwise it reports false.
func Newer(latest, current string) bool {
	l, ok := parse(latest)
	if !ok {
		return false
	}
	c, ok := parse(current)
	if !ok {
		return false
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// parse splits a clean vX.Y.Z into its numbers.
func parse(v string) ([3]int, bool) {
	var n [3]int
	rest, ok := strings.CutPrefix(v, "v")
	if !ok {
		return n, false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return n, false
	}
	for i, p := range parts {
		if p == "" || len(p) > 1 && p[0] == '0' || strings.TrimLeft(p, "0123456789") != "" {
			return n, false
		}
		x, err := strconv.Atoi(p)
		if err != nil {
			return n, false
		}
		n[i] = x
	}
	return n, true
}
