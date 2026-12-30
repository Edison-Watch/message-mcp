package app_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	_ "github.com/mattn/go-sqlite3"
	"github.com/rs/zerolog"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/Edison-Watch/message-mcp/internal/app"
	"github.com/Edison-Watch/message-mcp/internal/fakenet"
	"github.com/Edison-Watch/message-mcp/internal/networks"
	"github.com/Edison-Watch/message-mcp/internal/policy"
	"github.com/Edison-Watch/message-mcp/internal/remote"
	"github.com/Edison-Watch/message-mcp/internal/secure"
	"github.com/Edison-Watch/message-mcp/internal/tools"
)

type harness struct {
	t     *testing.T
	ctx   context.Context
	mcp   *client.Client
	srv   *server.MCPServer
	tools *tools.Tools
	fakes map[string]*fakenet.Connector
	nets  map[string]*tools.Net
	dir   string
}

func setup(t *testing.T, gateCfg policy.Config) *harness { return setupMode(t, gateCfg, false) }

// setupMode builds the harness; remote=true runs the tools in remote mode
// (forms on a public router, media as content).
func setupMode(t *testing.T, gateCfg policy.Config, remoteMode bool) *harness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	box, _ := secure.New(bytes.Repeat([]byte{9}, 32), "test")
	log := zerolog.New(zerolog.NewTestWriter(t)).Level(zerolog.WarnLevel)

	h := &harness{t: t, ctx: ctx, dir: dir, fakes: map[string]*fakenet.Connector{}, nets: map[string]*tools.Net{}}
	var nets []*tools.Net
	for _, id := range []string{"alpha", "beta"} {
		fake := fakenet.New(id, strings.ToUpper(id[:1])+id[1:])
		def := networks.Def{ID: id, Name: fake.Name, Server: id + ".mcp.local", New: func() bridgev2.NetworkConnector { return fake }}
		n, err := app.StartNetwork(ctx, def, dir, box, log)
		if err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
		t.Cleanup(func() { n.Bridge.StopWithTimeout(2 * time.Second) })
		h.fakes[id], h.nets[id] = fake, n
		nets = append(nets, n)
	}
	pdb, err := sql.Open("sqlite3", "file:"+filepath.Join(dir, "policy.db"))
	if err != nil {
		t.Fatal(err)
	}
	gate, err := policy.New(ctx, pdb, gateCfg)
	if err != nil {
		t.Fatal(err)
	}
	tl := tools.New(nets, gate, filepath.Join(dir, "exports"))
	if remoteMode {
		tl.SetRemote(remote.NewForms("https://mcp.example.test"))
	}
	s := server.NewMCPServer("test", "0", tl.ServerOptions()...)
	tl.Register(s)
	h.tools, h.srv = tl, s
	c, err := client.NewInProcessClient(s)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	init := mcp.InitializeRequest{}
	init.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	init.Params.ClientInfo = mcp.Implementation{Name: "e2e", Version: "0"}
	if _, err = c.Initialize(ctx, init); err != nil {
		t.Fatal(err)
	}
	h.mcp = c
	return h
}

// call invokes a tool and returns its text and whether it was an error.
func (h *harness) call(name string, args map[string]any) (string, bool) {
	h.t.Helper()
	req := mcp.CallToolRequest{}
	req.Params.Name = name
	req.Params.Arguments = args
	res, err := h.mcp.CallTool(h.ctx, req)
	if err != nil {
		h.t.Fatalf("%s: %v", name, err)
	}
	text := ""
	if len(res.Content) > 0 {
		if tc, ok := res.Content[0].(mcp.TextContent); ok {
			text = tc.Text
		}
	}
	return text, res.IsError
}

func (h *harness) ok(name string, args map[string]any) string {
	h.t.Helper()
	text, isErr := h.call(name, args)
	if isErr {
		h.t.Fatalf("%s(%v) failed: %s", name, args, text)
	}
	return text
}

func decode[T any](t *testing.T, text string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
	return v
}

