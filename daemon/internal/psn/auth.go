package psn

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/davidlockwood/ps5_chat/daemon/internal/vault"
)

// CreateMobileDeviceID builds a PlayStation App mobile DUID so sessionManager/v2
// and rtcBridge/v1 accept the issued JWT. Uses random per-install bytes only.
func CreateMobileDeviceID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	instance := fmt.Sprintf("%030s", hex.EncodeToString(b))
	desc := []byte(":   PS5Chat:Steam Deck")
	suffix := make([]byte, len(desc)+16)
	copy(suffix, desc)
	return "00000007000801a8" + instance + hex.EncodeToString(suffix)
}

const (
	DefaultAuthBaseURL  = "https://ca.account.sony.com"
	psnOAuthClientID    = "09515159-7237-4370-9b40-3806e67c0891"
	psnOAuthRedirectURI = "com.scee.psxandroid.scecompcall://redirect"
	psnOAuthScope       = "psn:mobile.v2.core psn:clientapp"
	psnOAuthBasicAuth   = "MDk1MTUxNTktNzIzNy00MzcwLTliNDAtMzgwNmU2N2MwODkxOnVjUGprYTV0bnRCMktxc1A="
	refreshWindow       = 60 * time.Second
)

var (
	ErrNotAuthenticated = errors.New("psn: not authenticated")
	ErrAuthFailed       = errors.New("psn: authentication failed")
)

type AuthManager struct {
	mu          sync.Mutex
	vault       *vault.Vault
	httpClient  *HTTPClient
	authBaseURL string
	cached      *vault.Credentials
}

type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

func NewAuthManager(v *vault.Vault, httpClient *HTTPClient, authBaseURL string) *AuthManager {
	if authBaseURL == "" {
		authBaseURL = DefaultAuthBaseURL
	}
	if httpClient == nil {
		httpClient = NewHTTPClient(nil)
	}
	return &AuthManager{
		vault:       v,
		httpClient:  httpClient,
		authBaseURL: strings.TrimRight(authBaseURL, "/"),
	}
}

func (a *AuthManager) IsAuthenticated() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cached != nil && a.cached.RefreshToken != "" {
		return true
	}
	creds, err := a.vault.Load()
	if err != nil || (creds.AccessToken == "" && creds.RefreshToken == "") {
		return false
	}
	a.cached = &creds
	return true
}

func (a *AuthManager) ExchangeNPSSO(ctx context.Context, npsso string) (vault.Credentials, error) {
	npsso = strings.TrimSpace(npsso)
	if npsso == "" {
		return vault.Credentials{}, fmt.Errorf("%w: empty npsso", ErrAuthFailed)
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	deviceID := ""
	if a.cached != nil && a.cached.DeviceID != "" {
		deviceID = a.cached.DeviceID
	} else {
		deviceID = CreateMobileDeviceID()
	}

	code, err := a.fetchAuthCode(ctx, npsso, deviceID)
	if err != nil {
		return vault.Credentials{}, err
	}

	form := url.Values{
		"code":         {code},
		"redirect_uri": {psnOAuthRedirectURI},
		"grant_type":   {"authorization_code"},
		"token_format": {"jwt"},
	}
	tok, err := a.requestToken(ctx, form)
	if err != nil {
		return vault.Credentials{}, err
	}

	creds := vault.Credentials{
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		NPSSO:        npsso,
		DeviceID:     deviceID,
		ExpiresAt:    time.Now().UTC().Add(time.Duration(tok.ExpiresIn) * time.Second),
	}
	if err := a.vault.Save(creds); err != nil {
		return vault.Credentials{}, fmt.Errorf("psn: save credentials: %w", err)
	}
	a.cached = &creds
	return creds, nil
}

func (a *AuthManager) AccessToken(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.cached == nil {
		creds, err := a.vault.Load()
		if err != nil {
			if errors.Is(err, vault.ErrVaultNotFound) || errors.Is(err, vault.ErrVaultCorrupted) {
				return "", ErrNotAuthenticated
			}
			return "", err
		}
		a.cached = &creds
	}

	if a.cached.AccessToken != "" && time.Now().UTC().Add(refreshWindow).Before(a.cached.ExpiresAt) {
		return a.cached.AccessToken, nil
	}

	if a.cached.RefreshToken == "" {
		return "", ErrNotAuthenticated
	}

	form := url.Values{
		"refresh_token": {a.cached.RefreshToken},
		"grant_type":    {"refresh_token"},
		"scope":         {psnOAuthScope},
		"token_format":  {"jwt"},
	}
	tok, err := a.requestToken(ctx, form)
	if err != nil {
		// Fall back to re-exchanging the saved NPSSO cookie if the refresh token fails.
		if a.cached.NPSSO != "" {
			deviceID := a.cached.DeviceID
			if deviceID == "" {
				deviceID = CreateMobileDeviceID()
			}
			fbCtx, fbCancel := context.WithTimeout(ctx, 4*time.Second)
			defer fbCancel()
			if code, codeErr := a.fetchAuthCode(fbCtx, a.cached.NPSSO, deviceID); codeErr == nil {
				authForm := url.Values{
					"code":         {code},
					"redirect_uri": {psnOAuthRedirectURI},
					"grant_type":   {"authorization_code"},
					"token_format": {"jwt"},
				}
				if fallbackTok, tokErr := a.requestToken(fbCtx, authForm); tokErr == nil {
					updated := vault.Credentials{
						AccessToken:  fallbackTok.AccessToken,
						RefreshToken: fallbackTok.RefreshToken,
						NPSSO:        a.cached.NPSSO,
						DeviceID:     deviceID,
						ExpiresAt:    time.Now().UTC().Add(time.Duration(fallbackTok.ExpiresIn) * time.Second),
					}
					if updated.RefreshToken == "" {
						updated.RefreshToken = a.cached.RefreshToken
					}
					if saveErr := a.vault.Save(updated); saveErr != nil {
						return "", fmt.Errorf("psn: persist re-authenticated token: %w", saveErr)
					}
					a.cached = &updated
					return updated.AccessToken, nil
				}
			}
		}
		return "", err
	}

	updated := vault.Credentials{
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		NPSSO:        a.cached.NPSSO,
		DeviceID:     a.cached.DeviceID,
		ExpiresAt:    time.Now().UTC().Add(time.Duration(tok.ExpiresIn) * time.Second),
	}
	if updated.RefreshToken == "" {
		updated.RefreshToken = a.cached.RefreshToken
	}
	if err := a.vault.Save(updated); err != nil {
		return "", fmt.Errorf("psn: persist refreshed token: %w", err)
	}
	a.cached = &updated
	return updated.AccessToken, nil
}

func (a *AuthManager) SignOut() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cached = nil
	return a.vault.Purge()
}

