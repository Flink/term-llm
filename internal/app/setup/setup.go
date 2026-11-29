// Package setup implements the versioned local provider onboarding interface.
package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/term-llm/term-llm/internal/config"
)

const schemaVersion = 1

var providerIDs = [...]string{"claude-bin", "agy-bin", "chatgpt", "grok"}

type providerStatus struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	Enabled    bool   `json:"enabled"`
	Executable string `json:"executable,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type inspection struct {
	SchemaVersion   int              `json:"schema_version"`
	ConfigState     string           `json:"config_state"`
	DefaultProvider string           `json:"default_provider,omitempty"`
	Providers       []providerStatus `json:"providers"`
	Error           string           `json:"error,omitempty"`
}

type applyRequest struct {
	SchemaVersion   int      `json:"schema_version"`
	Mode            string   `json:"mode"`
	Providers       []string `json:"providers"`
	DefaultProvider *string  `json:"default_provider"`
}

type applyResponse struct {
	SchemaVersion int    `json:"schema_version"`
	OK            bool   `json:"ok"`
	ErrorCode     string `json:"error_code,omitempty"`
}

// InspectJSON writes a status record without creating config or testing inference.
func InspectJSON(ctx context.Context, out io.Writer) error {
	return json.NewEncoder(out).Encode(inspect(ctx))
}

func inspect(ctx context.Context) inspection {
	result := inspection{SchemaVersion: schemaVersion, ConfigState: "invalid"}
	cfg, err := inspectConfig()
	switch {
	case err != nil:
		result.Error = "Configuration could not be read or is invalid."
	case cfg == nil:
		result.ConfigState = "missing"
	default:
		result.ConfigState = "existing"
		result.DefaultProvider = cfg.DefaultProvider
	}
	for _, id := range providerIDs {
		if err != nil && (id == "chatgpt" || id == "grok") {
			result.Providers = append(result.Providers, providerStatus{ID: id, State: "unavailable", Reason: "Credential storage could not be located from the configuration."})
			continue
		}
		result.Providers = append(result.Providers, inspectProvider(ctx, cfg, id))
	}
	return result
}

func inspectConfig() (*config.Config, error) {
	dir, err := config.GetConfigDir()
	if err != nil {
		return nil, err
	}
	root, err := openConfigDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	snapshot, err := readSnapshot(root)
	if err != nil || snapshot == nil {
		return nil, err
	}
	return loadSnapshot(root, snapshot)
}

// ApplyJSON writes one response. A rejected request also returns an error for the exit status.
func ApplyJSON(ctx context.Context, in io.Reader, out io.Writer) error {
	req, code := decodeRequest(in)
	if code == "" {
		code = apply(ctx, req)
	}
	if err := json.NewEncoder(out).Encode(applyResponse{SchemaVersion: schemaVersion, OK: code == "", ErrorCode: code}); err != nil {
		return errors.New("could not write setup result")
	}
	if code != "" {
		return errors.New("setup apply rejected: " + code)
	}
	return nil
}

func decodeRequest(in io.Reader) (applyRequest, string) {
	const maxRequestBytes = 16 << 10
	var req applyRequest
	data, err := io.ReadAll(io.LimitReader(in, maxRequestBytes+1))
	if err != nil || len(data) > maxRequestBytes {
		return req, "invalid_request"
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF {
		return req, "invalid_request"
	}
	return req, validateRequest(req)
}

func validateRequest(req applyRequest) string {
	if req.SchemaVersion != schemaVersion {
		return "unsupported_schema_version"
	}
	if req.Mode != "create" && req.Mode != "update" {
		return "invalid_mode"
	}
	if req.Mode == "create" && len(req.Providers) == 0 || len(req.Providers) == 0 && req.DefaultProvider == nil {
		return "invalid_request"
	}
	seen := make(map[string]bool)
	for _, id := range req.Providers {
		if !knownProvider(id) || seen[id] {
			return "invalid_provider"
		}
		seen[id] = true
	}
	if req.DefaultProvider != nil {
		id := *req.DefaultProvider
		if !knownProvider(id) || req.Mode == "create" && !seen[id] {
			return "invalid_default_provider"
		}
	}
	return ""
}

func knownProvider(id string) bool {
	for _, known := range providerIDs {
		if id == known {
			return true
		}
	}
	return false
}
