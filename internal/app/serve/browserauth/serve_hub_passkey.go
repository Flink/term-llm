package browserauth

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	apphub "github.com/term-llm/term-llm/internal/app/serve/hub"
	"github.com/term-llm/term-llm/internal/app/serve/mcpweb"
	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/passkeyauth"
)

const (
	HubUserName             = "Hub administrator"
	HubRPDisplayName        = "term-llm Hub"
	SessionCookieName       = "term_llm_hub_session"
	LoginCeremonyCookieName = "term_llm_hub_login"
	BootstrapCookieName     = "term_llm_hub_bootstrap"
	RecoveryCookieName      = "term_llm_hub_recovery"
	ReauthCookieName        = "term_llm_hub_reauth"
	RegistrationCookieName  = "term_llm_hub_registration"
	AuthBodyLimit           = 64 << 10
)

// Handler is the single HTTP authentication implementation for Hub
// and Web. Application-specific routing exceptions are supplied only by Hub.
type Handler struct {
	passkey       *Runtime
	basePath      string
	token         func() string // Hub's explicit bearer compatibility; always nil for Web.
	web           bool
	publicPath    func(string) string
	writeHubShell func(http.ResponseWriter, *http.Request, int, string, PageConfig)
	bypass        func(*http.Request) bool
	prepare       func(*http.Request) *http.Request
}

// cookieName keeps Web and Hub sessions/ceremonies separate even on one host.
func (s *Handler) cookieName(name string) string {
	if s.web {
		return strings.Replace(name, "term_llm_hub_", "term_llm_web_", 1)
	}
	return name
}

type Runtime struct {
	Endpoint        passkeyauth.Endpoint
	Store           *passkeyauth.Store
	rp              *passkeyauth.RelyingParty
	Sessions        *passkeyauth.Sessions
	Ceremonies      *passkeyauth.Ceremonies
	MCPOAuthReturns *passkeyauth.Ceremonies
	Bootstrap       *passkeyauth.Grants
	Recovery        *passkeyauth.Grants
	Limiter         *AuthLimiter
	peerResolver    *ClientPeerResolver
	NativeTickets   nativeHandoffTickets
	grantCommitMu   sync.Mutex
}
type hubPrincipalKey struct{}
type ExpectedOriginKey = apphub.ExpectedOriginKey

func Principal(r *http.Request) (passkeyauth.Principal, bool) {
	p, ok := r.Context().Value(hubPrincipalKey{}).(passkeyauth.Principal)
	return p, ok
}

func NewRuntime(endpoint passkeyauth.Endpoint, store *passkeyauth.Store, sessions *passkeyauth.Sessions, bootstrap, recovery *passkeyauth.Grants, peerResolver *ClientPeerResolver, displayName string) (*Runtime, error) {
	if store == nil || sessions == nil || bootstrap == nil || recovery == nil {
		return nil, fmt.Errorf("passkey credential, session, and grant stores are required")
	}
	if peerResolver == nil {
		peerResolver, _ = NewClientPeerResolver(nil)
	}
	rp, err := passkeyauth.NewRelyingParty(passkeyauth.RelyingPartyOptions{Endpoint: endpoint, DisplayName: displayName})
	if err != nil {
		return nil, err
	}
	return &Runtime{Endpoint: endpoint, Store: store, rp: rp, Sessions: sessions, Ceremonies: passkeyauth.NewCeremonies(nil, nil), MCPOAuthReturns: passkeyauth.NewCeremonies(nil, nil), Bootstrap: bootstrap, Recovery: recovery, Limiter: NewAuthLimiter(nil), peerResolver: peerResolver}, nil
}

