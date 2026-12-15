package networks

import "testing"

// X's password flow runs hidden steps that need a real browser after the
// password, so it must never be the no-browser default: without a browser,
// X falls back to its browser (pasted cookies) flow.
func TestTwitterHasNoPasswordFallback(t *testing.T) {
	for _, d := range registry {
		if d.ID == "twitter" {
			if d.PasswordFlow != "" || d.BrowserFlow != "cookies" {
				t.Fatalf("twitter flows: browser %q, password %q", d.BrowserFlow, d.PasswordFlow)
			}
			return
		}
	}
	t.Fatal("twitter not in registry")
}
