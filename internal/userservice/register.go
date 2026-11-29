package userservice

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/term-llm/term-llm/internal/atomicfile"
	"github.com/term-llm/term-llm/internal/fileprivacy"
)

// CheckFreshRegistration refuses even owned jobs: registration must not
// reconcile a plist or change the login setting of an existing loaded job.
func (n Native) CheckFreshRegistration(ctx context.Context, kind string) error {
	if n.OS != "darwin" {
		return fmt.Errorf("--register-only requires macOS/launchd")
	}
	path := n.Path(kind)
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("refusing fresh registration: native service already exists at %s", path)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect native service: %w", err)
	}
	if err := n.Check(ctx); err != nil {
		return err
	}
	_, err := n.Status(ctx, kind)
	if err == nil {
		return fmt.Errorf("refusing fresh registration: launchd job %s is already loaded", n.Label(kind))
	}
	// launchctl error 113 is "Could not find specified service". A timeout,
	// permission failure or missing GUI domain is not evidence of absence.
	var exit interface{ ExitCode() int }
	if !errors.As(err, &exit) || exit.ExitCode() != 113 {
		return fmt.Errorf("check for existing launchd job: %w", err)
	}
	return nil
}

// InstallFresh publishes a complete definition without replacing a path that
// appeared after the preflight. The caller must disable login before publishing.
func (n Native) InstallFresh(s Spec, specPath string) error {
	data, err := n.Render(s, specPath)
	if err != nil {
		return err
	}
	path := n.Path(s.Kind)
	if err := fileprivacy.MkdirAll(filepath.Dir(path)); err != nil {
		return err
	}
	return writeNewFile(path, data)
}

// writeNewFile installs a complete file without overwriting any existing path.
func writeNewFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := fileprivacy.CreateTemp(dir, ".register-*") // not a .plist
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("write staged file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync staged file: %w", err)
	}
	if err := os.Link(tmp.Name(), path); err != nil {
		return fmt.Errorf("publish new file: %w", err)
	}
	return atomicfile.SyncDir(dir)
}