func (s *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/auth/login", s.handlePasskeyPage)
	mux.HandleFunc("/auth/setup", s.handlePasskeyPage)
	mux.HandleFunc("/auth/recover", s.handlePasskeyPage)
	mux.HandleFunc("/auth/native/", s.handleNativeHandoff)
	mux.HandleFunc("/api/auth/native/authorize", s.handleNativeAuthorize)
	mux.HandleFunc("/api/auth/native/redeem", s.handleNativeRedeem)
	mux.HandleFunc("/api/auth/bootstrap/verify", s.handleBootstrapVerify)
	mux.HandleFunc("/api/auth/bootstrap/register/begin", s.handleBootstrapRegisterBegin)
	mux.HandleFunc("/api/auth/bootstrap/register/finish", s.handleBootstrapRegisterFinish)
	mux.HandleFunc("/api/auth/recovery/verify", s.handleRecoveryVerify)
	mux.HandleFunc("/api/auth/recovery/register/begin", s.handleRecoveryRegisterBegin)
	mux.HandleFunc("/api/auth/recovery/register/finish", s.handleRecoveryRegisterFinish)
	mux.HandleFunc("/api/auth/login/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("/api/auth/login/finish", s.handlePasskeyLoginFinish)
	mux.HandleFunc("/api/auth/reauth/begin", s.handlePasskeyReauthBegin)
	mux.HandleFunc("/api/auth/reauth/finish", s.handlePasskeyReauthFinish)
	mux.HandleFunc("/api/auth/session", s.handlePasskeySession)
	mux.HandleFunc("/api/auth/logout", s.handlePasskeyLogout)
	mux.HandleFunc("/api/auth/sessions/revoke-others", s.handlePasskeyRevokeOthers)
	mux.HandleFunc("/api/auth/credentials/register/begin", s.handleAdditionalRegisterBegin)
	mux.HandleFunc("/api/auth/credentials/register/finish", s.handleAdditionalRegisterFinish)
	mux.HandleFunc("/api/auth/credentials/", s.handleCredentialItem)
	mux.HandleFunc("/api/auth/credentials", s.handleCredentials)
}

func (s *Handler) passkeyAPIAllowed(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Origin")), s.passkey.Endpoint.Origin) || strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") || strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "same-site") {
			wire.WriteOpenAIError(w, http.StatusForbidden, "invalid_origin", "request origin is not allowed")
			return false
		}
	}
	if (strings.HasPrefix(r.URL.Path, "/api/auth/login/") || strings.HasPrefix(r.URL.Path, "/api/auth/bootstrap/") || strings.HasPrefix(r.URL.Path, "/api/auth/recovery/") || r.URL.Path == "/api/auth/native/redeem") && !s.passkey.Limiter.allow(s.passkey.peerResolver.peer(r)) {
		writeHubRateLimited(w)
		return false
	}
	return true
}
func hasJSONContentType(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(r.Header.Get("Content-Type")))
	return err == nil && strings.EqualFold(mediaType, "application/json")
}

func requireJSONPost(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		wire.WriteOpenAIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return false
	}
	if !hasJSONContentType(r) {
		wire.WriteOpenAIError(w, http.StatusUnsupportedMediaType, "invalid_content_type", "application/json is required")
		return false
	}
	return true
}
func decodeHubAuthJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if !hasJSONContentType(r) {
		wire.WriteOpenAIError(w, http.StatusUnsupportedMediaType, "invalid_content_type", "application/json is required")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, AuthBodyLimit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			wire.WriteOpenAIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "authentication request is too large")
			return false
		}
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request", "invalid authentication request")
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request", "invalid authentication request")
		return false
	}
	return true
}
func prepareWebAuthnBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if !hasJSONContentType(r) {
		wire.WriteOpenAIError(w, http.StatusUnsupportedMediaType, "invalid_content_type", "application/json is required")
		return false
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, AuthBodyLimit+1))
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request", "invalid authentication request")
		return false
	}
	if len(data) > AuthBodyLimit {
		wire.WriteOpenAIError(w, http.StatusRequestEntityTooLarge, "request_too_large", "authentication request is too large")
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request", "invalid authentication request")
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_request", "invalid authentication request")
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	r.ContentLength = int64(len(data))
	return true
}

func writeHubAuthJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Handler) handleBootstrapVerify(w http.ResponseWriter, r *http.Request) {
	if s.passkey.Store.CredentialCount() != 0 {
		http.NotFound(w, r)
		return
	}
	s.handleGrantVerify(w, r, s.passkey.Bootstrap, BootstrapCookieName)
}
func (s *Handler) handleRecoveryVerify(w http.ResponseWriter, r *http.Request) {
	if s.passkey.Store.CredentialCount() == 0 || s.passkey.Recovery == nil {
		http.NotFound(w, r)
		return
	}
	s.handleGrantVerify(w, r, s.passkey.Recovery, RecoveryCookieName)
}
func (s *Handler) handleGrantVerify(w http.ResponseWriter, r *http.Request, g *passkeyauth.Grants, cookieName string) {
	if !requireJSONPost(w, r) || !s.passkeyAPIAllowed(w, r) {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !decodeHubAuthJSON(w, r, &in) {
		return
	}
	if cookie, cookieErr := r.Cookie(s.cookieName(cookieName)); cookieErr == nil {
		if _, grantErr := g.Authenticate(cookie.Value); grantErr == nil {
			writeHubAuthJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
	}
	grant, err := g.Verify([]byte(in.Code))
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_grant", "invalid or expired setup credential")
		return
	}
	s.setShortCookie(w, cookieName, grant.Token)
	writeHubAuthJSON(w, http.StatusOK, map[string]any{"ok": true, "expires_at": grant.ExpiresAt})
}

func (s *Handler) grantFromCookie(r *http.Request, g *passkeyauth.Grants, name string) (string, string, error) {
	c, err := r.Cookie(s.cookieName(name))
	if err != nil {
		return "", "", passkeyauth.ErrInvalidGrant
	}
	id, err := g.Authenticate(c.Value)
	return id, c.Value, err
}
func (s *Handler) handleBootstrapRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if s.passkey.Store.CredentialCount() != 0 {
		http.NotFound(w, r)
		return
	}
	s.handleGrantRegisterBegin(w, r, s.passkey.Bootstrap, BootstrapCookieName, LoginCeremonyCookieName, passkeyauth.CeremonyBootstrap)
}
func (s *Handler) handleRecoveryRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if s.passkey.Store.CredentialCount() == 0 {
		http.NotFound(w, r)
		return
	}
	s.handleGrantRegisterBegin(w, r, s.passkey.Recovery, RecoveryCookieName, RegistrationCookieName, passkeyauth.CeremonyRecovery)
}
func (s *Handler) handleGrantRegisterBegin(w http.ResponseWriter, r *http.Request, g *passkeyauth.Grants, grantCookie, ceremonyCookie string, kind passkeyauth.CeremonyKind) {
	if !requireJSONPost(w, r) || !s.passkeyAPIAllowed(w, r) {
		return
	}
	grantID, _, err := s.grantFromCookie(r, g, grantCookie)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_grant", "invalid or expired setup session")
		return
	}
	var in struct {
		DisplayName string `json:"display_name"`
	}
	if !decodeHubAuthJSON(w, r, &in) {
		return
	}
	name, err := passkeyauth.NormalizeCredentialName(in.DisplayName)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_name", err.Error())
		return
	}
	options, data, err := s.passkey.rp.BeginRegistration(s.passkey.Store.User())
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusInternalServerError, "auth_error", "could not begin registration")
		return
	}
	ceremony, err := s.passkey.Ceremonies.Create(kind, s.passkey.peerResolver.peer(r), grantID, "", name, s.passkey.Store.User().WebAuthnID(), data)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusServiceUnavailable, "auth_capacity", err.Error())
		return
	}
	s.setShortCookie(w, ceremonyCookie, ceremony.CookieToken)
	writeHubAuthJSON(w, http.StatusOK, options)
}
func (s *Handler) handleBootstrapRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if s.passkey.Store.CredentialCount() != 0 {
		wire.WriteOpenAIError(w, http.StatusConflict, "already_configured", "the first passkey was already enrolled")
		return
	}
	s.handleGrantRegisterFinish(w, r, s.passkey.Bootstrap, BootstrapCookieName, LoginCeremonyCookieName, passkeyauth.CeremonyBootstrap, true)
}
func (s *Handler) handleRecoveryRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if s.passkey.Store.CredentialCount() == 0 {
		http.NotFound(w, r)
		return
	}
	s.handleGrantRegisterFinish(w, r, s.passkey.Recovery, RecoveryCookieName, RegistrationCookieName, passkeyauth.CeremonyRecovery, false)
}
func (s *Handler) handleGrantRegisterFinish(w http.ResponseWriter, r *http.Request, g *passkeyauth.Grants, grantCookie, ceremonyCookie string, kind passkeyauth.CeremonyKind, bootstrap bool) {
	if !requireJSONPost(w, r) || !s.passkeyAPIAllowed(w, r) {
		return
	}
	grantID, grantToken, err := s.grantFromCookie(r, g, grantCookie)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_grant", "invalid setup session")
		return
	}
	cc, err := r.Cookie(s.cookieName(ceremonyCookie))
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_ceremony", "invalid registration ceremony")
		return
	}
	ceremony, err := s.passkey.Ceremonies.Consume(cc.Value, kind, grantID, "")
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_ceremony", "invalid registration ceremony")
		return
	}
	admin := s.passkey.Store.User()
	if !bytes.Equal(ceremony.UserHandle, admin.WebAuthnID()) {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_ceremony", "invalid registration ceremony")
		return
	}
	var browserResponse protocol.CredentialCreationResponse
	if !prepareWebAuthnBody(w, r, &browserResponse) {
		return
	}
	credential, err := s.passkey.rp.FinishRegistration(admin, ceremony.Data, r)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_credential", "passkey registration failed")
		return
	}
	s.passkey.grantCommitMu.Lock()
	defer s.passkey.grantCommitMu.Unlock()
	if activeID, authErr := g.Authenticate(grantToken); authErr != nil || activeID != grantID {
		wire.WriteOpenAIError(w, http.StatusConflict, "grant_consumed", "the enrollment grant was already used")
		return
	}
	var saved passkeyauth.Credential
	if bootstrap {
		saved, err = s.passkey.Store.CommitFirstCredential(credential, ceremony.Meta)
	} else {
		saved, err = s.passkey.Store.AddCredential(credential, ceremony.Meta)
	}
	if errors.Is(err, passkeyauth.ErrFirstCredentialExists) {
		wire.WriteOpenAIError(w, http.StatusConflict, "already_configured", "the first passkey was already enrolled")
		return
	}
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusConflict, "credential_conflict", err.Error())
		return
	}
	_ = g.Consume(grantToken)
	s.ClearCookie(w, grantCookie)
	s.ClearCookie(w, ceremonyCookie)
	if bootstrap {
		issued, err := s.passkey.Sessions.Create(saved.RecordID)
		if err != nil {
			s.writePasskeySessionCreateError(w, err)
			return
		}
		returnPath := s.passkey.Endpoint.SafeReturnPath(r.URL.Query().Get("return"))
		s.grantNativeApprovalForReturn(issued, returnPath)
		s.SetSessionCookie(w, issued)
		writeHubAuthJSON(w, http.StatusCreated, map[string]any{"ok": true, "redirect": returnPath})
	} else {
		log.Printf("Passkey recovery enrolled a replacement credential")
		writeHubAuthJSON(w, http.StatusCreated, map[string]any{"ok": true, "redirect": s.publicPath("/auth/login")})
	}
}

