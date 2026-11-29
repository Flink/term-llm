package setup

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/term-llm/term-llm/internal/config"
)

const (
	canonicalConfig = "config.yaml"
	alternateConfig = "config.yml"
	maxSetupFile    = 8 << 20
)

var errConfigChanged = errors.New("config changed")

type configSnapshot struct {
	name string
	info os.FileInfo
	data []byte
}

func openConfigDir(dir string) (*os.Root, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		// A dangling final directory symlink is not a fresh config directory.
		if _, statErr := os.Lstat(dir); statErr == nil {
			root, err = os.OpenRoot(dir)
			if errors.Is(err, os.ErrNotExist) {
				return nil, errors.New("invalid config directory")
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return nil, statErr
		}
	}
	return root, err
}

func openRegular(path string) (*os.File, error) {
	return checkedOpen(os.Lstat, os.OpenFile, path)
}

func checkedOpen(stat func(string) (os.FileInfo, error), open func(string, int, os.FileMode) (*os.File, error), name string) (*os.File, error) {
	before, err := stat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	file, err := open(name, readFlags, 0)
	if err != nil {
		return nil, err
	}
	if after, err := file.Stat(); err != nil || !os.SameFile(before, after) {
		file.Close()
		return nil, errConfigChanged
	}
	return file, nil
}

func readSnapshot(root *os.Root) (*configSnapshot, error) {
	// Match Load's filename precedence, but reject an unsafe primary instead
	// of silently ignoring it in favor of a lower priority file.
	for _, name := range [...]string{canonicalConfig, alternateConfig} {
		file, err := checkedOpen(root.Lstat, root.OpenFile, name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return snapshotFile(name, file)
	}
	return nil, nil
}

func snapshotFile(name string, file *os.File) (*configSnapshot, error) {
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSetupFile+1))
	if err != nil || len(data) > maxSetupFile {
		return nil, errors.New("cannot read setup config")
	}
	after, err := file.Stat()
	if err != nil || !sameVersion(before, after) || after.Size() != int64(len(data)) {
		return nil, errConfigChanged
	}
	return &configSnapshot{name: name, info: after, data: data}, nil
}

func sameVersion(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime() == b.ModTime() && a.Mode() == b.Mode()
}

func snapshotMatches(root *os.Root, expected *configSnapshot) bool {
	current, err := readSnapshot(root)
	if err != nil || current == nil || expected == nil {
		return err == nil && current == expected
	}
	return current.name == expected.name && sameVersion(current.info, expected.info) && bytes.Equal(current.data, expected.data)
}

func sameDirectory(root *os.Root, dir string) bool {
	pinned, err := root.Stat(".")
	if err != nil {
		return false
	}
	current, err := os.Stat(dir)
	return err == nil && os.SameFile(pinned, current)
}

func loadSnapshot(root *os.Root, snapshot *configSnapshot) (*config.Config, error) {
	path := filepath.Join(root.Name(), snapshot.name)
	cfg, err := config.LoadSetupSnapshot(path, snapshot.data)
	if !sameDirectory(root, filepath.Dir(path)) || !snapshotMatches(root, snapshot) {
		return nil, errConfigChanged
	}
	return cfg, err
}

func stageConfig(root *os.Root, data []byte) (string, error) {
	var suffix [16]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", err
	}
	name := ".setup-" + hex.EncodeToString(suffix[:])
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, writeErr := file.Write(data)
	err = errors.Join(writeErr, file.Sync(), file.Close())
	if err != nil {
		_ = root.Remove(name)
		return "", err
	}
	return name, nil
}

func commitConfig(root *os.Root, dir string, snapshot *configSnapshot, data []byte) string {
	stage, err := stageConfig(root, data)
	if err != nil {
		return "write_failed"
	}
	defer root.Remove(stage)
	if !sameDirectory(root, dir) || !snapshotMatches(root, snapshot) {
		return "config_changed"
	}
	if snapshot == nil {
		// Link is atomic and cannot replace a config.yaml that appeared after
		// our last check (including a symlink or directory at that path).
		err = root.Link(stage, canonicalConfig)
		if errors.Is(err, os.ErrExist) {
			return "config_exists"
		}
	} else {
		// Setup invocations are serialized and the original path/content are
		// rechecked immediately before the atomic, no-symlink-follow rename.
		err = root.Rename(stage, snapshot.name)
	}
	if err != nil {
		return "write_failed"
	}
	return ""
}
