package tools

import (
	"encoding/base64"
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

func TestCookieStepListsWhereToFindValues(t *testing.T) {
	step := &bridgev2.LoginStep{
		Type: bridgev2.LoginStepTypeCookies,
		CookiesParams: &bridgev2.LoginCookiesParams{
			URL: "https://x.com",
			Fields: []bridgev2.LoginCookieField{{ID: "ct0", Required: true,
				Sources: []bridgev2.LoginCookieFieldSource{{Type: bridgev2.LoginCookieTypeCookie, Name: "ct0", CookieDomain: "x.com"}}}},
		},
	}
	d := describeStep("twitter", step, nil)
	if d["status"] != "needs_cookies" || d["site"] != "https://x.com" {
		t.Fatalf("unexpected: %v", d)
	}
	f := d["fields"].([]map[string]any)[0]
	if f["id"] != "ct0" || f["find_in"].([]string)[0] != "cookie ct0 (domain x.com)" {
		t.Fatalf("unexpected field: %v", f)
	}
}