// eventually polls until fn returns true; remote events are processed asynchronously.
func eventually(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (h *harness) link(network, user string) *bridgev2.UserLogin {
	h.t.Helper()
	step := decode[map[string]any](h.t, h.ok("login_start", map[string]any{"network": network}))
	if step["status"] != "needs_input" {
		h.t.Fatalf("login start: %v", step)
	}
	done := decode[map[string]any](h.t, h.ok("login_submit", map[string]any{"values": map[string]any{"username": user}}))
	if done["status"] != "complete" {
		h.t.Fatalf("login submit: %v", done)
	}
	ul, err := h.nets[network].Bridge.GetExistingUserLoginByID(h.ctx, networkid.UserLoginID(user))
	if err != nil || ul == nil {
		h.t.Fatalf("login not stored: %v", err)
	}
	return ul
}

type chat struct {
	ID, Network, Name, Type string
}

func (h *harness) chats() []chat {
	var out []chat
	for network := range h.nets {
		text, _ := h.call(network+"_chats", map[string]any{})
		var raw []map[string]string
		_ = json.Unmarshal([]byte(text), &raw)
		for _, r := range raw {
			out = append(out, chat{r["chat_id"], r["network"], r["name"], r["type"]})
		}
	}
	return out
}

func (h *harness) chatOn(network, name string) chat {
	h.t.Helper()
	var found chat
	eventually(h.t, "chat "+name+" on "+network, func() bool {
		for _, c := range h.chats() {
			if c.Network == network && c.Name == name {
				found = c
				return true
			}
		}
		return false
	})
	return found
}

func TestEndToEndAcrossTwoNetworks(t *testing.T) {
	cfg := policy.DefaultConfig()
	cfg.SendingEnabled = true
	h := setup(t, cfg)

	// Networks and login, entirely through MCP tools.
	nets := decode[[]map[string]any](t, h.ok("networks_list", nil))
	if len(nets) != 2 {
		t.Fatalf("networks_list: %v", nets)
	}
	alpha := h.link("alpha", "me-alpha")
	beta := h.link("beta", "me-beta")
	eventually(t, "both accounts connected", func() bool {
		accts := decode[[]map[string]string](t, h.ok("accounts_list", nil))
		return len(accts) == 2 && accts[0]["state"] == "CONNECTED" && accts[1]["state"] == "CONNECTED"
	})

	// Incoming text on alpha, incoming image on beta.
	photo := []byte("\x89PNG\r\n\x1a\nfake-image-bytes")
	h.fakes["alpha"].Receive(alpha, "c1", "friend", "Friend Alpha", "hello from alpha", nil, false)
	h.fakes["beta"].Receive(beta, "c2", "pal", "Pal Beta", "look at this", photo, false)
	ca := h.chatOn("alpha", "Chat c1")
	cb := h.chatOn("beta", "Chat c2")

	// Read routes to the right network and names the sender.
	var msgs []map[string]any
	eventually(t, "message on alpha", func() bool {
		text, _ := h.call("alpha_read", map[string]any{"chat_id": ca.ID})
		if !strings.HasPrefix(text, "[") {
			return false
		}
		msgs = decode[[]map[string]any](t, text)
		return len(msgs) == 1
	})
	if msgs[0]["text"] != "hello from alpha" || msgs[0]["from"] != "Friend Alpha" {
		t.Fatalf("unexpected message: %v", msgs[0])
	}
	incoming := msgs[0]["message_id"].(string)

	// Search covers the named network only.
	if text := h.ok("beta_read", map[string]any{"query": "HELLO"}); text != "No messages match." {
		t.Fatalf("beta search found alpha's message: %s", text)
	}
	hits := decode[[]map[string]any](t, h.ok("alpha_read", map[string]any{"query": "HELLO"}))
	if len(hits) != 1 || hits[0]["network"] != "alpha" {
		t.Fatalf("search: %v", hits)
	}

	// Reply and react arrive at the network with the right targets.
	h.ok("alpha_send", map[string]any{"chat_id": ca.ID, "reply_to": incoming, "text": "hi back"})
	h.ok("alpha_react", map[string]any{"message_id": incoming, "emoji": "👍"})
	sent := h.fakes["alpha"].Sent()
	if len(sent) != 2 || sent[0].Text != "hi back" || !strings.HasPrefix(sent[0].ReplyTo, "in-") ||
		sent[1].Reaction != "👍" || sent[1].Target != sent[0].ReplyTo {
		t.Fatalf("alpha received: %+v", sent)
	}
	if len(h.fakes["beta"].Sent()) != 0 {
		t.Fatal("beta received alpha's messages")
	}
	readBack := decode[[]map[string]any](t, h.ok("alpha_read", map[string]any{"chat_id": ca.ID}))
	if len(readBack) != 2 || readBack[1]["from"] != "me (via agent)" || readBack[0]["reactions"] == nil {
		t.Fatalf("read back after reply/react: %v", readBack)
	}

	// Media in: download the image received on beta, bytes intact.
	var imgMsg string
	eventually(t, "image on beta", func() bool {
		text, _ := h.call("beta_read", map[string]any{"chat_id": cb.ID})
		if !strings.HasPrefix(text, "[") {
			return false
		}
		m := decode[[]map[string]any](t, text)
		if len(m) == 1 && m[0]["has_media"] == true {
			imgMsg = m[0]["message_id"].(string)
			return true
		}
		return false
	})
	dl := decode[map[string]any](t, h.ok("beta_read", map[string]any{"media_message_id": imgMsg}))
	if got, _ := os.ReadFile(dl["path"].(string)); !bytes.Equal(got, photo) {
		t.Fatalf("downloaded media differs: %q", got)
	}

	// Media out: a local file reaches the network intact.
	doc := filepath.Join(h.dir, "notes.txt")
	_ = os.WriteFile(doc, []byte("meeting notes"), 0o600)
	h.ok("beta_send", map[string]any{"chat_id": cb.ID, "file_path": doc, "text": "here you go"})
	bs := h.fakes["beta"].Sent()
	if len(bs) != 1 || string(bs[0].Media) != "meeting notes" || bs[0].FileName != "notes.txt" {
		t.Fatalf("beta received: %+v", bs)
	}

	// Reply-first: a chat with only our own message can't be messaged by the agent.
	h.fakes["alpha"].Receive(alpha, "c3", "me-alpha", "", "note to self", nil, true)
	c3 := h.chatOn("alpha", "Chat c3")
	info := decode[map[string]any](t, h.ok("alpha_chats", map[string]any{"chat_id": c3.ID}))
	if info["agent_can_reply"] != false {
		t.Fatalf("chat details for own-only chat: %v", info)
	}
	text, isErr := h.call("alpha_send", map[string]any{"chat_id": c3.ID, "text": "cold open"})
	if !isErr || !strings.Contains(text, "reply_first") {
		t.Fatalf("want reply_first block, got %v %s", isErr, text)
	}

	// Rate cap: new accounts get 10/hour; 2 alpha sends so far.
	for i := 0; i < 8; i++ {
		h.ok("alpha_send", map[string]any{"chat_id": ca.ID, "text": "update " + strings.Repeat("x", i+1)})
	}
	text, isErr = h.call("alpha_send", map[string]any{"chat_id": ca.ID, "text": "one too many"})
	if !isErr || !strings.Contains(text, "rate_cap_hour") {
		t.Fatalf("want hour cap, got %v %s", isErr, text)
	}
	// Caps are per account: beta still has budget.
	h.ok("beta_send", map[string]any{"chat_id": cb.ID, "text": "beta is fine"})

	// The audit log saw all of it.
	audit := decode[[]map[string]any](t, h.ok("audit_log", map[string]any{"limit": 50}))
	counts := map[string]int{}
	for _, e := range audit {
		counts[e["outcome"].(string)]++
	}
	if counts["blocked"] != 2 || counts["sent"] != 12 {
		t.Fatalf("audit outcomes: %v", counts)
	}

	// Logout removes just that account.
	h.ok("logout", map[string]any{"network": "alpha", "login_id": "me-alpha"})
	accts := decode[[]map[string]string](t, h.ok("accounts_list", nil))
	if len(accts) != 1 || accts[0]["network"] != "beta" {
		t.Fatalf("after logout: %v", accts)
	}
}

func TestKillSwitchBlocksEverySendType(t *testing.T) {
	cfg := policy.DefaultConfig()
	cfg.SendingEnabled = false
	h := setup(t, cfg)
	alpha := h.link("alpha", "me")
	h.fakes["alpha"].Receive(alpha, "c1", "friend", "Friend", "hi", nil, false)
	c := h.chatOn("alpha", "Chat c1")
	var mid string
	eventually(t, "message", func() bool {
		text, _ := h.call("alpha_read", map[string]any{"chat_id": c.ID})
		if strings.HasPrefix(text, "[") {
			mid = decode[[]map[string]any](t, text)[0]["message_id"].(string)
			return true
		}
		return false
	})
	doc := filepath.Join(h.dir, "f.txt")
	_ = os.WriteFile(doc, []byte("x"), 0o600)
	for _, tc := range []struct {
		tool, kind string
		args       map[string]any
	}{
		{"alpha_send", "text", map[string]any{"chat_id": c.ID, "text": "x"}},
		{"alpha_send", "reply", map[string]any{"chat_id": c.ID, "reply_to": mid, "text": "x"}},
		{"alpha_react", "react", map[string]any{"message_id": mid, "emoji": "👍"}},
		{"alpha_send", "media", map[string]any{"chat_id": c.ID, "file_path": doc}},
	} {
		text, isErr := h.call(tc.tool, tc.args)
		if !isErr || !strings.Contains(text, "kill_switch") {
			t.Errorf("%s %s: want kill_switch block, got %v %s", tc.tool, tc.kind, isErr, text)
		}
		e := decode[[]map[string]any](t, h.ok("audit_log", map[string]any{"limit": 1}))[0]
		if e["tool"] != tc.tool || e["kind"] != tc.kind || e["network"] != "alpha" || e["outcome"] != "blocked" || e["reason"] == nil {
			t.Errorf("%s %s: audit entry %v", tc.tool, tc.kind, e)
		}
	}
	if s := h.fakes["alpha"].Sent(); len(s) != 0 {
		t.Fatalf("network received %d sends with sending disabled", len(s))
	}
}

func TestUnknownIDsAreRejectedCleanly(t *testing.T) {
	h := setup(t, policy.DefaultConfig())
	h.link("alpha", "me")
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"alpha_read", map[string]any{"chat_id": "!nope:alpha.mcp.local"}},
		{"alpha_read", map[string]any{"chat_id": "!nope:alpha.mcp.local", "query": "x"}},
		{"alpha_read", map[string]any{"media_message_id": "$nope:alpha.mcp.local"}},
		{"alpha_read", map[string]any{"chat_id": "garbage"}},
		{"alpha_read", map[string]any{"chat_id": "!x:elsewhere.example"}},
		{"alpha_send", map[string]any{"chat_id": "!nope:alpha.mcp.local", "text": "x"}},
		{"alpha_react", map[string]any{"message_id": "$nope:alpha.mcp.local", "emoji": "👍"}},
		{"alpha_chats", map[string]any{"chat_id": "!nope:alpha.mcp.local"}},
		{"alpha_chats", map[string]any{"login_id": "nope"}},
		{"login_start", map[string]any{"network": "nope"}},
	} {
		text, isErr := h.call(tc.tool, tc.args)
		if !isErr || !strings.Contains(text, "unknown") {
			t.Errorf("%s %v: want a clean 'unknown' error, got %v %q", tc.tool, tc.args, isErr, text)
		}
	}
}

