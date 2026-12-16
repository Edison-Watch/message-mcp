package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

const owner = "user_owner_123"

type fixture struct {
	srv  *httptest.Server
	cfg  Config
	key  *rsa.PrivateKey
	auth *Authenticator
}

func (f *fixture) authHook(fn func(*Authenticator)) { fn(f.auth) }

func newFixture(t *testing.T) *fixture { return newFixtureMode(t, ModeOAuth) }

func newFixtureMode(t *testing.T, mode string) *fixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{key: key}
	// Each subject gets its own server, which answers whoami with the subject
	// it was built for (not the request's), proving the routing.
	servers := map[string]*server.MCPServer{}
	mcpFor := func(_ context.Context, sub string) (*server.MCPServer, error) {
		if s := servers[sub]; s != nil {
			return s, nil
		}
		s := server.NewMCPServer("test", "0", server.WithToolCapabilities(false))
		s.AddTool(mcp.NewTool("whoami"), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcp.NewToolResultText("you are " + sub), nil
		})
		servers[sub] = s
		return s, nil
	}
	var h http.Handler
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(f.srv.Close)
	f.cfg = Config{Mode: mode, PublicURL: f.srv.URL, Issuer: "https://issuer.example/", Subjects: []string{owner}}
	f.cfg.Audience = f.cfg.ResourceURL()
	if mode == ModeEdisonJWT {
		f.cfg.Issuer, f.cfg.Audience = defaultEdisonIssuer, defaultEdisonAudience
	}
	f.auth = NewAuthenticatorWithKeyfunc(f.cfg, func(*jwt.Token) (any, error) { return &key.PublicKey, nil })
	h = Handler(mcpFor, f.auth, NewForms(f.cfg.PublicURL))
	return f
}

