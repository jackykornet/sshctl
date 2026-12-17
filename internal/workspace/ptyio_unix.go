//go:build !windows

package workspace

import (
	"errors"
	"io"
	"os"
	"syscall"

	pty "github.com/aymanbagabas/go-pty"
)

// ptyIO returns the end of p a runner reads output from and writes input to.
// On Unix it is a duplicate of the master, made non-blocking so that Go's
// poller waits on it and closing it ends a read or write still waiting on the
// program; a blocking write to a program that stopped reading would never
// return. O_NONBLOCK belongs to the open file, which the duplicate shares, so
// go-pty's master turns non-blocking too: the runner reads and writes only
// through the duplicate, and uses p itself just to resize and close it.
func ptyIO(p pty.Pty) (io.ReadWriteCloser, error) {
	up, ok := p.(pty.UnixPty)
	if !ok {
		return nil, errors.New("not a Unix pseudo-terminal")
	}
	fd := -1
	var dupErr error
	if err := up.Control(func(master uintptr) {
		fd, dupErr = syscall.Dup(int(master))
	}); err != nil {
		return nil, err
	}
	if dupErr != nil {
		return nil, dupErr
	}
	syscall.CloseOnExec(fd)
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), up.Name()), nil
}
