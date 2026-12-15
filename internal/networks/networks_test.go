package networks

import (
	"strings"
	"testing"
)

// The LINE bridge hides its QR flow unless qr_login is true. If upstream
// renames the key, the patch silently stops working, so check it here.
func TestLineQRLoginPatch(t *testing.T) {
	for _, d := range All() {
		if d.ID != "line" {
			continue
		}
		example, _, _ := d.New().GetConfig()
		if got := d.PatchExample(example); !strings.Contains(got, "qr_login: true") {
			t.Fatalf("LINE example config not patched:\n%s", got)
		}
		return
	}
	t.Fatal("LINE network not registered")
}

func TestTelegramCredentials(t *testing.T) {
	const hash = "0123456789abcdef0123456789abcdef"
	example := "api_id: 12345\napi_hash: placeholder\n"
	cases := []struct {
		id, hash   string
		wantID     string
		wantHash   string
		wantIssues []string
	}{
		{"7654321", hash, "api_id: 7654321", "api_hash: " + hash, nil},
		// Pasted with a trailing newline, quotes or an upper-case hash.
		{" \"7654321\"\n", "'" + strings.ToUpper(hash) + "' ", "api_id: 7654321", "api_hash: " + hash, nil},
		{"", "", "api_id: 12345", "api_hash: placeholder", []string{"API_ID is not set", "API_HASH is not set"}},
		{"abc", "short", "api_id: 12345", "api_hash: placeholder", []string{"numeric api_id", "32-character hex"}},
	}
	for _, c := range cases {
		t.Setenv("MESSAGE_MCP_TELEGRAM_API_ID", c.id)
		t.Setenv("MESSAGE_MCP_TELEGRAM_API_HASH", c.hash)
		got := telegramCredentials(example)
		if !strings.Contains(got, c.wantID+"\n") || !strings.Contains(got, c.wantHash+"\n") {
			t.Errorf("id %q hash %q: patched config\n%s", c.id, c.hash, got)
		}
		problem := telegramCredentialsProblem()
		if len(c.wantIssues) == 0 && problem != "" {
			t.Errorf("id %q hash %q: unexpected problem %q", c.id, c.hash, problem)
		}
		for _, w := range c.wantIssues {
			if !strings.Contains(problem, w) {
				t.Errorf("id %q hash %q: problem %q lacks %q", c.id, c.hash, problem, w)
			}
		}
		if c.hash != "" && strings.Contains(problem, c.hash) {
			t.Errorf("problem leaks the hash: %q", problem)
		}
	}
}

// If upstream renames api_id/api_hash in its example config, the env
// variables silently stop applying and logins fail with API_ID_INVALID.
func TestTelegramExampleHasCredentialKeys(t *testing.T) {
	for _, d := range All() {
		if d.ID != "telegram" {
			continue
		}
		t.Setenv("MESSAGE_MCP_TELEGRAM_API_ID", "7654321")
		t.Setenv("MESSAGE_MCP_TELEGRAM_API_HASH", "0123456789abcdef0123456789abcdef")
		example, _, _ := d.New().GetConfig()
		got := d.PatchExample(example)
		if !strings.Contains(got, "api_id: 7654321") || !strings.Contains(got, "api_hash: 0123456789abcdef0123456789abcdef") {
			t.Fatal("Telegram example config not patched with credentials")
		}
		return
	}
	t.Skip("built without Telegram")
}
