package workspace

import (
	"io"

	pty "github.com/aymanbagabas/go-pty"
)

// ptyIO returns the end of p a runner reads output from and writes input to.
// On Windows closing the ConPTY ends a pending read or write on its pipes.
func ptyIO(p pty.Pty) (io.ReadWriteCloser, error) { return nopCloser{p}, nil }

// nopCloser leaves closing to the runner's closePty.
type nopCloser struct{ io.ReadWriter }

func (nopCloser) Close() error { return nil }
