package browserauth

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/term-llm/term-llm/internal/passkeyauth"
)

type Options struct {
	UserName, DisplayName string
	TrustedProxies        []string
	SessionLifetimes      passkeyauth.SessionLifetimes
	Bootstrap             func(bool) ([]byte, string, error)
	Recovery              func(bool) ([]byte, error)
}

// Open centralizes private storage, locking and secret lifetimes.
func Open(stderr io.Writer, endpoint passkeyauth.Endpoint, authFile string, opts Options) (_ *Runtime, _ string, cleanup func() error, err error) {
	// Validate before creating the private directory, lock, or credential store.
	if _, err := opts.SessionLifetimes.Resolve(); err != nil {
		return nil, "", nil, err
	}
	unlockPasskeyState, err := lockHubPasskeyState(authFile)
	if err != nil {
		return nil, "", nil, err
	}
	closeState := unlockPasskeyState
	defer func() {
		if err != nil {
			_ = closeState()
		}
	}()
	authStore, err := passkeyauth.OpenStore(passkeyauth.StoreOptions{Path: authFile, RPID: endpoint.RPID, UserName: opts.UserName, Warnf: func(format string, args ...any) { fmt.Fprintf(stderr, "SECURITY: "+format+"\n", args...) }})
	if err != nil {
		return nil, "", nil, err
	}
	sessionFile := filepath.Join(filepath.Dir(authFile), "sessions.json")
	sessions, err := passkeyauth.OpenSessions(passkeyauth.SessionsOptions{
		Path:            sessionFile,
		RPID:            endpoint.RPID,
		UserID:          authStore.User().ID,
		Lifetimes:       opts.SessionLifetimes,
		ValidCredential: authStore.HasCredential,
		Warnf:           func(format string, args ...any) { fmt.Fprintf(stderr, "SECURITY: "+format+"\n", args...) },
	})
	if err != nil {
		return nil, "", nil, err
	}
	closeState = func() error { return errors.Join(sessions.Close(), unlockPasskeyState()) }
	bootstrapSecret, display, err := opts.Bootstrap(authStore.CredentialCount() == 0)
	if err != nil {
		return nil, "", nil, err
	}
	bootstrapDisplay := display
	bootstrapGrants, err := passkeyauth.NewGrants(passkeyauth.GrantBootstrap, bootstrapSecret, nil, nil)
	for i := range bootstrapSecret {
		bootstrapSecret[i] = 0
	}
	if err != nil {
		return nil, "", nil, err
	}
	recoverySecret, err := opts.Recovery(authStore.CredentialCount() > 0)
	if err != nil {
		return nil, "", nil, err
	}
	recoveryGrants, err := passkeyauth.NewGrants(passkeyauth.GrantRecovery, recoverySecret, nil, nil)
	for i := range recoverySecret {
		recoverySecret[i] = 0
	}
	if err != nil {
		return nil, "", nil, err
	}
	peerResolver, err := NewClientPeerResolver(opts.TrustedProxies)
	if err != nil {
		return nil, "", nil, err
	}
	displayName := opts.DisplayName
	if displayName == "" {
		displayName = HubRPDisplayName
	}
	runtime, err := NewRuntime(endpoint, authStore, sessions, bootstrapGrants, recoveryGrants, peerResolver, displayName)
	if err != nil {
		return nil, "", nil, err
	}

	return runtime, bootstrapDisplay, closeState, nil
}
