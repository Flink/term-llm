package providerhealth

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/term-llm/term-llm/internal/fileprivacy"
)

const (
	stateFileName    = "provider-health.json"
	stateFileVersion = 1
	maxStateBytes    = 1 << 20
	maxTrackedRoutes = 512
)

type persistedState struct {
	Version int                   `json:"version"`
	Routes  map[string]routeEntry `json:"routes"`
}

func statePath(dir string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, stateFileName)
}

func loadState(path string) (map[string]routeEntry, error) {
	if path == "" {
		return map[string]routeEntry{}, nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]routeEntry{}, nil
		}
		return map[string]routeEntry{}, err
	}
	if !info.Mode().IsRegular() || fileprivacy.CheckFile(info) != nil {
		return map[string]routeEntry{}, errors.New("provider health file must be a private regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return map[string]routeEntry{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil {
		return map[string]routeEntry{}, err
	}
	if len(data) > maxStateBytes {
		return map[string]routeEntry{}, errors.New("provider health file exceeds size limit")
	}
	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return map[string]routeEntry{}, err
	}
	if state.Version != stateFileVersion {
		return map[string]routeEntry{}, nil
	}
	out := make(map[string]routeEntry, min(len(state.Routes), maxTrackedRoutes))
	for name, entry := range state.Routes {
		if name == "" || entry.IdentityKey == "" || len(out) >= maxTrackedRoutes {
			continue
		}
		out[name] = entry
	}
	return out, nil
}

func saveState(path string, routes map[string]routeEntry) error {
	if path == "" {
		return nil
	}
	state := persistedState{
		Version: stateFileVersion,
		Routes:  routes,
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fileprivacy.WriteFileAtomic(path, data)
}
