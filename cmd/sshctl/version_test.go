package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sshctl/sshctl/internal/config"
)

// withVersion sets the version sshctl reports for the test.
func withVersion(t *testing.T, v string) {
	t.Helper()
	old := version
	version = v
	t.Cleanup(func() { version = old })
}

// toServer is a transport that sends every request to a test server, so no
// test reaches GitHub, and counts them.
type toServer struct {
	to   *url.URL
	sent int
}

func (s *toServer) RoundTrip(req *http.Request) (*http.Response, error) {
	s.sent++
	out := req.Clone(req.Context())
	out.URL.Scheme, out.URL.Host = s.to.Scheme, s.to.Host
	return http.DefaultTransport.RoundTrip(out)
}

// releases makes a's Update check ask a test server running h.
func releases(t *testing.T, a *app, h http.HandlerFunc) *toServer {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := &toServer{to: u}
	a.httpClient = &http.Client{Transport: s}
	return s
}

func latestRelease(tag string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"tag_name":"` + tag + `","html_url":"https://github.com/jackykornet/sshctl/releases/tag/` + tag + `"}`))
	}
}

// cachedCheck returns the Update check state.json holds.
func cachedCheck(t *testing.T, a *app) *config.UpdateCheck {
	t.Helper()
	c, err := a.catalog().UpdateCheck()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The Workspace's Update check asks GitHub through a's client unless
// workspace.updateCheck is false.
func TestWorkspaceUpdateCheckFollowsTheConfig(t *testing.T) {
	off := false
	for _, tt := range []struct {
		name  string
		check *bool
		want  bool
	}{
		{"on by default", nil, true},
		{"off with updateCheck false", &off, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			withVersion(t, "v0.7.0")
			cfg := config.New()
			cfg.Workspace.UpdateCheck = tt.check
			a, _ := cliTree(t, "", cfg, "")
			s := releases(t, a, latestRelease("v0.8.0"))
			latest := a.workspaceOptions().Latest
			if (latest != nil) != tt.want {
				t.Fatalf("Latest set = %v, want %v", latest != nil, tt.want)
			}
			if latest == nil {
				return
			}
			tag, err := latest()
			if err != nil || tag != "v0.8.0" || s.sent != 1 {
				t.Errorf("Latest = %q, %v after %d requests; want v0.8.0 from one", tag, err, s.sent)
			}
		})
	}
}

func TestVersionPrintsTheVersion(t *testing.T) {
	withVersion(t, "v0.7.0")
	a, out := cliTree(t, "", config.New(), "")
	s := releases(t, a, latestRelease("v0.8.0"))
	if err := a.execute([]string{"version"}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "sshctl v0.7.0\n" {
		t.Errorf("printed %q", out.String())
	}
	if s.sent != 0 {
		t.Errorf("version without --check asked GitHub %d times", s.sent)
	}
}

func TestVersionCheck(t *testing.T) {
	for _, tt := range []struct {
		name, latest, want string
	}{
		{"up to date", "v0.7.0", "sshctl v0.7.0 (latest)\n"},
		{"newer available", "v0.8.0", "sshctl v0.7.0, v0.8.0 is available: https://github.com/jackykornet/sshctl/releases/tag/v0.8.0\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			withVersion(t, "v0.7.0")
			a, out := cliTree(t, "", config.New(), "")
			releases(t, a, latestRelease(tt.latest))
			before := time.Now()
			if err := a.execute([]string{"version", "--check"}); err != nil {
				t.Fatal(err)
			}
			if out.String() != tt.want {
				t.Errorf("printed %q, want %q", out.String(), tt.want)
			}
			c := cachedCheck(t, a)
			if c == nil || c.Latest != tt.latest || c.CheckedAt.Before(before.Add(-time.Second)) {
				t.Errorf("cached %+v, want %s checked now", c, tt.latest)
			}
		})
	}
}

func TestVersionCheckFailureKeepsTheCache(t *testing.T) {
	withVersion(t, "v0.7.0")
	cfg := config.New()
	old := &config.UpdateCheck{CheckedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Latest: "v0.6.0"}
	cfg.UpdateCheck = old
	a, out := cliTree(t, "", cfg, "")
	releases(t, a, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	err := a.execute([]string{"version", "--check"})
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("error = %v, want GitHub's 500", err)
	}
	if exitCode(err) != 1 {
		t.Errorf("exit code %d, want 1", exitCode(err))
	}
	if out.Len() != 0 {
		t.Errorf("printed %q, want nothing: the error goes to stderr", out.String())
	}
	if c := cachedCheck(t, a); c == nil || *c != *old {
		t.Errorf("cache = %+v, want it unchanged: %+v", c, old)
	}
}

// A check that succeeds still prints its answer when its cache cannot be
// written; the cache error then goes to stderr and the exit code is 1.
func TestVersionCheckPrintsTheAnswerWhenTheCacheFails(t *testing.T) {
	withVersion(t, "v0.7.0")
	a, out := cliTree(t, "", config.New(), "")
	var stderr bytes.Buffer
	a.err = &stderr
	releases(t, a, latestRelease("v0.8.0"))
	// A directory where state.json goes: it can be neither read nor replaced.
	state := config.StatePath(a.cfgPath)
	if err := os.Remove(state); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	err := a.execute([]string{"version", "--check"})
	if err == nil || exitCode(err) != 1 {
		t.Errorf("error = %v (exit code %d), want the cache error with exit code 1", err, exitCode(err))
	}
	want := "sshctl v0.7.0, v0.8.0 is available: https://github.com/jackykornet/sshctl/releases/tag/v0.8.0\n"
	if out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
}

func TestVersionCheckSkipsANonReleaseBuild(t *testing.T) {
	for _, v := range []string{"dev", "v0.0.0-20261201120000-abcdef123456"} {
		t.Run(v, func(t *testing.T) {
			withVersion(t, v)
			a, out := cliTree(t, "", config.New(), "")
			s := releases(t, a, latestRelease("v0.8.0"))
			if err := a.execute([]string{"version", "--check"}); err != nil {
				t.Fatal(err)
			}
			want := "sshctl " + v + " is not a release build and has no update check\n"
			if out.String() != want {
				t.Errorf("printed %q, want %q", out.String(), want)
			}
			if s.sent != 0 {
				t.Errorf("asked GitHub %d times", s.sent)
			}
			if c := cachedCheck(t, a); c != nil {
				t.Errorf("cached %+v", c)
			}
		})
	}
}

func TestVersionRefusesOperands(t *testing.T) {
	withVersion(t, "v0.7.0")
	a, _ := cliTree(t, "", config.New(), "")
	err := a.execute([]string{"version", "extra"})
	if err == nil || err.Error() != "usage: sshctl "+usage("version") {
		t.Errorf("error = %v", err)
	}
}
