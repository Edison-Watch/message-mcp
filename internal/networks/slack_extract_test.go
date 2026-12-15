//go:build slack

package networks

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	slack "go.mau.fi/mautrix-slack/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/browserlogin"
)

// Someone in several workspaces under one Google account has all of them in
// localConfig_v2; the token must be the one for the workspace in the URL.
func TestSlackExtractJSPicksOpenedWorkspace(t *testing.T) {
	browser := os.Getenv("MESSAGE_MCP_TEST_BROWSER")
	if browser == "" {
		browser = browserlogin.FindInstalled()
	}
	if browser == "" || os.Getenv(browserlogin.EnvBrowser) == "off" {
		t.Skip("no Chromium-based browser; set MESSAGE_MCP_TEST_BROWSER")
	}
	cases := map[string]struct{ path, cfg, want string }{
		"url team": {"/client/T2/C1",
			`{"teams":{"T1":{"token":"xoxc-first"},"T2":{"token":"xoxc-opened"}},"lastActiveTeamId":"T1"}`, "xoxc-opened"},
		"last active": {"/client",
			`{"teams":{"T1":{"token":"xoxc-first"},"T2":{"token":"xoxc-active"}},"lastActiveTeamId":"T2"}`, "xoxc-active"},
		"only team": {"/client", `{"teams":{"T9":{"token":"xoxc-only"}}}`, "xoxc-only"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `<!doctype html><script>localStorage.setItem("localConfig_v2", %q)</script>`, tc.cfg)
			})
			srv := httptest.NewServer(mux)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			s, err := browserlogin.Start(ctx, browser, &bridgev2.LoginCookiesParams{
				URL: srv.URL + tc.path, Hidden: true, ExtractJS: slackExtractJS,
				Fields: []bridgev2.LoginCookieField{{ID: "auth_token", Required: true,
					Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeSpecial, Name: "fi.mau.slack.auth_token"}},
					Pattern: `^xoxc-.+$`}},
			})
			if err != nil {
				t.Fatal(err)
			}
			values, err := s.Result()
			if err != nil {
				t.Fatal(err)
			}
			if values["auth_token"] != tc.want {
				t.Fatalf("auth_token = %q, want %q", values["auth_token"], tc.want)
			}
		})
	}
}

// Only the token step gets slackExtractJS: the email flow's CAPTCHA step
// keeps its own script, or the CAPTCHA would never render.
func TestPatchSlackCookiesOnlyTokenStep(t *testing.T) {
	token := &bridgev2.LoginCookiesParams{ExtractJS: slack.ExtractSlackTokenJS}
	patchSlackCookies(token)
	if token.ExtractJS != slackExtractJS {
		t.Fatal("token step not patched")
	}
	captcha := &bridgev2.LoginCookiesParams{ExtractJS: "grecaptcha.render(...)"}
	patchSlackCookies(captcha)
	if captcha.ExtractJS != "grecaptcha.render(...)" {
		t.Fatal("CAPTCHA step's script was replaced")
	}
}
