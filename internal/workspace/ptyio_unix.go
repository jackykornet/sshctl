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
// On Unix it is a non-blocking duplicate of the master, so closing it ends a
// read or write still waiting on the program: go-pty's own master blocks, and
// a write to a program that stopped reading would never return.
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
