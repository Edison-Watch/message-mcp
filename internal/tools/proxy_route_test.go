package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProxyRoute(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "users", "0123abcd")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv(ProxyEnv, "")
	r, err := NewProxyRoute(dir)
	if err != nil || r.URL() != "" || r.NeedsCountry() {
		t.Fatalf("no proxy: %q %v", r.URL(), err)
	}

	// Without placeholders every user shares the one proxy, as before.
	const plain = "http://u:pw@proxy.example:8080"
	t.Setenv(ProxyEnv, plain)
	if r, err = NewProxyRoute(dir); err != nil || r.URL() != plain || r.NeedsCountry() {
		t.Fatalf("plain proxy: %q %v", r.URL(), err)
	}

	t.Setenv(ProxyEnv, "http://u-country={country}-sticky={session}:pw@proxy.example:8080")
	if r, err = NewProxyRoute(dir); err != nil {
		t.Fatal(err)
	}
	if !r.NeedsCountry() || r.URL() != noCountryProxy {
		t.Fatalf("no country yet: %q", r.URL())
	}
	if _, err := browserProxyFor(r.URL()); err == nil {
		t.Fatal("the browser started with no country, around the proxy")
	}
	if len(r.Session()) != 10 || strings.Trim(r.Session(), "0123456789abcdef") != "" {
		t.Fatalf("session %q is not 10 hex characters", r.Session())
	}
	if err := r.save("DE"); err != nil {
		t.Fatal(err)
	}
	want := "http://u-country=DE-sticky=" + r.Session() + ":pw@proxy.example:8080"
	if r.URL() != want {
		t.Fatalf("got %q, want %q", r.URL(), want)
	}
	if p, err := browserProxyFor(r.URL()); err != nil || p.user != "u-country=DE-sticky="+r.Session() || p.pass != "pw" {
		t.Fatalf("browser proxy: %+v %v", p, err)
	}

	// Another user gets another session.
	other := filepath.Join(filepath.Dir(dir), "4567ef01")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if o, err := NewProxyRoute(other); err != nil || o.Session() == r.Session() || o.Country() != "" {
		t.Fatalf("other user: %+v %v", o, err)
	}

	// A broken URL is refused without repeating the password.
	t.Setenv(ProxyEnv, "http://u:hunter22@:8080/{country}")
	if _, err := NewProxyRoute(dir); err == nil || strings.Contains(err.Error(), "hunter22") {
		t.Fatalf("broken proxy: %v", err)
	}
	// A server-wide browser cannot pick a country.
	t.Setenv(ProxyEnv, "http://u-country={country}:pw@proxy.example:8080")
	if _, err := proxyFromEnv(); err == nil {
		t.Fatal("the browser filled in no country")
	}

	for in, want := range map[string]string{"gb": "GB", " Us ": "US"} {
		if got, ok := NormalizeCountry(in); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "G", "GBR", "G1", "ÜK"} {
		if _, ok := NormalizeCountry(in); ok {
			t.Errorf("%q accepted", in)
		}
	}
}
