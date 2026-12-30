package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/rs/zerolog"

	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/fakenet"
	"github.com/Edison-Watch/message-mcp/internal/networks"
	"github.com/Edison-Watch/message-mcp/internal/policy"
	"github.com/Edison-Watch/message-mcp/internal/remote"
	"github.com/Edison-Watch/message-mcp/internal/secure"
)

func newTestTenants(t *testing.T, root string) *tenants {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	box, _ := secure.New(bytes.Repeat([]byte{7}, 32), "test")
	o := tenantOpts{box: box, gate: policy.DefaultConfig(), forms: remote.NewForms("https://mcp.example.test"),
		defs: []networks.Def{{ID: "alpha", Name: "Alpha", Server: "alpha.mcp.local",
			// A fresh connector per start: each user's bridge has its own.
			New: func() bridgev2.NetworkConnector { return fakenet.New("alpha", "Alpha") }}}}
	ts := newTenants(ctx, root, o, 0, zerolog.New(zerolog.NewTestWriter(t)).Level(zerolog.WarnLevel))
	t.Cleanup(func() { cancel(); ts.stopAll() })
	return ts
}

func callTool(t *testing.T, ts *tenants, subject, name string, args map[string]any) (string, bool) {
	t.Helper()
	ctx := context.Background()
	s, err := ts.mcpFor(ctx, subject)
	if err != nil {
		t.Fatalf("%s: %v", subject, err)
	}
	c, err := client.NewInProcessClient(s)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	init := mcp.InitializeRequest{}
	init.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcp.Implementation{Name: "t", Version: "0"}
	if _, err = c.Initialize(ctx, init); err != nil {
		t.Fatal(err)
	}
	req := mcp.CallToolRequest{}
	req.Params.Name, req.Params.Arguments = name, args
	res, err := c.CallTool(ctx, req)
	if err != nil {
		t.Fatalf("%s %s: %v", subject, name, err)
	}
	return res.Content[0].(mcp.TextContent).Text, res.IsError
}

func TestUsersHaveSeparateAccounts(t *testing.T) {
	root := t.TempDir()
	ts := newTestTenants(t, root)

	// Alice links an account; Bob, on the same server, sees none of it.
	text, _ := callTool(t, ts, "alice", "login_start", map[string]any{"network": "alpha"})
	if !bytes.Contains([]byte(text), []byte("needs_input")) {
		t.Fatalf("alice login start: %s", text)
	}
	text, isErr := callTool(t, ts, "alice", "login_submit", map[string]any{"values": map[string]any{"username": "alice_on_alpha"}})
	if isErr || !bytes.Contains([]byte(text), []byte("complete")) {
		t.Fatalf("alice login submit: %s", text)
	}
	// Bob has no login in progress: Alice's does not leak into his session.
	if text, isErr = callTool(t, ts, "bob", "login_status", nil); !isErr && bytes.Contains([]byte(text), []byte("alice")) {
		t.Fatalf("bob sees alice's login: %s", text)
	}

	aliceAccounts, _ := callTool(t, ts, "alice", "accounts_list", nil)
	var parsed []map[string]any
	if json.Unmarshal([]byte(aliceAccounts), &parsed) != nil || len(parsed) != 1 {
		t.Fatalf("alice accounts: %s", aliceAccounts)
	}
	bobAccounts, _ := callTool(t, ts, "bob", "accounts_list", nil)
	if bytes.Contains([]byte(bobAccounts), []byte("alice_on_alpha")) {
		t.Fatalf("bob sees alice's account: %s", bobAccounts)
	}
	// Alice receives a message and replies, which writes an audit entry.
	alice, _ := ts.get(context.Background(), "alice")
	ul, err := alice.nets[0].Bridge.GetExistingUserLoginByID(context.Background(), "alice_on_alpha")
	if err != nil || ul == nil {
		t.Fatalf("alice's login: %v", err)
	}
	alice.nets[0].Bridge.Network.(*fakenet.Connector).Receive(ul, "c1", "friend", "Friend", "hi alice", nil, false)
	var chatID string
	deadline := time.Now().Add(10 * time.Second)
	for chatID == "" {
		if time.Now().After(deadline) {
			t.Fatal("alice's chat never appeared")
		}
		text, _ := callTool(t, ts, "alice", "alpha_chats", nil)
		var chats []map[string]any
		if json.Unmarshal([]byte(text), &chats) == nil && len(chats) == 1 {
			chatID, _ = chats[0]["chat_id"].(string)
		}
		time.Sleep(50 * time.Millisecond)
	}
	callTool(t, ts, "alice", "alpha_send", map[string]any{"chat_id": chatID, "text": "hi from alice"})
	if aliceAudit, _ := callTool(t, ts, "alice", "audit_log", nil); aliceAudit == "No send attempts yet." {
		t.Fatal("alice's send was not audited")
	}
	if bobAudit, _ := callTool(t, ts, "bob", "audit_log", nil); bobAudit != "No send attempts yet." {
		t.Fatalf("bob sees alice's audit log: %s", bobAudit)
	}
	// Bob links his own account, or the tools would refuse before looking.
	callTool(t, ts, "bob", "login_start", map[string]any{"network": "alpha"})
	if text, isErr = callTool(t, ts, "bob", "login_submit", map[string]any{"values": map[string]any{"username": "bob_on_alpha"}}); isErr {
		t.Fatalf("bob login submit: %s", text)
	}
	if text, isErr = callTool(t, ts, "bob", "alpha_chats", nil); isErr || strings.Contains(text, chatID) {
		t.Fatalf("bob's chats: error=%v %s", isErr, text)
	}
	if text, isErr = callTool(t, ts, "bob", "alpha_read", map[string]any{"query": "alice"}); isErr || strings.Contains(text, "hi alice") {
		t.Fatalf("bob's search: error=%v %s", isErr, text)
	}

	// Each user's data lives in their own directory.
	a, b := userDir(root, "alice"), userDir(root, "bob")
	if a == b {
		t.Fatal("users share a directory")
	}
	for _, d := range []string{a, b} {
		if _, err := os.Stat(filepath.Join(d, "alpha.db")); err != nil {
			t.Fatalf("missing per-user database: %v", err)
		}
	}
}

