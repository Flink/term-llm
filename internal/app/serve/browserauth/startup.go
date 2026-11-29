package browserauth

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	apphub "github.com/term-llm/term-llm/internal/app/serve/hub"
	"github.com/term-llm/term-llm/internal/filelock"
	"github.com/term-llm/term-llm/internal/fileprivacy"
	"github.com/term-llm/term-llm/internal/passkeyauth"
)

func lockHubPasskeyState(authFile string) (func() error, error) {
	dir := filepath.Dir(authFile)
	if err := fileprivacy.MkdirAll(dir); err != nil {
		return nil, fmt.Errorf("create Hub passkey directory: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("inspect Hub passkey directory: %w", err)
	}
	if err := fileprivacy.CheckDir(info); err != nil {
		return nil, fmt.Errorf("passkey auth directory must have private permissions (0700): %w", err)
	}
	unlock, err := filelock.TryLock(filepath.Join(dir, "hub-auth.lock"))
	if err != nil {
		return nil, fmt.Errorf("lock Hub passkey state (another Hub process may be using %s): %w", dir, err)
	}
	return unlock, nil
}

func ResolveBootstrapSecret(stderr io.Writer, needed bool, file, envName string, printSecret bool, output io.Writer) ([]byte, string, error) {
	env := os.Getenv(envName)
	_ = os.Unsetenv(envName)
	if !needed {
		return nil, "", nil
	}
	if p := strings.TrimSpace(file); p != "" {
		secret, err := passkeyauth.ReadPrivateSecretFile(p)
		return secret, "", err
	}
	if strings.TrimSpace(env) != "" {
		secret := []byte(strings.TrimSpace(env))
		if err := passkeyauth.ValidateHostSecret(secret); err != nil {
			return nil, "", err
		}
		return secret, "", nil
	}
	interactive := apphub.OutputIsTerminal(output)
	if !interactive && !printSecret {
		return nil, "", fmt.Errorf("first-passkey setup requires --passkey-bootstrap-token-file or %s when output is non-interactive (or explicitly use --print-passkey-bootstrap-token)", envName)
	}
	secret, display, err := passkeyauth.GenerateBootstrapSecret(nil)
	if err != nil {
		return nil, "", err
	}
	if !interactive {
		fmt.Fprintln(stderr, "WARNING: printing a passkey bootstrap code to non-interactive output; service logs are temporary enrollment credentials")
	}
	return secret, display, nil
}

func ResolveRecoverySecret(enabled bool, file, envName string) ([]byte, error) {
	env := os.Getenv(envName)
	_ = os.Unsetenv(envName)
	if !enabled {
		return nil, nil
	}
	if p := strings.TrimSpace(file); p != "" {
		return passkeyauth.ReadPrivateSecretFile(p)
	}
	if strings.TrimSpace(env) == "" {
		return nil, nil
	}
	secret := []byte(strings.TrimSpace(env))
	if err := passkeyauth.ValidateHostSecret(secret); err != nil {
		return nil, err
	}
	return secret, nil
}