func (s *Handler) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	s.handleLoginBegin(w, r, passkeyauth.CeremonyLogin, LoginCeremonyCookieName, "")
}
func requireHubOperatorSession(w http.ResponseWriter, r *http.Request) (passkeyauth.Principal, bool) {
	p, ok := Principal(r)
	if !ok || p.SessionID == "" {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_session", "Browser session is required")
		return passkeyauth.Principal{}, false
	}
	return p, true
}

func (s *Handler) handlePasskeyReauthBegin(w http.ResponseWriter, r *http.Request) {
	p, ok := requireHubOperatorSession(w, r)
	if !ok {
		return
	}
	s.handleLoginBegin(w, r, passkeyauth.CeremonyReauth, ReauthCookieName, p.SessionID)
}
func (s *Handler) handleLoginBegin(w http.ResponseWriter, r *http.Request, kind passkeyauth.CeremonyKind, cookieName, sessionID string) {
	if !requireJSONPost(w, r) || !s.passkeyAPIAllowed(w, r) {
		return
	}
	if s.passkey.Store.CredentialCount() == 0 {
		wire.WriteOpenAIError(w, http.StatusConflict, "setup_required", "first-passkey setup is required")
		return
	}
	var in struct {
		ReturnPath string `json:"return_path"`
	}
	if !decodeHubAuthJSON(w, r, &in) {
		return
	}
	options, data, err := s.passkey.rp.BeginLogin(s.passkey.Store.User())
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusInternalServerError, "auth_error", "could not begin passkey authentication")
		return
	}
	returnPath := s.passkey.Endpoint.SafeReturnPath(in.ReturnPath)
	if !s.web && kind == passkeyauth.CeremonyLogin {
		returnPath = mcpweb.HubOAuthReturnPath(s.basePath, returnPath, in.ReturnPath)
	}
	ceremony, err := s.passkey.Ceremonies.Create(kind, s.passkey.peerResolver.peer(r), "", sessionID, returnPath, s.passkey.Store.User().WebAuthnID(), data)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusServiceUnavailable, "auth_capacity", err.Error())
		return
	}
	s.setShortCookie(w, cookieName, ceremony.CookieToken)
	writeHubAuthJSON(w, http.StatusOK, options)
}