func (f *fixture) token(t *testing.T, mutate func(*jwt.RegisteredClaims)) string {
	t.Helper()
	c := jwt.RegisteredClaims{
		Issuer: f.cfg.Issuer, Subject: owner, Audience: jwt.ClaimStrings{f.cfg.Audience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)), IssuedAt: jwt.NewNumericDate(time.Now()),
	}
	if mutate != nil {
		mutate(&c)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, c)
	tok.Header["kid"] = "k1"
	s, err := tok.SignedString(f.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *fixture) post(t *testing.T, token string) *http.Response {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`
	req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestUnauthenticatedGetsSpecChallenge(t *testing.T) {
	f := newFixture(t)
	resp := f.post(t, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status %d", resp.StatusCode)
	}
	want := `resource_metadata="` + f.srv.URL + `/.well-known/oauth-protected-resource"`
	if got := resp.Header.Get("WWW-Authenticate"); !strings.Contains(got, want) {
		t.Fatalf("WWW-Authenticate = %q", got)
	}
}

func TestProtectedResourceMetadata(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		resp, err := http.Get(f.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		var meta map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&meta)
		resp.Body.Close()
		if meta["resource"] != f.srv.URL+"/mcp" || meta["authorization_servers"].([]any)[0] != f.cfg.Issuer {
			t.Fatalf("%s: %v", path, meta)
		}
	}
}

func TestBadTokensRejected(t *testing.T) {
	f := newFixture(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	forged, _ := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: f.cfg.Issuer, Subject: owner, Audience: jwt.ClaimStrings{f.cfg.Audience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}).SignedString(other)
	cases := map[string]struct {
		token string
		want  int
	}{
		"wrong audience": {f.token(t, func(c *jwt.RegisteredClaims) { c.Audience = jwt.ClaimStrings{"https://other/mcp"} }), 401},
		"wrong issuer":   {f.token(t, func(c *jwt.RegisteredClaims) { c.Issuer = "https://evil/" }), 401},
		"expired":        {f.token(t, func(c *jwt.RegisteredClaims) { c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Hour)) }), 401},
		"no expiry":      {f.token(t, func(c *jwt.RegisteredClaims) { c.ExpiresAt = nil }), 401},
		"forged":         {forged, 401},
		"garbage":        {"not-a-jwt", 401},
		"not the owner":  {f.token(t, func(c *jwt.RegisteredClaims) { c.Subject = "someone_else" }), 403},
	}
	for name, c := range cases {
		if got := f.post(t, c.token).StatusCode; got != c.want {
			t.Errorf("%s: status %d, want %d", name, got, c.want)
		}
	}
}

func (f *fixture) whoami(t *testing.T, sub string) string {
	t.Helper()
	c, err := client.NewStreamableHttpClient(f.srv.URL+"/mcp",
		transport.WithHTTPHeaders(map[string]string{"Authorization": "Bearer " + f.token(t, func(c *jwt.RegisteredClaims) { c.Subject = sub })}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	init := mcp.InitializeRequest{}
	init.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcp.Implementation{Name: "t", Version: "0"}
	if _, err = c.Initialize(ctx, init); err != nil {
		t.Fatal(err)
	}
	req := mcp.CallToolRequest{}
	req.Params.Name = "whoami"
	res, err := c.CallTool(ctx, req)
	if err != nil {
		t.Fatalf("whoami: %v", err)
	}
	return res.Content[0].(mcp.TextContent).Text
}

func TestOwnerCanUseMCPOverStreamableHTTP(t *testing.T) {
	f := newFixture(t)
	if got := f.whoami(t, owner); got != "you are "+owner {
		t.Fatalf("whoami: %q", got)
	}
}

func TestEachSubjectReachesItsOwnServer(t *testing.T) {
	f := newFixture(t)
	f.cfg.Subjects = append(f.cfg.Subjects, "user_second")
	f.auth.cfg.Subjects = f.cfg.Subjects
	for _, sub := range []string{owner, "user_second", owner} {
		if got := f.whoami(t, sub); got != "you are "+sub {
			t.Fatalf("%s reached %q", sub, got)
		}
	}
}

func TestFormsAreMountedOnlyWhileOpen(t *testing.T) {
	f := newFixture(t)
	forms := NewForms(f.srv.URL)
	unmount := forms.Mount("/login/abc", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("form")) }))
	rec := httptest.NewRecorder()
	forms.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login/abc", nil))
	if rec.Code != 200 {
		t.Fatalf("open form: %d", rec.Code)
	}
	unmount()
	rec = httptest.NewRecorder()
	forms.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login/abc", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("closed form: %d", rec.Code)
	}
}

func TestConfigAllowlistIsOptional(t *testing.T) {
	t.Setenv("MESSAGE_MCP_AUTH_MODE", "oauth")
	t.Setenv("MESSAGE_MCP_PUBLIC_URL", "https://mm.example.com")
	t.Setenv("MESSAGE_MCP_OAUTH_ISSUER", "https://issuer.example/")
	t.Setenv("MESSAGE_MCP_ALLOWED_SUBJECTS", "")
	if c, err := ConfigFromEnv(); err != nil || len(c.Subjects) != 0 {
		t.Fatalf("without an allowlist: %+v %v", c, err)
	}
	t.Setenv("MESSAGE_MCP_ALLOWED_SUBJECTS", "a, b")
	t.Setenv("MESSAGE_MCP_PUBLIC_URL", "http://mm.example.com")
	if _, err := ConfigFromEnv(); err == nil {
		t.Fatal("accepted a non-https public URL")
	}
	t.Setenv("MESSAGE_MCP_PUBLIC_URL", "https://mm.example.com/")
	c, err := ConfigFromEnv()
	if err != nil || c.Audience != "https://mm.example.com/mcp" || len(c.Subjects) != 2 {
		t.Fatalf("config: %+v %v", c, err)
	}
}

func TestWithoutAllowlistEveryValidTokenGetsIn(t *testing.T) {
	f := newFixture(t)
	f.auth.cfg.Subjects = nil
	for _, sub := range []string{owner, "user_anyone"} {
		if got := f.whoami(t, sub); got != "you are "+sub {
			t.Fatalf("%s reached %q", sub, got)
		}
	}
	// A bad token is still refused.
	if resp := f.post(t, f.token(t, func(c *jwt.RegisteredClaims) { c.Issuer = "https://evil.example/" })); resp.StatusCode != 401 {
		t.Fatalf("forged issuer: %d", resp.StatusCode)
	}
}

func TestMetadataURLsCoverPathIssuers(t *testing.T) {
	got := metadataURLs("https://auth.example.com/api/auth")
	want := []string{
		"https://auth.example.com/.well-known/oauth-authorization-server/api/auth",
		"https://auth.example.com/.well-known/openid-configuration/api/auth",
		"https://auth.example.com/api/auth/.well-known/openid-configuration",
		"https://auth.example.com/api/auth/.well-known/oauth-authorization-server",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got %v", got)
	}
	if got := metadataURLs("https://tenant.auth0.com/"); got[0] != "https://tenant.auth0.com/.well-known/oauth-authorization-server" || len(got) != 2 {
		t.Fatalf("root issuer: %v", got)
	}
}

// SealGate (edison-jwt): the gateway injects a per-user RS256 JWT; there is no
// OAuth discovery and no login page on this server.
func TestEdisonJWTMode(t *testing.T) {
	f := newFixtureMode(t, ModeEdisonJWT)
	var rejected []string
	f.authHook(func(a *Authenticator) { a.OnRejectedSubject = func(s string) { rejected = append(rejected, s) } })

	resp := f.post(t, "")
	if resp.StatusCode != 401 || strings.Contains(resp.Header.Get("WWW-Authenticate"), "resource_metadata") {
		t.Fatalf("no-token challenge: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	if r, _ := http.Get(f.srv.URL + "/.well-known/oauth-protected-resource"); r.StatusCode != 404 {
		t.Fatalf("oauth metadata served in edison-jwt mode: %d", r.StatusCode)
	}
	if got := f.post(t, f.token(t, nil)).StatusCode; got != 200 {
		t.Fatalf("SealGate token for the owner: %d", got)
	}

	noKid, _ := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: f.cfg.Issuer, Subject: owner, Audience: jwt.ClaimStrings{f.cfg.Audience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}).SignedString(f.key)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	es := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.RegisteredClaims{
		Issuer: f.cfg.Issuer, Subject: owner, Audience: jwt.ClaimStrings{f.cfg.Audience},
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	})
	es.Header["kid"] = "k1"
	esTok, _ := es.SignedString(ecKey)
	cases := map[string]struct {
		token string
		want  int
	}{
		"no kid":                    {noKid, 401},
		"not RS256":                 {esTok, 401},
		"audience is the URL":       {f.token(t, func(c *jwt.RegisteredClaims) { c.Audience = jwt.ClaimStrings{f.srv.URL + "/mcp"} }), 401},
		"another server's audience": {f.token(t, func(c *jwt.RegisteredClaims) { c.Audience = jwt.ClaimStrings{"reddit"} }), 401},
		"other issuer":              {f.token(t, func(c *jwt.RegisteredClaims) { c.Issuer = "https://evil.example" }), 401},
		"no subject":                {f.token(t, func(c *jwt.RegisteredClaims) { c.Subject = "" }), 401},
		"another SealGate user":     {f.token(t, func(c *jwt.RegisteredClaims) { c.Subject = "user_colleague" }), 403},
	}
	for name, c := range cases {
		if got := f.post(t, c.token).StatusCode; got != c.want {
			t.Errorf("%s: status %d, want %d", name, got, c.want)
		}
	}
	if len(rejected) != 1 || rejected[0] != "user_colleague" {
		t.Fatalf("rejected subjects logged: %v", rejected)
	}
}

func TestEdisonJWTConfigDefaults(t *testing.T) {
	t.Setenv("MESSAGE_MCP_AUTH_MODE", "")
	t.Setenv("MESSAGE_MCP_PUBLIC_URL", "https://mm.example.com")
	t.Setenv("MESSAGE_MCP_ALLOWED_SUBJECTS", owner)
	for _, k := range []string{"EDISON_JWT_ISSUER", "EDISON_JWT_AUDIENCE", "EDISON_JWKS_URL", "MESSAGE_MCP_OAUTH_ISSUER"} {
		t.Setenv(k, "")
	}
	c, err := ConfigFromEnv()
	if err != nil || c.Mode != ModeEdisonJWT || c.Issuer != "https://demo-dashboard.sealgate.ai" ||
		c.Audience != "message-mcp" || c.JWKSURL != "https://demo-dashboard.sealgate.ai/.well-known/jwks.json" {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	t.Setenv("EDISON_JWT_AUDIENCE", "messages")
	if c, _ = ConfigFromEnv(); c.Audience != "messages" {
		t.Fatalf("audience override: %+v", c)
	}
	t.Setenv("MESSAGE_MCP_ALLOWED_SUBJECTS", "")
	if _, err = ConfigFromEnv(); err != nil {
		t.Fatalf("edison-jwt without an allowlist: %v", err)
	}
	t.Setenv("MESSAGE_MCP_AUTH_MODE", "open")
	if _, err = ConfigFromEnv(); err == nil {
		t.Fatal("accepted an unknown auth mode")
	}
}

func TestFormsServeTheirSubpaths(t *testing.T) {
	forms := NewForms("https://example.com")
	unmount := forms.Mount("/login/abc", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(r.URL.Path)) }))
	for path, want := range map[string]int{"/login/abc": 200, "/login/abc/frame": 200, "/login/abcd": 404, "/login/ab/c": 404, "/login/": 404} {
		rec := httptest.NewRecorder()
		forms.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
	}
	unmount()
	rec := httptest.NewRecorder()
	forms.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login/abc/frame", nil))
	if rec.Code != 404 {
		t.Errorf("subpath still served after unmount: %d", rec.Code)
	}
}
