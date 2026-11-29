package responsesproviders

import "errors"

// DeviceCodeEvent contains only the user-facing portion of a device grant.
type DeviceCodeEvent struct {
	VerificationURL         string
	VerificationURLComplete string
	UserCode                string
	ExpiresIn               int64 // seconds; zero when not reported by the provider
}

// ErrOAuthCredentialSave distinguishes persistence failures from OAuth failures.
var ErrOAuthCredentialSave = errors.New("OAuth credential save failed")

// oauthCredentialSaveError preserves existing human diagnostics while exposing
// a stable error classification to programmatic consumers.
type oauthCredentialSaveError struct{ error }

func (e *oauthCredentialSaveError) Is(target error) bool { return target == ErrOAuthCredentialSave }
func (e *oauthCredentialSaveError) Unwrap() error        { return e.error }