func (s *Handler) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	s.handleLoginFinish(w, r, passkeyauth.CeremonyLogin, LoginCeremonyCookieName, false)
}
func (s *Handler) handlePasskeyReauthFinish(w http.ResponseWriter, r *http.Request) {
	s.handleLoginFinish(w, r, passkeyauth.CeremonyReauth, ReauthCookieName, true)
}
func (s *Handler) handleLoginFinish(w http.ResponseWriter, r *http.Request, kind passkeyauth.CeremonyKind, cookieName string, reauth bool) {
	if !requireJSONPost(w, r) || !s.passkeyAPIAllowed(w, r) {
		return
	}
	sessionID := ""
	var principal passkeyauth.Principal
	if reauth {
		var ok bool
		principal, ok = requireHubOperatorSession(w, r)
		if !ok {
			return
		}
		sessionID = principal.SessionID
	}
	cookie, err := r.Cookie(s.cookieName(cookieName))
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_ceremony", "invalid authentication ceremony")
		return
	}
	ceremony, err := s.passkey.Ceremonies.Consume(cookie.Value, kind, "", sessionID)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_ceremony", "invalid authentication ceremony")
		return
	}
	admin := s.passkey.Store.User()
	if !bytes.Equal(ceremony.UserHandle, admin.WebAuthnID()) {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_ceremony", "invalid authentication ceremony")
		return
	}
	var browserResponse protocol.CredentialAssertionResponse
	if !prepareWebAuthnBody(w, r, &browserResponse) {
		return
	}
	credential, err := s.passkey.rp.FinishLogin(admin, ceremony.Data, r)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_assertion", "passkey authentication failed")
		return
	}
	reportedCount := credential.Authenticator.SignCount
	if authenticatorData := []byte(browserResponse.AssertionResponse.AuthenticatorData); len(authenticatorData) >= 37 {
		reportedCount = binary.BigEndian.Uint32(authenticatorData[33:37])
	}
	saved, err := s.passkey.Store.UpdateAfterAssertion(credential, reportedCount)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_assertion", "passkey authentication failed")
		return
	}
	s.ClearCookie(w, cookieName)
	if reauth {
		if err := s.passkey.Sessions.GrantRecentAuth(principal); err != nil {
			wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_session", "invalid session")
			return
		}
		writeHubAuthJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	issued, err := s.passkey.Sessions.Create(saved.RecordID)
	if err != nil {
		s.writePasskeySessionCreateError(w, err)
		return
	}
	s.grantNativeApprovalForReturn(issued, ceremony.Meta)
	s.SetSessionCookie(w, issued)
	writeHubAuthJSON(w, http.StatusOK, map[string]any{"ok": true, "redirect": ceremony.Meta})
}

// grantNativeApprovalForReturn lets a passkey login or first-passkey setup that
// returns to a native-app approval page approve that one sign-in (bound to its
// challenge) without a second prompt. It grants nothing else, and the page still requires an
// explicit same-origin approval POST.
func (s *Handler) grantNativeApprovalForReturn(issued passkeyauth.IssuedSession, returnPath string) {
	challenge, ok := strings.CutPrefix(returnPath, s.publicPath(nativeHandoffPrefix))
	if ok && validNativeChallenge(challenge) {
		_ = s.passkey.Sessions.GrantNativeApproval(passkeyauth.Principal{SessionID: issued.Info.ID, CredentialRecordID: issued.Info.CredentialRecordID}, challenge)
	}
}

func (s *Handler) writePasskeySessionCreateError(w http.ResponseWriter, err error) {
	if errors.Is(err, passkeyauth.ErrSessionCapacity) {
		wire.WriteOpenAIError(w, http.StatusServiceUnavailable, "session_capacity", "session capacity reached; remove the sessions file to sign out all browsers")
		return
	}
	log.Printf("passkey session creation failed: %v", err)
	wire.WriteOpenAIError(w, http.StatusInternalServerError, "session_store_error", "session could not be durably created")
}

func (s *Handler) handlePasskeySession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	p, ok := Principal(r)
	if !ok || p.SessionID == "" {
		w.Header().Set("X-Term-LLM-Login-URL", s.publicPath("/auth/login"))
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_session", "Passkey authentication is required")
		return
	}
	info, err := s.passkey.Sessions.Info(p)
	if err != nil {
		w.Header().Set("X-Term-LLM-Login-URL", s.publicPath("/auth/login"))
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_session", "Passkey authentication is required")
		return
	}
	writeHubAuthJSON(w, http.StatusOK, map[string]any{"administrator": s.passkey.Store.User().Name, "session": info, "recently_authenticated": s.passkey.Sessions.HasRecentAuth(p), "active_sessions": s.passkey.Sessions.Count()})
}
func (s *Handler) handlePasskeyLogout(w http.ResponseWriter, r *http.Request) {
	if !requireJSONPost(w, r) || !s.passkeyAPIAllowed(w, r) {
		return
	}
	p, ok := requireHubOperatorSession(w, r)
	if !ok {
		return
	}
	if err := s.passkey.Sessions.Logout(p); err != nil {
		s.ClearCookie(w, SessionCookieName)
		if errors.Is(err, passkeyauth.ErrInvalidSession) {
			wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_session", "invalid session")
		} else {
			log.Printf("passkey session logout persistence failed: %v", err)
			wire.WriteOpenAIError(w, http.StatusInternalServerError, "session_store_error", "session could not be durably revoked")
		}
		return
	}
	s.ClearCookie(w, SessionCookieName)
	writeHubAuthJSON(w, http.StatusOK, map[string]any{"ok": true, "redirect": s.publicPath("/auth/login")})
}
func (s *Handler) handlePasskeyRevokeOthers(w http.ResponseWriter, r *http.Request) {
	if !requireJSONPost(w, r) || !s.passkeyAPIAllowed(w, r) {
		return
	}
	p, ok := requireHubOperatorSession(w, r)
	if !ok {
		return
	}
	n, err := s.passkey.Sessions.RevokeOthers(p)
	if err != nil {
		if errors.Is(err, passkeyauth.ErrInvalidSession) {
			wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_session", "invalid session")
		} else {
			log.Printf("passkey session revocation persistence failed: %v", err)
			wire.WriteOpenAIError(w, http.StatusInternalServerError, "session_store_error", "sessions could not be durably revoked")
		}
		return
	}
	writeHubAuthJSON(w, http.StatusOK, map[string]any{"revoked": n})
}

