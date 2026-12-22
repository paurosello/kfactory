//go:build !(darwin || linux || freebsd || netbsd || openbsd || dragonfly)

package blueprint

import (
	"errors"
	"syscall"
)

// Without a lock two sends could create a plan twice. There is no release for these systems.
func lock(string) (func(), error) {
	return nil, errors.New("sending a blueprint works on macOS and Linux only")
}

func ownGroup() *syscall.SysProcAttr { return nil }
