package remote

import (
	"context"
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
	hits map[string]int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{key: key}
	s := server.NewMCPServer("test", "0", server.WithToolCapabilities(false))
	s.AddTool(mcp.NewTool("whoami"), func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("you are " + Subject(ctx)), nil
	})
	var h http.Handler
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(f.srv.Close)
	f.cfg = Config{PublicURL: f.srv.URL, Issuer: "https://issuer.example/", Subjects: []string{owner}}
	f.cfg.Audience = f.cfg.ResourceURL()
	auth := NewAuthenticatorWithKeyfunc(f.cfg, func(*jwt.Token) (any, error) { return &key.PublicKey, nil })
	h = Handler(s, auth, NewForms(f.cfg.PublicURL))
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
	s, err := jwt.NewWithClaims(jwt.SigningMethodRS256, c).SignedString(f.key)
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

func TestOwnerCanUseMCPOverStreamableHTTP(t *testing.T) {
	f := newFixture(t)
	c, err := client.NewStreamableHttpClient(f.srv.URL+"/mcp",
		transport.WithHTTPHeaders(map[string]string{"Authorization": "Bearer " + f.token(t, nil)}))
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
	if err != nil || res.Content[0].(mcp.TextContent).Text != "you are "+owner {
		t.Fatalf("whoami: %v %v", res, err)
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

func TestConfigRequiresOwnerAllowlist(t *testing.T) {
	t.Setenv("MESSAGE_MCP_PUBLIC_URL", "https://mm.example.com")
	t.Setenv("MESSAGE_MCP_OAUTH_ISSUER", "https://issuer.example/")
	t.Setenv("MESSAGE_MCP_ALLOWED_SUBJECTS", "")
	if _, err := ConfigFromEnv(); err == nil || !strings.Contains(err.Error(), "ALLOWED_SUBJECTS") {
		t.Fatalf("started without an allowlist: %v", err)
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