func TestConcurrentFirstCallsStartOneInstance(t *testing.T) {
	ts := newTestTenants(t, t.TempDir())
	var wg sync.WaitGroup
	got := make([]*tenant, 8)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], _ = ts.get(context.Background(), "carol")
		}()
	}
	wg.Wait()
	for _, g := range got {
		if g == nil || g != got[0] {
			t.Fatal("concurrent first calls got different instances")
		}
	}
}

func TestSingleOwnerDataMovesToFirstSubject(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"whatsapp.db", "policy.db", "message-mcp.log", "data.key"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "media", "whatsapp"), 0o700); err != nil {
		t.Fatal(err)
	}
	log := zerolog.Nop()
	for range 2 { // the second run finds nothing to move
		if err := adoptSingleOwnerData(root, "owner", log); err != nil {
			t.Fatal(err)
		}
	}
	dest := userDir(root, "owner")
	for _, name := range []string{"whatsapp.db", "policy.db", "media"} {
		if _, err := os.Stat(filepath.Join(dest, name)); err != nil {
			t.Fatalf("%s not moved: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			t.Fatalf("%s left in the root", name)
		}
	}
	for _, name := range []string{"message-mcp.log", "data.key"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Fatalf("%s should stay in the root: %v", name, err)
		}
	}
}

func TestUserLimitRefusesOnlyNewUsers(t *testing.T) {
	ts := newTestTenants(t, t.TempDir())
	ts.maxUsers = 2
	for _, u := range []string{"u1", "u2"} {
		if _, err := ts.get(context.Background(), u); err != nil {
			t.Fatalf("%s: %v", u, err)
		}
	}
	if _, err := ts.get(context.Background(), "u3"); !errors.Is(err, remote.ErrUserLimit) {
		t.Fatalf("third user: %v", err)
	}
	if _, err := ts.get(context.Background(), "u1"); err != nil {
		t.Fatalf("existing user refused: %v", err)
	}
}

func TestResumeReopensEveryUserWithADirectory(t *testing.T) {
	root := t.TempDir()
	first := newTestTenants(t, root)
	for _, u := range []string{"dana", "eli"} {
		if _, err := first.get(context.Background(), u); err != nil {
			t.Fatal(err)
		}
	}
	first.stopAll()

	second := newTestTenants(t, root)
	second.resume(nil)
	deadline := time.Now().Add(10 * time.Second)
	for {
		second.mu.Lock()
		n := len(second.bySub)
		second.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reopened %d users, want 2", n)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, u := range []string{"dana", "eli"} {
		if _, ok := second.bySub[u]; !ok {
			t.Fatalf("%s not reopened", u)
		}
	}
}

func TestSingleOwnerDataNeedsAnOwner(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "whatsapp.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := adoptSingleOwnerData(root, "", zerolog.Nop()); err == nil || !strings.Contains(err.Error(), "MESSAGE_MCP_ALLOWED_SUBJECTS") {
		t.Fatalf("want a refusal naming the variable, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "whatsapp.db")); err != nil {
		t.Fatal("data moved without an owner")
	}
	// A file the owner already has is a conflict: refuse, move nothing.
	dest := userDir(root, "owner")
	if err := os.MkdirAll(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "whatsapp.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := adoptSingleOwnerData(root, "owner", zerolog.Nop()); err == nil {
		t.Fatal("started over a conflicting file")
	}
	// An empty root (a new server) needs no owner.
	if err := adoptSingleOwnerData(t.TempDir(), "", zerolog.Nop()); err != nil {
		t.Fatal(err)
	}
}
