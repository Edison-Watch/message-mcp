package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"maunium.net/go/mautrix/bridgev2"
)

func TestQRStepReturnsImage(t *testing.T) {
	dir := t.TempDir()
	step := &bridgev2.LoginStep{
		Type:                 bridgev2.LoginStepTypeDisplayAndWait,
		DisplayAndWaitParams: &bridgev2.LoginDisplayAndWaitParams{Type: bridgev2.LoginDisplayTypeQR, Data: "sgnl://linkdevice?uuid=test"},
	}
	res, err := stepResult("signal", step, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content) != 2 {
		t.Fatalf("want text + image, got %d parts", len(res.Content))
	}
	img, ok := res.Content[1].(mcp.ImageContent)
	if !ok || img.MIMEType != "image/png" {
		t.Fatalf("second part is not a PNG: %#v", res.Content[1])
	}
	png, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil || !strings.HasPrefix(string(png), "\x89PNG") {
		t.Fatalf("not a PNG: %v", err)
	}
	if _, err := os.Stat(dir + "/signal-login-qr.png"); err != nil {
		t.Fatalf("QR not saved for clients without image support: %v", err)
	}
	text := res.Content[0].(mcp.TextContent).Text
	if !strings.Contains(text, `"status": "waiting_for_user"`) || !strings.Contains(text, "qr_image_path") {
		t.Fatalf("unexpected text: %s", text)
	}
}

type cookieTestLogin struct {
	bridgev2.LoginProcess
	submit func(map[string]string) (*bridgev2.LoginStep, error)
}

func (p cookieTestLogin) SubmitCookies(_ context.Context, values map[string]string) (*bridgev2.LoginStep, error) {
	return p.submit(values)
}

func TestCookieLoginUsesLocalForm(t *testing.T) {
	for _, reject := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		const value = "test-cookie-value"
		ls := &loginSession{
			ctx: ctx, net: &Net{ID: "twitter", Name: "X"},
			step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, CookiesParams: &bridgev2.LoginCookiesParams{
				URL: "https://x.com", Fields: []bridgev2.LoginCookieField{{ID: "ct0", Required: true}},
			}},
			proc: cookieTestLogin{submit: func(values map[string]string) (*bridgev2.LoginStep, error) {
				if values["ct0"] != value {
					t.Error("connector did not receive the submitted cookie")
				}
				if reject {
					return nil, errors.New("upstream error containing " + value)
				}
				return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
			}},
		}
		if err := ls.submit(ctx, ctx, map[string]string{"ct0": value}); err == nil {
			t.Fatal("MCP submission accepted on cookie step")
		}
		status := func() map[string]any {
			t.Helper()
			res, err := ls.result("")
			if err != nil {
				t.Fatal(err)
			}
			raw := res.Content[0].(mcp.TextContent).Text
			if strings.Contains(raw, value) {
				t.Fatal("cookie leaked through login status")
			}
			var d map[string]any
			if err := json.Unmarshal([]byte(raw), &d); err != nil {
				t.Fatal(err)
			}
			return d
		}
		d := status()
		link, ok := d["login_url"].(string)
		if !ok || d["status"] != "waiting_for_user" || d["fields"] != nil || status()["login_url"] != link {
			t.Fatal("expected stable local form link without cookie fields")
		}
		u, err := url.Parse(link)
		if err != nil || u.Hostname() != "127.0.0.1" {
			t.Fatal("expected loopback URL")
		}
		resp, err := http.Get(link)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || !strings.Contains(string(body), `name="ct0"`) {
			t.Fatal("expected cookie entry field")
		}
		post := func(origin string, want int) {
			t.Helper()
			req, err := http.NewRequest("POST", link, strings.NewReader(url.Values{"ct0": {value}}.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Origin", origin)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil || resp.StatusCode != want || strings.Contains(string(body), value) {
				t.Fatal("unexpected form response", resp.StatusCode)
			}
		}
		post("https://unrelated.example", http.StatusForbidden)
		wantStatus, wantCode := "complete", http.StatusOK
		if reject {
			wantStatus, wantCode = "failed", http.StatusBadRequest
		}
		post("http://"+u.Host, wantCode)
		if got := status()["status"]; got != wantStatus {
			t.Fatalf("got %v, want %s", got, wantStatus)
		}
		cancel()
	}
}
