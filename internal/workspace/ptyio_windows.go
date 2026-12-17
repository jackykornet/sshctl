package workspace

import (
	"io"

	pty "github.com/aymanbagabas/go-pty"
)

// ptyIO returns the end of p a runner reads output from and writes input to.
// On Windows it is the ConPTY itself. Its Close closes the pseudo console
// and then its pipes, which are os.Pipe files: Go cancels a read or write
// pending on a pipe (CancelIoEx) when the file is closed, so closing the
// ConPTY is what ends a write to a program that stopped reading. Only the
// Windows CI run of stuck_test.go exercises this.
func ptyIO(p pty.Pty) (io.ReadWriteCloser, error) { return nopCloser{p}, nil }

// nopCloser leaves closing to the runner's closePty.
type nopCloser struct{ io.ReadWriter }

func (nopCloser) Close() error { return nil }
