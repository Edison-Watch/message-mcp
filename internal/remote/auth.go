// Package remote serves message-mcp over HTTPS (MCP Streamable HTTP) with
// OAuth 2.1 bearer-token auth, following the MCP authorization spec: this
// server is a resource server; any OAuth/OIDC provider that supports dynamic
// client registration (WorkOS AuthKit, Auth0, ...) is the authorization server.
package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
)

// Config is read from the environment in remote mode.
type Config struct {
	PublicURL string   // https://message-mcp.example.com (no trailing slash)
	Issuer    string   // OAuth issuer, e.g. https://example.authkit.app or https://tenant.us.auth0.com/
	Audience  string   // expected "aud"; defaults to the MCP resource URL (PublicURL + "/mcp")
	JWKSURL   string   // optional; discovered from the issuer when empty
	Subjects  []string // token "sub" values allowed in (the single-owner phase)
	Scopes    []string // advertised in metadata; optional
}

func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ConfigFromEnv reads MESSAGE_MCP_PUBLIC_URL, MESSAGE_MCP_OAUTH_ISSUER,
// MESSAGE_MCP_OAUTH_AUDIENCE, MESSAGE_MCP_OAUTH_JWKS_URL,
// MESSAGE_MCP_ALLOWED_SUBJECTS and MESSAGE_MCP_OAUTH_SCOPES.
func ConfigFromEnv() (Config, error) {
	c := Config{
		PublicURL: strings.TrimRight(os.Getenv("MESSAGE_MCP_PUBLIC_URL"), "/"),
		Issuer:    os.Getenv("MESSAGE_MCP_OAUTH_ISSUER"),
		Audience:  os.Getenv("MESSAGE_MCP_OAUTH_AUDIENCE"),
		JWKSURL:   os.Getenv("MESSAGE_MCP_OAUTH_JWKS_URL"),
		Subjects:  splitList(os.Getenv("MESSAGE_MCP_ALLOWED_SUBJECTS")),
		Scopes:    splitList(os.Getenv("MESSAGE_MCP_OAUTH_SCOPES")),
	}
	if u, err := url.Parse(c.PublicURL); err != nil || u.Scheme != "https" || u.Host == "" {
		return c, errors.New("MESSAGE_MCP_PUBLIC_URL must be the server's https:// URL")
	}
	if c.Issuer == "" {
		return c, errors.New("MESSAGE_MCP_OAUTH_ISSUER is required (your OAuth provider's issuer URL)")
	}
	if len(c.Subjects) == 0 {
		// Without an allowlist, anyone who can sign up with the provider would
		// get a valid token for this account's messages.
		return c, errors.New("MESSAGE_MCP_ALLOWED_SUBJECTS is required: the OAuth subject IDs allowed to use this server")
	}
	if c.Audience == "" {
		c.Audience = c.ResourceURL()
	}
	return c, nil
}

// ResourceURL is the canonical MCP endpoint, used as the token audience.
func (c Config) ResourceURL() string { return c.PublicURL + "/mcp" }

func (c Config) metadataURL() string { return c.PublicURL + "/.well-known/oauth-protected-resource" }