func TestConcurrentSendsCannotBeatTheRateCap(t *testing.T) {
	cfg := policy.DefaultConfig()
	cfg.SendingEnabled = true
	h := setup(t, cfg)
	alpha := h.link("alpha", "me")
	h.fakes["alpha"].Receive(alpha, "c1", "friend", "Friend", "hi", nil, false)
	c := h.chatOn("alpha", "Chat c1")
	eventually(t, "inbound message", func() bool {
		text, _ := h.call("alpha_read", map[string]any{"chat_id": c.ID})
		return strings.HasPrefix(text, "[")
	})
	const attempts = 20
	results := make(chan bool, attempts)
	for i := 0; i < attempts; i++ {
		go func(i int) {
			_, isErr := h.call("alpha_send", map[string]any{"chat_id": c.ID, "text": "parallel " + strings.Repeat("y", i+1)})
			results <- !isErr
		}(i)
	}
	sent := 0
	for i := 0; i < attempts; i++ {
		if <-results {
			sent++
		}
	}
	if sent != cfg.NewHourCap || len(h.fakes["alpha"].Sent()) != cfg.NewHourCap {
		t.Fatalf("want exactly %d sends to get through, tool said %d, network got %d", cfg.NewHourCap, sent, len(h.fakes["alpha"].Sent()))
	}
}

