//go:build unix

package setup

import (
	"os"

	"golang.org/x/sys/unix"
)

const readFlags = os.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW

func lockConfigDir(root *os.Root, _ string) (func(), error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		dir.Close()
		return nil, err
	}
	return func() { dir.Close() }, nil
}
