package browserlogin

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBrowserEnv(t *testing.T) {
	t.Setenv("MESSAGE_MCP_DATA_KEY", "dummy")
	t.Setenv("message_mcp_proxy", "dummy")
	t.Setenv("MESSAGE_MCP_BROWSER_TMPDIR", "/throwaway")
	t.Setenv("TMPDIR", "/normal")
	var temp bool
	for _, v := range browserEnv() {
		if strings.HasPrefix(strings.ToUpper(v), "MESSAGE_MCP_") {
			t.Fatal("browser inherited server configuration")
		}
		temp = temp || v == "TMPDIR=/normal"
	}
	if !temp {
		t.Fatal("lost the browser's original temporary directory")
	}
}

func TestOpenTabDirect(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock browser uses a Unix shell")
	}
	path := filepath.Join(t.TempDir(), "browser")
	t.Setenv("MESSAGE_MCP_DATA_KEY", "dummy")
	const script = `#!/bin/sh
test -z "$MESSAGE_MCP_DATA_KEY" || exit 2
test "$#" = 1 || exit 3
test "$1" = https://example.com/ || exit 4
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := OpenTab(t.Context(), path, "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	if err := OpenTab(t.Context(), path, "wrong"); err == nil {
		t.Fatal("did not report immediate launcher failure")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := OpenTab(ctx, path, "https://example.com/"); err != context.Canceled {
		t.Fatalf("canceled launch returned %v", err)
	}
}