type publicCredential struct {
	RecordID    string    `json:"record_id"`
	DisplayName string    `json:"display_name"`
	Transports  any       `json:"transports"`
	CreatedAt   time.Time `json:"created_at"`
	LastUsedAt  time.Time `json:"last_used_at"`
}

func (s *Handler) handleCredentials(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if _, ok := requireHubOperatorSession(w, r); !ok {
		return
	}
	out := []publicCredential{}
	for _, c := range s.passkey.Store.Credentials() {
		out = append(out, publicCredential{c.RecordID, c.DisplayName, c.WebAuthn.Transport, c.CreatedAt, c.LastUsedAt})
	}
	writeHubAuthJSON(w, http.StatusOK, map[string]any{"credentials": out})
}
func (s *Handler) handleCredentialItem(w http.ResponseWriter, r *http.Request) {
	if !s.passkeyAPIAllowed(w, r) {
		return
	}
	p, ok := requireHubOperatorSession(w, r)
	if !ok {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/auth/credentials/")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodPatch:
		var in struct {
			DisplayName string `json:"display_name"`
		}
		if !decodeHubAuthJSON(w, r, &in) {
			return
		}
		c, err := s.passkey.Store.RenameCredential(id, in.DisplayName)
		if err != nil {
			wire.WriteOpenAIError(w, http.StatusBadRequest, "credential_error", err.Error())
			return
		}
		writeHubAuthJSON(w, http.StatusOK, publicCredential{c.RecordID, c.DisplayName, c.WebAuthn.Transport, c.CreatedAt, c.LastUsedAt})
	case http.MethodDelete:
		if err := s.passkey.Sessions.ConsumeRecentAuth(p); err != nil {
			wire.WriteOpenAIError(w, http.StatusForbidden, "recent_auth_required", err.Error())
			return
		}
		c, err := s.passkey.Store.DeleteCredential(id)
		if err != nil {
			wire.WriteOpenAIError(w, http.StatusConflict, "credential_error", err.Error())
			return
		}
		if _, err := s.passkey.Sessions.RevokeCredential(c.RecordID); err != nil {
			log.Printf("passkey credential session revocation persistence failed: %v", err)
			wire.WriteOpenAIError(w, http.StatusInternalServerError, "session_store_error", "credential removed, but its sessions could not be durably revoked")
			return
		}
		writeHubAuthJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		w.Header().Set("Allow", "PATCH, DELETE")
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}
func (s *Handler) handleAdditionalRegisterBegin(w http.ResponseWriter, r *http.Request) {
	if !requireJSONPost(w, r) || !s.passkeyAPIAllowed(w, r) {
		return
	}
	p, ok := requireHubOperatorSession(w, r)
	if !ok {
		return
	}
	if !s.passkey.Sessions.HasRecentAuth(p) {
		wire.WriteOpenAIError(w, http.StatusForbidden, "recent_auth_required", passkeyauth.ErrRecentAuthRequired.Error())
		return
	}
	var in struct {
		DisplayName string `json:"display_name"`
	}
	if !decodeHubAuthJSON(w, r, &in) {
		return
	}
	name, err := passkeyauth.NormalizeCredentialName(in.DisplayName)
	if err != nil {
		wire.WriteOpenAIError(w, http.StatusBadRequest, "invalid_name", err.Error())
		return
	}
	options, data, err := s.passkey.rp.BeginRegistration(s.passkey.Store.User())
	if err != nil {
		wire.WriteOpenAIError(w, 500, "auth_error", "could not begin registration")
		return
	}
	ceremony, err := s.passkey.Ceremonies.Create(passkeyauth.CeremonyAddCredential, s.passkey.peerResolver.peer(r), "", p.SessionID, name, s.passkey.Store.User().WebAuthnID(), data)
	if err != nil {
		wire.WriteOpenAIError(w, 503, "auth_capacity", err.Error())
		return
	}
	s.setShortCookie(w, RegistrationCookieName, ceremony.CookieToken)
	writeHubAuthJSON(w, 200, options)
}
func (s *Handler) handleAdditionalRegisterFinish(w http.ResponseWriter, r *http.Request) {
	if !requireJSONPost(w, r) || !s.passkeyAPIAllowed(w, r) {
		return
	}
	p, ok := requireHubOperatorSession(w, r)
	if !ok {
		return
	}
	cookie, err := r.Cookie(s.cookieName(RegistrationCookieName))
	if err != nil {
		wire.WriteOpenAIError(w, 401, "invalid_ceremony", "invalid registration ceremony")
		return
	}
	ceremony, err := s.passkey.Ceremonies.Consume(cookie.Value, passkeyauth.CeremonyAddCredential, "", p.SessionID)
	if err != nil {
		wire.WriteOpenAIError(w, 401, "invalid_ceremony", "invalid registration ceremony")
		return
	}
	admin := s.passkey.Store.User()
	if !bytes.Equal(ceremony.UserHandle, admin.WebAuthnID()) {
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_ceremony", "invalid registration ceremony")
		return
	}
	var browserResponse protocol.CredentialCreationResponse
	if !prepareWebAuthnBody(w, r, &browserResponse) {
		return
	}
	credential, err := s.passkey.rp.FinishRegistration(admin, ceremony.Data, r)
	if err != nil {
		wire.WriteOpenAIError(w, 400, "invalid_credential", "passkey registration failed")
		return
	}
	if err := s.passkey.Sessions.ConsumeRecentAuth(p); err != nil {
		wire.WriteOpenAIError(w, http.StatusForbidden, "recent_auth_required", err.Error())
		return
	}
	saved, err := s.passkey.Store.AddCredential(credential, ceremony.Meta)
	if err != nil {
		wire.WriteOpenAIError(w, 409, "credential_conflict", err.Error())
		return
	}
	s.ClearCookie(w, RegistrationCookieName)
	writeHubAuthJSON(w, 201, publicCredential{saved.RecordID, saved.DisplayName, saved.WebAuthn.Transport, saved.CreatedAt, saved.LastUsedAt})
}

func (s *Handler) setShortCookie(w http.ResponseWriter, name, value string) {
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(name), Value: value, Path: s.passkey.Endpoint.CookiePath, HttpOnly: true, Secure: s.passkey.Endpoint.Secure, SameSite: http.SameSiteStrictMode, MaxAge: 300, Expires: time.Now().Add(5 * time.Minute)})
}
func (s *Handler) SetSessionCookie(w http.ResponseWriter, issued passkeyauth.IssuedSession) {
	max := int(s.passkey.Sessions.Lifetimes().Absolute.Seconds())
	if max < 1 {
		max = 1
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(SessionCookieName), Value: issued.Token, Path: s.passkey.Endpoint.CookiePath, HttpOnly: true, Secure: s.passkey.Endpoint.Secure, SameSite: http.SameSiteStrictMode, MaxAge: max, Expires: issued.Info.AbsoluteExpiresAt})
}
func (s *Handler) ClearCookie(w http.ResponseWriter, name string) {
	path := s.publicPath("/")
	if s.passkey != nil {
		path = s.passkey.Endpoint.CookiePath
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(name), Value: "", Path: path, HttpOnly: true, Secure: s.passkey != nil && s.passkey.Endpoint.Secure, SameSite: http.SameSiteStrictMode, MaxAge: -1, Expires: time.Unix(1, 0)})
}