// discoverJWKS finds the provider's signing keys from its OAuth or OIDC metadata.
func discoverJWKS(ctx context.Context, issuer string) (string, error) {
	for _, u := range metadataURLs(issuer) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			continue
		}
		var meta struct {
			JWKSURI string `json:"jwks_uri"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&meta)
		resp.Body.Close()
		if err == nil && resp.StatusCode == http.StatusOK && meta.JWKSURI != "" {
			return meta.JWKSURI, nil
		}
	}
	return "", fmt.Errorf("could not discover jwks_uri from %s; set MESSAGE_MCP_OAUTH_JWKS_URL", issuer)
}

// metadataURLs lists where an issuer's metadata may live: RFC 8414 inserts
// the well-known segment before the issuer's path; OIDC Discovery appends it.
// Issuers with a path (Better Auth's https://host/api/auth) differ between
// the two, so try both.
func metadataURLs(issuer string) []string {
	u, err := url.Parse(strings.TrimRight(issuer, "/"))
	if err != nil {
		return nil
	}
	origin, p := u.Scheme+"://"+u.Host, u.Path
	urls := []string{origin + "/.well-known/oauth-authorization-server" + p}
	if p != "" {
		urls = append(urls, origin+"/.well-known/openid-configuration"+p)
	}
	urls = append(urls, origin+p+"/.well-known/openid-configuration")
	if p != "" {
		urls = append(urls, origin+p+"/.well-known/oauth-authorization-server")
	}
	return urls
}

// Authenticator validates bearer tokens.
type Authenticator struct {
	cfg     Config
	keyfunc jwt.Keyfunc
}

func NewAuthenticator(ctx context.Context, cfg Config) (*Authenticator, error) {
	jwksURL := cfg.JWKSURL
	if jwksURL == "" {
		var err error
		if jwksURL, err = discoverJWKS(ctx, cfg.Issuer); err != nil {
			return nil, err
		}
	}
	kf, err := keyfunc.NewDefaultCtx(ctx, []string{jwksURL})
	if err != nil {
		return nil, fmt.Errorf("load signing keys from %s: %w", jwksURL, err)
	}
	return &Authenticator{cfg: cfg, keyfunc: kf.Keyfunc}, nil
}

// NewAuthenticatorWithKeyfunc is for tests.
func NewAuthenticatorWithKeyfunc(cfg Config, kf jwt.Keyfunc) *Authenticator {
	return &Authenticator{cfg: cfg, keyfunc: kf}
}

type ctxKey struct{}

// Subject returns the authenticated caller's subject, if any.
func Subject(ctx context.Context) string {
	s, _ := ctx.Value(ctxKey{}).(string)
	return s
}

func (a *Authenticator) challenge(w http.ResponseWriter, status int, code, desc string) {
	v := fmt.Sprintf(`Bearer resource_metadata=%q`, a.cfg.metadataURL())
	if code != "" {
		v += fmt.Sprintf(`, error=%q, error_description=%q`, code, desc)
	}
	w.Header().Set("WWW-Authenticate", v)
	http.Error(w, desc, status)
}

// Middleware requires a valid bearer token from an allowed subject.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		raw, ok := strings.CutPrefix(auth, "Bearer ")
		if !ok || raw == "" {
			a.challenge(w, http.StatusUnauthorized, "", "authorization required")
			return
		}
		claims := jwt.RegisteredClaims{}
		_, err := jwt.ParseWithClaims(raw, &claims, a.keyfunc,
			jwt.WithIssuer(a.cfg.Issuer),
			jwt.WithAudience(a.cfg.Audience),
			jwt.WithExpirationRequired(),
			jwt.WithLeeway(30*time.Second),
			jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "ES256", "ES384", "PS256", "EdDSA"}),
		)
		if err != nil {
			a.challenge(w, http.StatusUnauthorized, "invalid_token", "token is invalid or expired")
			return
		}
		if !slices.Contains(a.cfg.Subjects, claims.Subject) {
			a.challenge(w, http.StatusForbidden, "insufficient_scope", "this account is not allowed to use this server")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, claims.Subject)))
	})
}

// MetadataHandler serves RFC 9728 protected resource metadata.
func (a *Authenticator) MetadataHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		meta := map[string]any{
			"resource":                 a.cfg.ResourceURL(),
			"authorization_servers":    []string{a.cfg.Issuer},
			"bearer_methods_supported": []string{"header"},
			"resource_name":            "message-mcp",
		}
		if len(a.cfg.Scopes) > 0 {
			meta["scopes_supported"] = a.cfg.Scopes
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		_ = json.NewEncoder(w).Encode(meta)
	})
}
