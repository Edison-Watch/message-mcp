package secure

import (
	"bytes"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	b, err := New(bytes.Repeat([]byte{7}, 32), "test")
	if err != nil {
		t.Fatal(err)
	}
	sealed := b.SealString(`{"body":"hey whatsup"}`)
	if !strings.HasPrefix(sealed, prefix) || strings.Contains(sealed, "whatsup") {
		t.Fatalf("not encrypted: %s", sealed)
	}
	plain, err := b.OpenString(sealed)
	if err != nil || plain != `{"body":"hey whatsup"}` {
		t.Fatalf("round trip: %q %v", plain, err)
	}
	// Legacy plaintext rows still read.
	if p, _ := b.OpenString(`{"body":"old"}`); p != `{"body":"old"}` {
		t.Fatalf("legacy passthrough: %q", p)
	}
	// Wrong key fails loudly.
	other, _ := New(bytes.Repeat([]byte{8}, 32), "test")
	if _, err := other.OpenString(sealed); err == nil {
		t.Fatal("wrong key decrypted")
	}
}

func TestKeyFromEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MESSAGE_MCP_DATA_KEY", "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	b, err := Open(dir)
	if err != nil || b.KeySource != "env" {
		t.Fatalf("env key: %v %v", b, err)
	}
	t.Setenv("MESSAGE_MCP_DATA_KEY", "too-short")
	if _, err := Open(dir); err == nil {
		t.Fatal("accepted a malformed key")
	}
}
