package serve

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/term-llm/term-llm/internal/app/serve/browserauth"
	"github.com/term-llm/term-llm/internal/appdata"
	"github.com/term-llm/term-llm/internal/passkeyauth"
)

func resolveWebPasskeyEndpoint(basePathExplicit bool, opts Options) (passkeyauth.Endpoint, error) {
	if opts.Token != "" || os.Getenv("TERM_LLM_SERVE_TOKEN") != "" {
		return passkeyauth.Endpoint{}, fmt.Errorf("--auth passkey does not accept --token or TERM_LLM_SERVE_TOKEN; use bearer mode for API clients")
	}
	if err := validateWebPasskeyTransport(opts.HubURL, opts.HubRegister, opts.HubConnect, opts.CORSOrigins); err != nil {
		return passkeyauth.Endpoint{}, err
	}
	publicURL := strings.TrimSpace(opts.PublicURL)
	if publicURL == "" {
		publicURL = strings.TrimSpace(os.Getenv("TERM_LLM_SERVE_PUBLIC_URL"))
	}
	endpoint, err := passkeyauth.ParseEndpoint(passkeyauth.EndpointOptions{PublicURL: publicURL, BasePath: opts.BasePath, BasePathExplicit: basePathExplicit})
	if err != nil {
		return endpoint, fmt.Errorf("invalid Web passkey --public-url/--base-path configuration: %w", err)
	}
	if endpoint.BasePath == "" {
		return endpoint, fmt.Errorf("Web passkeys require a non-root public URL path such as /ui/")
	}
	return endpoint, nil
}

func validateWebPasskeyConfigPath(basePathExplicit bool, endpoint passkeyauth.Endpoint, configured string) error {
	if !basePathExplicit && configured != "" {
		_, err := passkeyauth.ParseEndpoint(passkeyauth.EndpointOptions{PublicURL: endpoint.URL.String(), BasePath: configured, BasePathExplicit: true})
		if err != nil {
			return fmt.Errorf("serve.base_path conflicts with passkey --public-url: %w", err)
		}
	}
	return nil
}

func openWebPasskeys(stderr io.Writer, endpoint passkeyauth.Endpoint, opts *Options) (*browserauth.Handler, string, func() error, error) {
	authFile := strings.TrimSpace(opts.PasskeyAuthFile)
	if authFile == "" {
		dir, err := appdata.GetDataDir()
		if err != nil {
			return nil, "", nil, err
		}
		authFile = filepath.Join(dir, "web-auth", "auth.json")
	}
	runtime, display, cleanup, err := browserauth.Open(stderr, endpoint, authFile, browserauth.Options{
		UserName: "Web operator", DisplayName: "term-llm Web", TrustedProxies: opts.PasskeyTrustedProxies,
		Bootstrap: func(needed bool) ([]byte, string, error) {
			return browserauth.ResolveBootstrapSecret(stderr, needed, opts.PasskeyBootstrapFile, "TERM_LLM_SERVE_BOOTSTRAP_TOKEN", opts.PrintPasskeyBootstrap, stderr)
		},
		Recovery: func(enabled bool) ([]byte, error) {
			return browserauth.ResolveRecoverySecret(enabled, opts.PasskeyRecoveryFile, "TERM_LLM_SERVE_RECOVERY_TOKEN")
		},
	})
	if err != nil {
		return nil, "", nil, err
	}
	return browserauth.NewWebHandler(runtime), display, cleanup, nil
}

func validateWebPasskeyTransport(hubURL string, register bool, connect string, cors []string) error {
	return ValidateWebPasskeyTransport(hubURL, register, connect, cors)
}
