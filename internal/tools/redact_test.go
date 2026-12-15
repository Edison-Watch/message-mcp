package tools

import (
	"net/url"
	"strings"
	"testing"
)

func TestRedactValues(t *testing.T) {
	// li_at is not token-shaped, so only redactValues itself can catch it,
	// raw and in both URL encodings.
	liAt := "AQEDAT/li+at=secret"
	values := map[string]string{"auth_token": "xoxc-123-secret", "li_at": liAt, "short": "abc"}
	msg := "invalid_auth for token xoxc-123-secret with cookie " + liAt + " / " + url.QueryEscape(liAt) +
		" / " + url.PathEscape(liAt) + " and refreshed xoxe-999 (abc)"
	got := redactValues(msg, values)
	for _, leak := range []string{"secret", "AQEDAT", "xoxe-999"} {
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