// AccountID decodes the numeric Sony account_id claim from the current JWT access token.
func (a *AuthManager) AccountID(ctx context.Context) (string, error) {
	tok, err := a.AccessToken(ctx)
	if err != nil {
		return "", err
	}
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return "", fmt.Errorf("psn: access token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("psn: decode jwt payload: %w", err)
	}
	var claims struct {
		AccountID json.RawMessage `json:"account_id"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || len(claims.AccountID) == 0 {
		return "", fmt.Errorf("psn: jwt missing account_id")
	}
	id := strings.Trim(string(claims.AccountID), `" `)
	if id == "" {
		return "", fmt.Errorf("psn: empty account_id in jwt")
	}
	return id, nil
}

func (a *AuthManager) fetchAuthCode(ctx context.Context, npsso, deviceID string) (string, error) {
	q := url.Values{
		"access_type":   {"offline"},
		"client_id":     {psnOAuthClientID},
		"redirect_uri":  {psnOAuthRedirectURI},
		"response_type": {"code"},
		"scope":         {psnOAuthScope},
		"duid":          {deviceID},
	}
	endpoint := a.authBaseURL + "/api/authz/v3/oauth/authorize?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Cookie", "npsso="+npsso)

	noRedirect := *a.httpClient.Base
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	tmpClient := NewHTTPClient(&noRedirect)
	tmpClient.MaxRetries = a.httpClient.MaxRetries
	tmpClient.BaseBackoff = a.httpClient.BaseBackoff

	resp, err := tmpClient.Do(ctx, req)
	if err != nil {
		return "", fmt.Errorf("%w: authorize request failed", ErrAuthFailed)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", fmt.Errorf("%w: authorize status %d without redirect", ErrAuthFailed, resp.StatusCode)
	}
	parsed, err := url.Parse(loc)
	if err != nil {
		return "", fmt.Errorf("%w: invalid redirect location", ErrAuthFailed)
	}
	code := parsed.Query().Get("code")
	if code == "" {
		return "", fmt.Errorf("%w: redirect missing auth code", ErrAuthFailed)
	}
	return code, nil
}

func (a *AuthManager) requestToken(ctx context.Context, form url.Values) (oauthTokenResponse, error) {
	endpoint := a.authBaseURL + "/api/authz/v3/oauth/token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthTokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Basic "+psnOAuthBasicAuth)

	resp, err := a.httpClient.Do(ctx, req)
	if err != nil {
		return oauthTokenResponse{}, fmt.Errorf("%w: token request failed", ErrAuthFailed)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return oauthTokenResponse{}, fmt.Errorf("%w: token endpoint returned status %d", ErrAuthFailed, resp.StatusCode)
	}

	var out oauthTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return oauthTokenResponse{}, fmt.Errorf("%w: decode token response", ErrAuthFailed)
	}
	if out.AccessToken == "" {
		return oauthTokenResponse{}, fmt.Errorf("%w: empty access token", ErrAuthFailed)
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 3600
	}
	return out, nil
}
