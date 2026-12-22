package oauth

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"
)

const OAuthPKCEVerifierContextKey = "oauth_pkce_verifier"

// OAuthPKCEFlow stores server-side PKCE code_verifier and OIDC nonce in AuthFlow.Payload.
type OAuthPKCEFlow struct {
	CodeVerifier string `json:"code_verifier"`
	Nonce        string `json:"nonce"`
}

// FlexibleInt unmarshals JSON numbers (1800) as well as numeric strings ("1800").
type FlexibleInt int

func (f *FlexibleInt) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" || trimmed == `""` {
		*f = 0
		return nil
	}
	var num int
	if err := json.Unmarshal(data, &num); err == nil {
		*f = FlexibleInt(num)
		return nil
	}
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		str = strings.TrimSpace(str)
		if str == "" {
			*f = 0
			return nil
		}
		parsed, err := strconv.Atoi(str)
		if err != nil {
			return fmt.Errorf("invalid integer string %q: %w", str, err)
		}
		*f = FlexibleInt(parsed)
		return nil
	}
	return fmt.Errorf("cannot unmarshal %s into FlexibleInt", trimmed)
}

// ScopesIncludeOpenID reports whether a whitespace-delimited scope list includes "openid".
func ScopesIncludeOpenID(scopes string) bool {
	for _, token := range strings.Fields(scopes) {
		if strings.EqualFold(token, "openid") {
			return true
		}
	}
	return false
}

// NewOAuthPKCEFlow creates a fresh PKCE code_verifier and cryptographically random OIDC nonce.
func NewOAuthPKCEFlow() (*OAuthPKCEFlow, error) {
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return nil, err
	}
	return &OAuthPKCEFlow{
		CodeVerifier: oauth2.GenerateVerifier(),
		Nonce:        hex.EncodeToString(nonceBytes),
	}, nil
}

// BuildAuthorizationURL builds an OIDC authorization URL with exactly 8 parameters:
// response_type, client_id, redirect_uri, scope, state, nonce, code_challenge, code_challenge_method.
func (f *OAuthPKCEFlow) BuildAuthorizationURL(authEndpoint, clientID, redirectURI, scopes, state string) (string, error) {
	if f == nil || f.CodeVerifier == "" || f.Nonce == "" {
		return "", errors.New("pkce flow is not initialized")
	}
	parsed, err := url.Parse(strings.TrimSpace(authEndpoint))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("invalid authorization endpoint")
	}
	q := parsed.Query()
	q.Set("response_type", "code")
	q.Set("client_id", strings.TrimSpace(clientID))
	q.Set("redirect_uri", strings.TrimSpace(redirectURI))
	if trimmedScopes := strings.TrimSpace(scopes); trimmedScopes != "" {
		q.Set("scope", trimmedScopes)
	}
	q.Set("state", state)
	q.Set("nonce", f.Nonce)
	q.Set("code_challenge", oauth2.S256ChallengeFromVerifier(f.CodeVerifier))
	q.Set("code_challenge_method", "S256")
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}

// PKCEVerifierFromContext extracts the stored PKCE code_verifier for the current OAuth callback.
func PKCEVerifierFromContext(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.GetString(OAuthPKCEVerifierContextKey))
}
