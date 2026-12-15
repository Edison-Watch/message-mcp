package tools

import (
	"net/url"
	"strings"
	"testing"
)

func TestRedactValues(t *testing.T) {
	values := map[string]string{"auth_token": "xoxc-123-secret", "cookie_token": "xoxd-ab/cd+ef=", "short": "abc"}
	msg := "invalid_auth for token xoxc-123-secret with cookie " + url.QueryEscape("xoxd-ab/cd+ef=") +
		" and refreshed xoxe-999 (abc)"
	got := redactValues(msg, values)
	for _, leak := range []string{"secret", "xoxd", "xoxe-999", "ab%2Fcd"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q leaked in %q", leak, got)
		}
	}
	if !strings.HasPrefix(got, "invalid_auth") || !strings.Contains(got, "(abc)") {
		t.Errorf("reason or short value lost: %q", got)
	}
	if got := redactValues(strings.Repeat("x", 500), nil); len(got) > 303 {
		t.Errorf("not capped: %d", len(got))
	}
}
