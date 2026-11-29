package setup

import (
	"context"
	"errors"
	"os"

	"github.com/term-llm/term-llm/internal/config"
)

func apply(ctx context.Context, req applyRequest) string {
	dir, err := config.GetConfigDir()
	if err != nil {
		return "config_invalid"
	}
	root, err := openConfigDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		if req.Mode == "update" {
			return "config_missing"
		}
		if code := checkSelections(ctx, nil, req); code != "" {
			return code
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "write_failed"
		}
		root, err = openConfigDir(dir)
	}
	if err != nil {
		return "config_invalid"
	}
	defer root.Close()
	unlock, err := lockConfigDir(root, dir)
	if err != nil {
		return "config_changed"
	}
	defer unlock()
	snapshot, err := readSnapshot(root)
	if err != nil {
		return "config_invalid"
	}
	if req.Mode == "create" {
		if snapshot != nil {
			return "config_exists"
		}
		return createConfig(ctx, root, dir, req)
	}
	if snapshot == nil {
		return "config_missing"
	}
	return updateConfig(ctx, root, dir, snapshot, req)
}

func createConfig(ctx context.Context, root *os.Root, dir string, req applyRequest) string {
	if code := checkSelections(ctx, nil, req); code != "" {
		return code
	}
	if req.DefaultProvider == nil {
		// Fresh config enables only selected providers. Choose the first when
		// no default is supplied so the global schema default can't point at
		// an unselected provider. All other defaults are left to Load.
		req.DefaultProvider = &req.Providers[0]
	}
	data, _, err := patchConfig(nil, req)
	if err != nil {
		return "write_failed"
	}
	return commitConfig(root, dir, nil, data)
}

func updateConfig(ctx context.Context, root *os.Root, dir string, snapshot *configSnapshot, req applyRequest) string {
	data, changed, err := patchConfig(snapshot.data, req)
	if errors.Is(err, errUnsupportedConfig) {
		return "unsupported_config"
	}
	if err != nil {
		return "config_invalid"
	}
	cfg, err := loadSnapshot(root, snapshot)
	if errors.Is(err, errConfigChanged) {
		return "config_changed"
	}
	if err != nil {
		return "config_invalid"
	}
	if req.DefaultProvider != nil && !cfg.ProviderDeclared(*req.DefaultProvider) && !selected(req.Providers, *req.DefaultProvider) {
		return "invalid_default_provider"
	}
	if code := checkSelections(ctx, cfg, req); code != "" {
		return code
	}
	if !changed {
		if !sameDirectory(root, dir) || !snapshotMatches(root, snapshot) {
			return "config_changed"
		}
		return ""
	}
	return commitConfig(root, dir, snapshot, data)
}

func selected(providers []string, id string) bool {
	for _, provider := range providers {
		if provider == id {
			return true
		}
	}
	return false
}

func checkSelections(ctx context.Context, cfg *config.Config, req applyRequest) string {
	for _, id := range req.Providers {
		if !eligible(inspectProvider(ctx, cfg, id)) {
			return "provider_unavailable"
		}
	}
	if req.DefaultProvider != nil && !selected(req.Providers, *req.DefaultProvider) {
		if !eligible(inspectProvider(ctx, cfg, *req.DefaultProvider)) {
			return "provider_unavailable"
		}
	}
	return ""
}