func (s *Handler) Auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Web passkeys are same-origin only. Never forward anonymous preflights
		// into widget or extension proxies, even if those accept arbitrary verbs.
		if s.web && r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		setPasskeyAuthResponseHeaders(w, r.URL.Path)
		r = r.WithContext(context.WithValue(r.Context(), ExpectedOriginKey{}, s.passkey.Endpoint.Origin))
		s.clearLegacyAuthCookie(w, r)
		if rejectInvalidNativeHandoff(w, r) {
			return
		}
		if (r.Method == http.MethodOptions && !s.web) || r.URL.Path == "/healthz" || (s.bypass != nil && s.bypass(r)) || passkeyPublicRoute(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		p, ok := s.AuthenticateRequest(r)
		if !s.web && mcpweb.IsHubOAuthCallback(r.URL.Path) {
			oauth := mcpweb.HubOAuth{Endpoint: s.passkey.Endpoint, Returns: s.passkey.MCPOAuthReturns,
				Peer: s.passkey.peerResolver.peer, BootstrapAvailable: s.bootstrapAvailable}
			var forward http.Handler
			if ok {
				r, forward = WithPrincipal(r, p), next
			}
			oauth.ServeCallback(w, r, forward, p.SessionID != "")
			return
		}
		if ok {
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions && p.SessionID != "" {
				w.Header().Add("Vary", "Origin")
				if !s.passkeyAPIAllowed(w, r) {
					return
				}
			}
			r = WithPrincipal(r, p)
			if s.prepare != nil {
				r = s.prepare(r)
			}
			next.ServeHTTP(w, r)
			return
		}
		if s.redirectNativeHandoffLogin(w, r) {
			return
		}
		if apphub.ShouldRenderLogin(r) {
			// Login only restores paths; do not copy untrusted queries into a second URL.
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			returnPath := s.passkey.Endpoint.SafeReturnPath(s.publicPath(r.URL.EscapedPath()))
			target := s.publicPath("/auth/login") + "?return=" + url.QueryEscape(returnPath)
			if s.bootstrapAvailable(r) {
				target = s.publicPath("/auth/setup")
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		if !s.web && strings.HasPrefix(r.URL.Path, "/node/") {
			w.Header().Set("X-Term-LLM-Login-URL", s.publicPath("/auth/login"))
			wire.WriteOpenAIError(w, http.StatusUnauthorized, "hub_auth_required", "Hub passkey authentication is required")
			return
		}
		w.Header().Set("X-Term-LLM-Login-URL", s.publicPath("/auth/login"))
		wire.WriteOpenAIError(w, http.StatusUnauthorized, "invalid_session", "Passkey authentication is required")
	})
}

