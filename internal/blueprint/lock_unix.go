//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package blueprint

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// lock keeps other processes from sending the same file. The system drops the lock when the
// process ends, however it ends, so a FILE.lock that was left behind blocks nobody.
func lock(path string) (release func(), err error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	name := real + ".lock"
	for {
		f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, fmt.Errorf("%s is being sent by another kfactory: wait for it to end", path)
			}
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		// The holder before may have removed the file between the open and the lock.
		mine, err := f.Stat()
		if now, err2 := os.Stat(name); err == nil && err2 == nil && os.SameFile(mine, now) {
			return func() { os.Remove(name); f.Close() }, nil
		}
		f.Close()
	}
}

// ownGroup keeps Ctrl+C in the terminal from reaching gh in the middle of a request.
func ownGroup() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
