// Package filelock takes cross-process advisory file locks on shared state files.
package filelock

import "errors"

// ErrContended indicates that another holder prevented a nonblocking acquisition.
var ErrContended = errors.New("file lock is held")
