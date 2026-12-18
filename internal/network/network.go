// Package network is the Network (ADR-0014): a named network a Connection
// can only be reached on, such as a customer's VPN or office, and its probe,
// a host:port that answers only there. A Space or a Group requires a
// Network; before ssh starts, sshctl probes it and refuses at once when the
// probe does not answer. The config stores Networks, the catalog resolves
// which one a Connection needs, and the CLI and the Workspace check it.
package network

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Network is a named network and the probe that tells whether this machine
// is on it.
type Network struct {
	Name string `json:"name"`
	// Probe is a host:port that answers only on the network, such as
	// dc01.acme.local:389. A host name that resolves only through the
	// network's DNS keeps customers whose address ranges overlap apart.
	Probe string `json:"probe"`
}

// None is how a Space or Group says no Network applies, and Inherit how a
// Group says its Space's applies. Neither can be a Network's name.
const (
	None    = "none"
	Inherit = "inherit"
)

// ProbeSyntax is how messages show a probe.
const ProbeSyntax = "<host:port>"

// Timeout is how long a probe waits for the TCP connection.
const Timeout = 2 * time.Second

var (
	// ErrName is returned by CheckName for a name sshctl refuses.
	ErrName = errors.New("invalid network name")
	// ErrProbe is returned by ParseProbe for a probe it refuses.
	ErrProbe = errors.New("invalid probe")
)

// CheckName refuses an empty name, one with spaces or a "/", one made only
// of digits, one starting with "-", which the CLI would read as an option,
// and the words None and Inherit, which choose no Network.
func CheckName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("%w: a network needs a name", ErrName)
	case name == None || name == Inherit:
		return fmt.Errorf("%w: %q chooses no network", ErrName, name)
	case strings.ContainsFunc(name, unicode.IsSpace) || strings.Contains(name, "/"):
		return fmt.Errorf("%w %q: no spaces or /", ErrName, name)
	case strings.HasPrefix(name, "-"):
		return fmt.Errorf("%w %q: a name may not start with -", ErrName, name)
	case strings.Trim(name, "0123456789") == "":
		return fmt.Errorf("%w %q: a name may not be only digits", ErrName, name)
	}
	return nil
}

// ParseProbe reads a probe, host:port, with an IPv6 address in brackets
// ([fd00::5]:22), and returns it as net.JoinHostPort writes it.
func ParseProbe(probe string) (string, error) {
	host, port, err := net.SplitHostPort(probe)
	if err != nil {
		return "", fmt.Errorf("%w %q: want %s", ErrProbe, probe, ProbeSyntax)
	}
	if host == "" || strings.ContainsFunc(host, unicode.IsSpace) {
		return "", fmt.Errorf("%w %q: the host is missing or has spaces", ErrProbe, probe)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("%w %q: the port must be 1-65535", ErrProbe, probe)
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), nil
}

// Prober opens a TCP connection to addr and closes it, and returns an error
// when that fails. Probe is the real one; tests replace it.
type Prober func(ctx context.Context, addr string) error

// Probe opens a TCP connection to addr within Timeout and closes it.
func Probe(ctx context.Context, addr string) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return conn.Close()
}

// DownError says a Connection's Network did not answer its probe.
type DownError struct {
	// Alias is the Connection that needs the Network, or "" when the
	// Network was checked on its own.
	Alias   string
	Network Network
	// Err is why the probe failed.
	Err error
}

func (e *DownError) Error() string {
	down := fmt.Sprintf("%s does not answer", e.Network.Probe)
	if e.Alias == "" {
		return fmt.Sprintf("network %s is down: %s", e.Network.Name, down)
	}
	return fmt.Sprintf("%s needs network %s: %s", e.Alias, e.Network.Name, down)
}

func (e *DownError) Unwrap() error { return e.Err }

// Reason says briefly why a probe failed, for "sshctl network check":
// "no such host", "connection refused", "timed out", or else the last
// part of err's message. It returns "" for nil.
func Reason(err error) string {
	if down, ok := err.(*DownError); ok {
		err = down.Err
	}
	var dns *net.DNSError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &dns):
		if dns.IsTimeout {
			return "timed out"
		}
		if dns.IsNotFound {
			return "no such host"
		}
		return dns.Err
	case refused(err):
		return "connection refused"
	case errors.Is(err, context.DeadlineExceeded) || isTimeout(err):
		return "timed out"
	}
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i >= 0 {
		msg = msg[i+2:]
	}
	return msg
}

// isTimeout reports whether err is a network timeout.
func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// Check probes n for alias ("" when n is checked on its own) with probe,
// and returns a *DownError when it does not answer.
func Check(ctx context.Context, probe Prober, alias string, n Network) error {
	if err := probe(ctx, n.Probe); err != nil {
		return &DownError{Alias: alias, Network: n, Err: err}
	}
	return nil
}
