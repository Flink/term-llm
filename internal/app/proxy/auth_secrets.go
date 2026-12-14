package proxy

import (
	"path/filepath"

	"github.com/term-llm/term-llm/internal/app/proxy/secretbox"
)

var forbiddenSecretFile = secretbox.ForbiddenFile

func (s *Service) resolveSecrets(c Config, stored map[string]material, fileMode bool) (map[string]material, error) {
	protected := []string{s.opts.PasskeyBootstrapTokenFile, s.opts.PasskeyRecoveryTokenFile, s.payloadDebugDirectory(), filepath.Join(s.opts.StateDir, "debug-payloads"), secretbox.KeyPath(s.opts.StateDir)}
	if s.passkey != nil {
		dir := filepath.Join(s.opts.StateDir, "admin-auth")
		protected = append(protected, dir, filepath.Join(dir, "credentials.json"), filepath.Join(dir, "auth.lock"))
	}
	return resolveSecrets(c, stored, s.opts.AdminTokenFile, fileMode, protected...)
}