func (s *Handler) clearLegacyAuthCookie(w http.ResponseWriter, r *http.Request) {
	legacyName := apphub.AuthCookieName
	if s.web {
		legacyName = "term_llm_token"
	}
	legacy, err := r.Cookie(legacyName)
	if err != nil || legacy.Value == "" {
		return
	}
	if !s.web {
		s.ClearCookie(w, legacyName)
		return
	}
	// The old Web cookie was scoped without a trailing slash (plus an
	// older image-only cookie), unlike the new session cookie.
	for _, path := range []string{s.basePath, s.basePath + "/images"} {
		http.SetCookie(w, &http.Cookie{Name: legacyName, Path: path, MaxAge: -1, HttpOnly: true, Secure: s.passkey.Endpoint.Secure, SameSite: http.SameSiteStrictMode})
	}
}

func setPasskeyAuthResponseHeaders(w http.ResponseWriter, path string) {
	if strings.HasPrefix(path, "/api/auth/") {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Add("Vary", "Origin")
	} else if strings.HasPrefix(path, nativeHandoffPrefix) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
	}
}

// rejectInvalidNativeHandoff runs before authentication so malformed
// challenges fail fast instead of being round-tripped through login.
func rejectInvalidNativeHandoff(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, nativeHandoffPrefix) || validNativeChallenge(strings.TrimPrefix(r.URL.Path, nativeHandoffPrefix)) {
		return false
	}
	http.Error(w, "invalid native login challenge", http.StatusBadRequest)
	return true
}

// redirectNativeHandoffLogin sends unauthenticated handoff visits through
// setup or login, returning to the approval page without any query string.
func (s *Handler) redirectNativeHandoffLogin(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, nativeHandoffPrefix) || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return false
	}
	returnPath := url.QueryEscape(s.passkey.Endpoint.SafeReturnPath(s.publicPath(r.URL.Path)))
	target := s.publicPath("/auth/login") + "?return=" + returnPath
	if s.bootstrapAvailable(r) {
		target = s.publicPath("/auth/setup") + "?return=" + returnPath
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
	return true
}

func passkeyPublicRoute(path string) bool {
	switch path {
	case "/auth/login", "/auth/setup", "/auth/recover", "/dist/hub.js", "/dist/hub.css",
		"/api/auth/login/begin", "/api/auth/login/finish", "/api/auth/native/redeem",
		"/api/auth/bootstrap/verify", "/api/auth/bootstrap/register/begin", "/api/auth/bootstrap/register/finish",
		"/api/auth/recovery/verify", "/api/auth/recovery/register/begin", "/api/auth/recovery/register/finish":
		return true
	default:
		return false
	}
}
func (s *Handler) AuthenticateRequest(r *http.Request) (passkeyauth.Principal, bool) {
	if c, err := r.Cookie(s.cookieName(SessionCookieName)); err == nil {
		if p, err := s.passkey.Sessions.Authenticate(c.Value); err == nil {
			return p, true
		}
	}
	if s.token != nil && apphub.TokenMatches(s.token(), apphub.BearerTokenFromHeader(r)) {
		return passkeyauth.Principal{CredentialRecordID: "bearer"}, true
	}
	return passkeyauth.Principal{}, false
}

func WithPrincipal(r *http.Request, p passkeyauth.Principal) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), hubPrincipalKey{}, p))
}