func TestRemoteModeMediaTravelsAsContent(t *testing.T) {
	cfg := policy.DefaultConfig()
	cfg.SendingEnabled = true
	h := setupMode(t, cfg, true)
	alpha := h.link("alpha", "me")
	photo := []byte("\x89PNG\r\n\x1a\nremote-image-bytes")
	h.fakes["alpha"].Receive(alpha, "c1", "friend", "Friend", "a photo", photo, false)
	c := h.chatOn("alpha", "Chat c1")
	var mid string
	eventually(t, "image", func() bool {
		text, _ := h.call("alpha_read", map[string]any{"chat_id": c.ID})
		if !strings.HasPrefix(text, "[") {
			return false
		}
		m := decode[[]map[string]any](t, text)
		if len(m) == 1 && m[0]["has_media"] == true {
			mid = m[0]["message_id"].(string)
			return true
		}
		return false
	})

	// Download: the image comes back inline, not as a server path.
	req := mcp.CallToolRequest{}
	req.Params.Name = "alpha_read"
	req.Params.Arguments = map[string]any{"media_message_id": mid}
	res, err := h.mcp.CallTool(h.ctx, req)
	if err != nil || res.IsError {
		t.Fatalf("media download: %v %v", err, res)
	}
	img, ok := res.Content[1].(mcp.ImageContent)
	if !ok {
		t.Fatalf("want inline image, got %#v", res.Content)
	}
	if got, _ := base64.StdEncoding.DecodeString(img.Data); !bytes.Equal(got, photo) {
		t.Fatalf("image bytes differ")
	}
	if strings.Contains(res.Content[0].(mcp.TextContent).Text, h.dir) {
		t.Fatal("remote result leaked a server path")
	}

	// Upload: bytes in, file reaches the network; server paths are refused.
	text, isErr := h.call("alpha_send", map[string]any{"chat_id": c.ID, "file_path": "/etc/hostname"})
	if !isErr || !strings.Contains(text, "file_base64") {
		t.Fatalf("remote mode read a server path: %v %s", isErr, text)
	}
	h.ok("alpha_send", map[string]any{"chat_id": c.ID, "file_name": "notes.txt",
		"file_base64": base64.StdEncoding.EncodeToString([]byte("remote notes"))})
	sent := h.fakes["alpha"].Sent()
	if len(sent) != 1 || string(sent[0].Media) != "remote notes" || sent[0].FileName != "notes.txt" {
		t.Fatalf("network received: %+v", sent)
	}
}

