//go:build !unix

package setup

import (
	"os"
	"path/filepath"

	"github.com/term-llm/term-llm/internal/filelock"
)

const readFlags = os.O_RDONLY

func lockConfigDir(_ *os.Root, dir string) (func(), error) {
	unlock, err := filelock.TryLock(filepath.Join(dir, ".setup.lock"))
	if err != nil {
		return nil, err
	}
	return func() { _ = unlock() }, nil
}
