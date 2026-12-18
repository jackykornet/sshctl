package network

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestCheckName(t *testing.T) {
	for _, name := range []string{"acme", "acme-vpn", "globex.office", "a1"} {
		if err := CheckName(name); err != nil {
			t.Errorf("CheckName(%q) = %v, want nil", name, err)
		}
	}
	for _, name := range []string{"", "none", "inherit", "a b", "a/b", "42", "-acme"} {
		if err := CheckName(name); !errors.Is(err, ErrName) {
			t.Errorf("CheckName(%q) = %v, want ErrName", name, err)
		}
	}
}

func TestParseProbe(t *testing.T) {
	for _, tc := range []struct {
		probe, want string
		err         bool
	}{
		{probe: "dc01.acme.local:389", want: "dc01.acme.local:389"},
		{probe: "10.20.0.5:22", want: "10.20.0.5:22"},
		{probe: "[fd00::5]:22", want: "[fd00::5]:22"},
		{probe: "host:022", want: "host:22"},
		{probe: "host", err: true},
		{probe: ":22", err: true},
		{probe: "host:", err: true},
		{probe: "host:0", err: true},
		{probe: "host:65536", err: true},
		{probe: "host:ssh", err: true},
		{probe: "fd00::5:22", err: true},
		{probe: "a b:22", err: true},
	} {
		got, err := ParseProbe(tc.probe)
		if tc.err {
			if !errors.Is(err, ErrProbe) {
				t.Errorf("ParseProbe(%q) = %q, %v, want ErrProbe", tc.probe, got, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ParseProbe(%q) = %q, %v, want %q", tc.probe, got, err, tc.want)
		}
	}
}

// TestProbe probes a local listener, which answers, and the same port once
// it is closed, which does not.
func TestProbe(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := Probe(context.Background(), addr); err != nil {
		t.Errorf("Probe(listening %s) = %v, want nil", addr, err)
	}
	l.Close()
	if err := Probe(context.Background(), addr); err == nil {
		t.Errorf("Probe(closed %s) = nil, want an error", addr)
	}
}

func TestCheckMessage(t *testing.T) {
	acme := Network{Name: "acme", Probe: "dc01.acme.local:389"}
	refused := errors.New("refused")
	down := func(context.Context, string) error { return refused }
	up := func(context.Context, string) error { return nil }
	if err := Check(context.Background(), up, "web01", acme); err != nil {
		t.Errorf("Check(up) = %v, want nil", err)
	}
	err := Check(context.Background(), down, "web01", acme)
	if want := "web01 needs network acme: dc01.acme.local:389 does not answer"; err == nil || err.Error() != want {
		t.Errorf("Check(down) = %v, want %q", err, want)
	}
	if !errors.Is(err, refused) {
		t.Errorf("Check(down) = %v, want it to wrap the probe's error", err)
	}
	err = Check(context.Background(), down, "", acme)
	if want := "network acme is down: dc01.acme.local:389 does not answer"; err == nil || err.Error() != want {
		t.Errorf("Check(down, no alias) = %v, want %q", err, want)
	}
}

func TestReason(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	refused := Probe(context.Background(), closed)
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"no such host", &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "acme.lcoal", IsNotFound: true}}, "no such host"},
		{"refused", refused, "connection refused"},
		{"DNS timed out", &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "i/o timeout", Name: "dc01.acme.local", IsTimeout: true}}, "timed out"},
		{"timed out", context.DeadlineExceeded, "timed out"},
		{"wrapped in DownError", &DownError{Alias: "web", Err: context.DeadlineExceeded}, "timed out"},
		{"other", errors.New("dial tcp: something odd"), "something odd"},
	} {
		if got := Reason(tc.err); got != tc.want {
			t.Errorf("%s: Reason(%v) = %q, want %q", tc.name, tc.err, got, tc.want)
		}
	}
}