// The SealGate catalog entry must name exactly the tools the remote server
// registers: a tool missing from it gets SealGate's protective defaults, a
// stale one is a review that no longer applies.
func TestSealGateCatalogMatchesRemoteTools(t *testing.T) {
	h := setupMode(t, policy.DefaultConfig(), true)
	served := h.listed() // nothing linked: the shared tools
	for _, def := range networks.All() {
		for _, verb := range tools.Verbs {
			served = append(served, def.ID+"_"+verb)
		}
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "sealgate", "catalog-entry.json"))
	if err != nil {
		t.Fatal(err)
	}
	var entry struct {
		ID    string                     `json:"id"`
		Auth  string                     `json:"auth"`
		Tools map[string]json.RawMessage `json:"tools_configurations"`
	}
	if err = json.Unmarshal(raw, &entry); err != nil {
		t.Fatal(err)
	}
	var listed []string
	for name := range entry.Tools {
		listed = append(listed, name)
	}
	slices.Sort(served)
	slices.Sort(listed)
	if !slices.Equal(served, listed) {
		t.Fatalf("catalog tools differ from served tools:\n served: %v\n listed: %v", served, listed)
	}
	if entry.Auth != "edison-jwt" || entry.ID != "message-mcp" {
		t.Fatalf("catalog id/auth: %q %q (id must equal the default EDISON_JWT_AUDIENCE)", entry.ID, entry.Auth)
	}
}

