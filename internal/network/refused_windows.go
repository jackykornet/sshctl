package network

import (
	"errors"
	"syscall"
)

// wsaeConnRefused is Windows' WSAECONNREFUSED, which a refused TCP
// connection returns there instead of ECONNREFUSED.
const wsaeConnRefused syscall.Errno = 10061

// refused reports whether err is a refused connection.
func refused(err error) bool {
	return errors.Is(err, wsaeConnRefused) || errors.Is(err, syscall.ECONNREFUSED)
}
