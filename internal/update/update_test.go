package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// redirect is a transport that sends every request to the test server
// instead, recording what was asked for, so no test reaches GitHub.
type redirect struct {
	to   *url.URL
	reqs []*http.Request
}

func (r *redirect) RoundTrip(req *http.Request) (*http.Response, error) {
	r.reqs = append(r.reqs, req)
	out := req.Clone(req.Context())
	out.URL.Scheme, out.URL.Host = r.to.Scheme, r.to.Host
	return http.DefaultTransport.RoundTrip(out)
}

// serve starts a test server running h and returns a client whose every
// request goes to it.
func serve(t *testing.T, h http.HandlerFunc) (*http.Client, *redirect) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	r := &redirect{to: u}
	return &http.Client{Transport: r}, r
}

func TestLatestReturnsTheTagAndReleaseURL(t *testing.T) {
	client, r := serve(t, func(w http.ResponseWriter, req *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.8.0","html_url":"https://github.com/jackykornet/sshctl/releases/tag/v0.8.0","draft":false}`))
	})
	rel, err := Latest(context.Background(), client, "v0.7.0")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Tag != "v0.8.0" || rel.URL != "https://github.com/jackykornet/sshctl/releases/tag/v0.8.0" {
		t.Errorf("Latest = %+v", rel)
	}
	if len(r.reqs) != 1 {
		t.Fatalf("made %d requests, want 1", len(r.reqs))
	}
	req := r.reqs[0]
	if req.Method != http.MethodGet || req.URL.String() != "https://api.github.com/repos/jackykornet/sshctl/releases/latest" {
		t.Errorf("requested %s %s", req.Method, req.URL)
	}
	if ua := req.Header.Get("User-Agent"); ua != "sshctl/v0.7.0" {
		t.Errorf("User-Agent = %q, want sshctl/v0.7.0", ua)
	}
}

func TestLatestFillsInAMissingReleaseURL(t *testing.T) {
	client, _ := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"tag_name":"v0.8.0"}`))
	})
	rel, err := Latest(context.Background(), client, "v0.7.0")
	if err != nil {
		t.Fatal(err)
	}
	if rel.URL != "https://github.com/jackykornet/sshctl/releases/tag/v0.8.0" {
		t.Errorf("URL = %q", rel.URL)
	}
}

func TestLatestFails(t *testing.T) {
	for _, tt := range []struct {
		name string
		h    http.HandlerFunc
		want string
	}{
		{"status", func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"message":"API rate limit exceeded"}`, http.StatusForbidden)
		}, "403"},
		{"not JSON", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("<html>")) }, "release"},
		{"no tag", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(`{"html_url":"x"}`)) }, "no tag"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := serve(t, tt.h)
			_, err := Latest(context.Background(), client, "v0.7.0")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Latest error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

func TestLatestGivesUpWhenTheContextEnds(t *testing.T) {
	block := make(chan struct{})
	client, _ := serve(t, func(w http.ResponseWriter, req *http.Request) {
		select {
		case <-block:
		case <-req.Context().Done():
		}
	})
	defer close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Latest(ctx, client, "v0.7.0"); err == nil {
		t.Error("Latest succeeded against a server that never answers")
	}
}

func TestCheckable(t *testing.T) {
	for _, tt := range []struct {
		version string
		want    bool
	}{
		{"v0.7.0", true},
		{"v1.12.103", true},
		{"dev", false},
		{"", false},
		{"0.7.0", false},
		{"v0.7", false},
		{"v0.7.0-rc.1", false},
		{"v0.7.0+dirty", false},
		{"v0.0.0-20261201120000-abcdef123456", false},
		{"v0.7.1-0.20261201120000-abcdef123456", false},
		{"v01.2.3", false},
	} {
		if got := Checkable(tt.version); got != tt.want {
			t.Errorf("Checkable(%q) = %v, want %v", tt.version, got, tt.want)
		}
	}
}

func TestNewer(t *testing.T) {
	for _, tt := range []struct {
		latest, current string
		want            bool
	}{
		{"v0.8.0", "v0.7.0", true},
		{"v0.7.0", "v0.7.0", false},
		{"v0.6.9", "v0.7.0", false},
		{"v0.10.0", "v0.9.0", true},
		{"v0.9.0", "v0.10.0", false},
		{"v1.0.0", "v0.99.99", true},
		{"v0.7.1", "v0.7.0", true},
		{"v0.8.0-rc.1", "v0.7.0", false},
		{"nonsense", "v0.7.0", false},
		{"v0.8.0", "dev", false},
	} {
		if got := Newer(tt.latest, tt.current); got != tt.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", tt.latest, tt.current, got, tt.want)
		}
	}
}