// The smoke driver must not report a readable chat on a different login.
func TestChatsListForLogin(t *testing.T) {
	h := setup(t, policy.DefaultConfig())
	a := h.link("alpha", "first")
	b := h.link("alpha", "second")
	h.fakes["alpha"].Receive(a, "one", "sender", "Sender", "first", nil, false)
	h.fakes["alpha"].Receive(b, "two", "sender", "Sender", "second", nil, false)
	first := h.chatOn("alpha", "Chat one")
	second := h.chatOn("alpha", "Chat two")
	for login, want := range map[string]string{"first": first.ID, "second": second.ID} {
		for _, limit := range []int{1, 5} {
			rows := decode[[]map[string]string](t, h.ok("alpha_chats", map[string]any{
				"login_id": login, "limit": limit,
			}))
			if len(rows) != 1 || rows[0]["chat_id"] != want || rows[0]["login_id"] != login || rows[0]["login_scope"] != "exclusive" {
				t.Fatalf("wrong account for %s: %+v", login, rows)
			}
		}
	}
	h.link("beta", "other")
	if text, failed := h.call("beta_chats", map[string]any{"login_id": "first"}); !failed || !strings.Contains(text, "unknown login_id on beta") {
		t.Errorf("accepted alpha's login on beta: %s", text)
	}
	if len(h.chats()) != 2 {
		t.Fatal("unfiltered list must still include both accounts")
	}
}

func TestSharedHistoryRequiresMembership(t *testing.T) {
	h := setupMode(t, policy.DefaultConfig(), true)
	a := h.link("alpha", "first")
	h.link("alpha", "second")
	p, err := a.Bridge.GetPortalByKey(h.ctx, networkid.PortalKey{ID: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	p.MXID = "!shared:alpha.mcp.local"
	if err = p.Save(h.ctx); err != nil {
		t.Fatal(err)
	}
	a.MarkInPortal(h.ctx, p)
	args := map[string]any{"login_id": "first"}
	rows := decode[[]map[string]string](t, h.ok("alpha_chats", args))
	if len(rows) != 1 || rows[0]["login_scope"] != "shared" || rows[0]["chat_id"] != p.MXID.String() {
		t.Fatalf("unexpected shared room: %+v", rows)
	}
	args["login_id"] = "second"
	if !strings.HasPrefix(h.ok("alpha_chats", args), "No chats yet.") {
		t.Fatal("shared room visible to non-member")
	}
	if _, failed := h.call("alpha_chats", map[string]any{"exclusive_only": true}); !failed {
		t.Fatal("accepted exclusive_only without a login")
	}
	// The newest room is shared. Filtering after limit=1 would return nothing.
	h.fakes["alpha"].Receive(a, "older", "friend", "Friend", "hello", nil, false)
	older := h.chatOn("alpha", "Chat older")
	if err := h.nets["alpha"].MC.Store.PutEvent(h.ctx, &event.Event{
		ID: "$shared", RoomID: p.MXID, Sender: "@friend:alpha.mcp.local",
		Timestamp: time.Now().Add(time.Minute).UnixMilli(), Type: event.EventMessage,
		Content: event.Content{Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: "newer"}},
	}); err != nil {
		t.Fatal(err)
	}
	args["login_id"], args["limit"] = "first", 1
	rows = decode[[]map[string]string](t, h.ok("alpha_chats", args))
	if len(rows) != 1 || rows[0]["chat_id"] != p.MXID.String() {
		t.Fatal("expected the shared room first")
	}
	args["exclusive_only"] = true
	rows = decode[[]map[string]string](t, h.ok("alpha_chats", args))
	if len(rows) != 1 || rows[0]["chat_id"] != older.ID || rows[0]["login_scope"] != "exclusive" {
		t.Fatalf("shared room hid older account history: %+v", rows)
	}
}

func TestReadOneAfterReactions(t *testing.T) {
	h := setup(t, policy.DefaultConfig())
	a := h.link("alpha", "first")
	h.fakes["alpha"].Receive(a, "one", "friend", "Friend", "hello", nil, false)
	chat := h.chatOn("alpha", "Chat one")
	args := map[string]any{"chat_id": chat.ID, "limit": 1}
	eventually(t, "message stored", func() bool {
		return strings.Contains(h.ok("alpha_read", args), "hello")
	})
	for _, eid := range []id.EventID{"$r1", "$r2", "$r3"} {
		err := h.nets["alpha"].MC.Store.PutEvent(h.ctx, &event.Event{
			ID: eid, RoomID: id.RoomID(chat.ID), Sender: "@friend:alpha.mcp.local",
			Timestamp: time.Now().Add(time.Second).UnixMilli(), Type: event.EventReaction,
			Content: event.Content{Parsed: &event.ReactionEventContent{}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(h.ok("alpha_read", args), "hello") {
		t.Fatal("reactions hid the newest message")
	}
}
