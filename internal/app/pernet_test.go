package app_test

import (
	"encoding/base64"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"maunium.net/go/mautrix/id"

	"github.com/Edison-Watch/message-mcp/internal/policy"
)

var sharedTools = []string{"accounts_list", "audit_log", "login_start", "login_status", "login_submit", "logout", "networks_list", "policy_status"}

// listed returns the names tools/list shows, sorted.
func (h *harness) listed() []string {
	h.t.Helper()
	res, err := h.mcp.ListTools(h.ctx, mcp.ListToolsRequest{})
	if err != nil {
		h.t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
		if strings.Contains(tl.Description, "\u2014") {
			h.t.Errorf("%s: em-dash in description", tl.Name)
		}
	}
	slices.Sort(names)
	return names
}

func (h *harness) wantListed(when string, networks ...string) {
	h.t.Helper()
	want := slices.Clone(sharedTools)
	for _, n := range networks {
		want = append(want, n+"_chats", n+"_read", n+"_send", n+"_react")
	}
	slices.Sort(want)
	if got := h.listed(); !slices.Equal(got, want) {
		h.t.Fatalf("%s: listed %v, want %v", when, got, want)
	}
}

func (h *harness) wantError(tool string, args map[string]any, contains string) {
	h.t.Helper()
	if text, isErr := h.call(tool, args); !isErr || !strings.Contains(text, contains) {
		h.t.Errorf("%s %v: want error with %q, got error=%v %q", tool, args, contains, isErr, text)
	}
}

func TestToolListFollowsLinkedNetworks(t *testing.T) {
	h := setup(t, policy.DefaultConfig())
	changed := make(chan struct{}, 10)
	h.mcp.OnNotification(func(n mcp.JSONRPCNotification) {
		if n.Method == mcp.MethodNotificationToolsListChanged {
			changed <- struct{}{}
		}
	})
	notified := func(what string, want bool) {
		t.Helper()
		wait := 5 * time.Second
		if !want {
			wait = 200 * time.Millisecond
		}
		select {
		case <-changed:
			if !want {
				t.Fatalf("%s: unexpected list_changed", what)
			}
			// The caller hears it twice here: on its call and as a listener.
			for quiet := false; !quiet; {
				select {
				case <-changed:
				case <-time.After(200 * time.Millisecond):
					quiet = true
				}
			}
		case <-time.After(wait):
			if want {
				t.Fatalf("%s: no list_changed", what)
			}
		}
	}

	h.wantListed("nothing linked")
	h.wantError("alpha_read", map[string]any{"query": "x"}, "alpha is not linked. Link it with login_start")

	h.link("alpha", "one")
	notified("first alpha account", true)
	h.wantListed("alpha linked", "alpha")
	second := h.link("alpha", "two")
	notified("second alpha account", false)
	h.link("beta", "three")
	notified("beta account", true)
	h.wantListed("both linked", "alpha", "beta")

	h.ok("logout", map[string]any{"network": "alpha", "login_id": "one"})
	notified("one of two alpha accounts removed", false)
	h.wantListed("alpha keeps an account", "alpha", "beta")

	// The network drops the last account itself: found by the periodic check.
	second.Logout(h.ctx)
	h.wantListed("alpha dropped remotely", "beta")
	go h.tools.WatchAccounts(h.ctx, 10*time.Millisecond)
	notified("alpha dropped remotely", true)
	h.wantError("alpha_send", map[string]any{"chat_id": "x", "text": "x"}, "not linked")
}

// oneMessage links a network and returns a chat with one incoming message.
// A gateway opens a session per call and never listens, so the call that
// changes the list must carry the notification itself.
func TestTheCallThatChangesTheListSaysSo(t *testing.T) {
	h := setup(t, policy.DefaultConfig())
	web := httptest.NewServer(server.NewStreamableHTTPServer(h.srv))
	defer web.Close()
	call := func(tool string, args map[string]any) (told bool) {
		t.Helper()
		c, err := client.NewStreamableHttpClient(web.URL + "/mcp")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		var heard atomic.Bool
		c.OnNotification(func(n mcp.JSONRPCNotification) {
			if n.Method == mcp.MethodNotificationToolsListChanged {
				heard.Store(true)
			}
		})
		if err := c.Start(h.ctx); err != nil {
			t.Fatal(err)
		}
		init := mcp.InitializeRequest{}
		init.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
		if _, err := c.Initialize(h.ctx, init); err != nil {
			t.Fatal(err)
		}
		req := mcp.CallToolRequest{}
		req.Params.Name, req.Params.Arguments = tool, args
		if res, err := c.CallTool(h.ctx, req); err != nil || res.IsError {
			t.Fatalf("%s: %v %v", tool, err, res)
		}
		return heard.Load()
	}
	link := func(user string) bool {
		t.Helper()
		if call("login_start", map[string]any{"network": "alpha"}) {
			t.Error("login_start: told before anything changed")
		}
		return call("login_submit", map[string]any{"values": map[string]any{"username": user}})
	}

	if !link("one") {
		t.Error("first account: not told")
	}
	if call("login_status", nil) {
		t.Error("login_status: told twice")
	}
	if link("two") {
		t.Error("second account: told, but no tools changed")
	}
	if call("logout", map[string]any{"network": "alpha", "login_id": "one"}) {
		t.Error("one of two accounts removed: told, but no tools changed")
	}
	if !call("logout", map[string]any{"network": "alpha", "login_id": "two"}) {
		t.Error("last account removed: not told")
	}
}

func (h *harness) oneMessage(network, room string, image []byte) (chatID, messageID string) {
	h.t.Helper()
	ul, _ := h.nets[network].Bridge.GetExistingUserLoginByID(h.ctx, "me")
	if ul == nil {
		ul = h.link(network, "me")
	}
	h.fakes[network].Receive(ul, room, "friend", "Friend", "hello "+room, image, false)
	chatID = h.chatOn(network, "Chat "+room).ID
	eventually(h.t, "message in "+room, func() bool {
		text, _ := h.call(network+"_read", map[string]any{"chat_id": chatID})
		if !strings.HasPrefix(text, "[") {
			return false
		}
		messageID = decode[[]map[string]any](h.t, text)[0]["message_id"].(string)
		return true
	})
	return chatID, messageID
}

func TestABlockedFileIsNotStored(t *testing.T) {
	cfg := policy.DefaultConfig()
	cfg.SendingEnabled = false
	h := setup(t, cfg)
	h.link("alpha", "me")
	chatID, _ := h.oneMessage("alpha", "room", nil)
	stored := func() int {
		files, err := os.ReadDir(h.nets["alpha"].MC.MediaDir)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return len(files)
	}
	before := stored()
	h.wantError("alpha_send", map[string]any{"chat_id": chatID, "file_name": "a.txt",
		"file_base64": base64.StdEncoding.EncodeToString([]byte("secret"))}, "blocked by policy")
	if got := stored(); got != before {
		t.Errorf("a blocked send stored %d file(s)", got-before)
	}
	if e := decode[[]map[string]any](t, h.ok("audit_log", map[string]any{"limit": 1}))[0]; e["outcome"] != "blocked" || e["kind"] != "media" {
		t.Errorf("audited as %v", e)
	}
}

func TestSearchReachesADeletedChat(t *testing.T) {
	h := setup(t, policy.DefaultConfig())
	h.link("alpha", "me")
	chatID, messageID := h.oneMessage("alpha", "room", nil)
	portal, err := h.nets["alpha"].Bridge.GetPortalByMXID(h.ctx, id.RoomID(chatID))
	if err != nil || portal == nil {
		t.Fatalf("portal: %v", err)
	}
	text := decode[[]map[string]any](t, h.ok("alpha_read", map[string]any{"chat_id": chatID}))[0]["text"]
	if err := portal.Delete(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.ok("alpha_read", map[string]any{"chat_id": chatID, "query": text}); !strings.Contains(got, messageID) {
		t.Errorf("search in the deleted chat: %s", got)
	}
	h.wantError("alpha_read", map[string]any{"chat_id": "!none:alpha.mcp.local", "query": text}, "unknown chat_id")
}

func TestIDsOfAnotherNetworkAreRejected(t *testing.T) {
	cfg := policy.DefaultConfig()
	cfg.SendingEnabled = true
	h := setup(t, cfg)
	// WhatsApp's server name is a suffix of every other network's.
	h.nets["alpha"].MC.Server = "mcp.local"
	defer func() { h.nets["alpha"].MC.Server = "alpha.mcp.local" }()
	h.link("alpha", "me")
	h.link("beta", "me")
	const alphaChat, betaChat, betaMsg = "!a:mcp.local", "!b:beta.mcp.local", "$b:beta.mcp.local"
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"alpha_read", map[string]any{"chat_id": betaChat}, "chat_id belongs to beta. Use beta_read"},
		{"alpha_chats", map[string]any{"chat_id": betaChat}, "chat_id belongs to beta. Use beta_chats"},
		{"alpha_send", map[string]any{"chat_id": betaChat, "text": "x"}, "chat_id belongs to beta. Use beta_send"},
		{"alpha_send", map[string]any{"chat_id": alphaChat, "text": "x", "reply_to": betaMsg}, "reply_to belongs to beta"},
		{"alpha_read", map[string]any{"chat_id": alphaChat, "before": betaMsg}, "before belongs to beta"},
		{"alpha_read", map[string]any{"media_message_id": betaMsg}, "media_message_id belongs to beta"},
		{"alpha_react", map[string]any{"message_id": betaMsg, "emoji": "👍"}, "message_id belongs to beta. Use beta_react"},
		{"beta_read", map[string]any{"chat_id": alphaChat}, "chat_id belongs to alpha. Use alpha_read"},
	} {
		h.wantError(tc.tool, tc.args, tc.want)
	}
	if n := len(h.fakes["alpha"].Sent()) + len(h.fakes["beta"].Sent()); n != 0 {
		t.Fatalf("%d messages were sent", n)
	}
	if text := h.ok("audit_log", nil); text != "No send attempts yet." {
		t.Fatalf("argument errors were audited: %s", text)
	}
}

func TestMergedToolArguments(t *testing.T) {
	cfg := policy.DefaultConfig()
	cfg.SendingEnabled = true
	h := setup(t, cfg)
	c1, m1 := h.oneMessage("alpha", "c1", nil)
	c2, m2 := h.oneMessage("alpha", "c2", []byte("\x89PNG\r\n\x1a\nimage"))
	b64 := base64.StdEncoding.EncodeToString([]byte("file bytes"))
	doc := filepath.Join(h.dir, "doc.txt")
	if err := os.WriteFile(doc, []byte("local file"), 0o600); err != nil {
		t.Fatal(err)
	}

	type args = map[string]any
	for _, tc := range []struct {
		tool string
		args args
		want string
	}{
		{"alpha_chats", args{"exclusive_only": true}, "exclusive_only requires login_id"},
		{"alpha_chats", args{"chat_id": c1, "query": "x"}, "chat_id is used alone, not with query"},
		{"alpha_chats", args{"chat_id": c1, "groups_only": true}, "chat_id is used alone"},
		{"alpha_chats", args{"chat_id": c1, "login_id": "me"}, "chat_id is used alone"},
		{"alpha_read", args{}, "pass chat_id, query or media_message_id"},
		{"alpha_read", args{"before": m1}, "before pages a chat's history"},
		{"alpha_read", args{"before": m1, "query": "x", "chat_id": c1}, "before pages a chat's history"},
		{"alpha_read", args{"before": m2, "chat_id": c1}, "the before message is not in chat_id"},
		{"alpha_read", args{"media_message_id": m2, "chat_id": c2}, "media_message_id is used alone, not with chat_id"},
		{"alpha_read", args{"media_message_id": m2, "query": "x"}, "media_message_id is used alone"},
		{"alpha_read", args{"media_message_id": m2, "limit": 5}, "media_message_id is used alone"},
		{"alpha_read", args{"media_message_id": m1}, "no media"},
		{"alpha_send", args{"text": "x"}, "chat_id is required"},
		{"alpha_send", args{"chat_id": c1}, "pass text or a file"},
		{"alpha_send", args{"chat_id": c1, "text": ""}, "pass text or a file"},
		{"alpha_send", args{"chat_id": c1, "file_base64": b64}, "file_name is required with file_base64"},
		{"alpha_send", args{"chat_id": c1, "file_name": "a.txt", "text": "x"}, "file_name needs file_base64"},
		{"alpha_send", args{"chat_id": c1, "file_base64": b64, "file_name": "a.txt", "file_path": doc}, "not both"},
		{"alpha_send", args{"chat_id": c1, "file_base64": "%%%", "file_name": "a.txt"}, "not valid base64"},
		{"alpha_send", args{"chat_id": c1, "file_path": h.dir}, "is a directory"},
		{"alpha_send", args{"chat_id": c1, "text": "x", "reply_to": m2}, "the reply_to message is not in chat_id"},
		{"alpha_react", args{"message_id": m1, "emoji": ""}, "message_id and emoji are required"},
		{"alpha_react", args{"emoji": "👍"}, "message_id and emoji are required"},
	} {
		h.wantError(tc.tool, tc.args, tc.want)
	}
	if text := h.ok("audit_log", nil); text != "No send attempts yet." {
		t.Fatalf("argument errors were audited: %s", text)
	}

	// Reads. Empty and false optional arguments count as unset.
	chats := func(a args) int {
		t.Helper()
		text := h.ok("alpha_chats", a)
		if text == "No chats match." {
			return 0
		}
		return len(decode[[]map[string]any](t, text))
	}
	for _, tc := range []struct {
		args args
		want int
	}{
		{args{}, 2}, {args{"limit": 1}, 1}, {args{"limit": -1}, 2}, {args{"query": "CHAT C2"}, 1}, {args{"query": "nope"}, 0},
		{args{"query": "", "chat_id": "", "groups_only": false}, 2}, {args{"login_id": "me", "query": "c1"}, 1},
	} {
		if got := chats(tc.args); got != tc.want {
			t.Errorf("alpha_chats %v: %d chats, want %d", tc.args, got, tc.want)
		}
	}
	groups := chats(args{"groups_only": true})
	for _, c := range h.chats() {
		if c.Type != "dm" {
			groups--
		}
	}
	if groups != 0 {
		t.Errorf("groups_only is off by %d", groups)
	}
	info := decode[map[string]any](t, h.ok("alpha_chats", args{"chat_id": c1, "limit": 1}))
	if info["network"] != "alpha" || info["agent_can_reply"] != true || info["member_count"] == nil || len(info["members"].([]any)) > 1 {
		t.Errorf("chat details: %v", info)
	}
	if text := h.ok("alpha_read", args{"query": "hello", "chat_id": c1}); !strings.Contains(text, "hello c1") || strings.Contains(text, "hello c2") {
		t.Errorf("search in one chat: %s", text)
	}
	if text := h.ok("alpha_read", args{"chat_id": c1, "before": m1}); text != "No messages stored for this chat." {
		t.Errorf("before the first message: %s", text)
	}

	// Sends: one message each, with the right kind in the audit log.
	for _, tc := range []struct {
		kind  string
		reply bool
		args  args
	}{
		{"text", false, args{"text": "plain"}},
		{"reply", true, args{"text": "a reply", "reply_to": m1}},
		{"media", false, args{"file_base64": b64, "file_name": "a.txt"}},
		{"media", false, args{"file_path": doc, "text": "a caption"}},
		{"media", true, args{"file_path": doc, "text": "as reply", "reply_to": m1}},
	} {
		tc.args["chat_id"] = c1
		before := len(h.fakes["alpha"].Sent())
		h.ok("alpha_send", tc.args)
		sent := h.fakes["alpha"].Sent()[before:]
		if len(sent) != 1 || (sent[0].ReplyTo != "") != tc.reply || (len(sent[0].Media) > 0) != (tc.kind == "media") {
			t.Errorf("%v arrived as %+v", tc.args, sent)
		}
		if text, _ := tc.args["text"].(string); text != "" && len(sent) == 1 && sent[0].Text != text {
			t.Errorf("text or caption: got %q, want %q", sent[0].Text, text)
		}
		e := decode[[]map[string]any](t, h.ok("audit_log", args{"limit": 1}))[0]
		if e["network"] != "alpha" || e["tool"] != "alpha_send" || e["kind"] != tc.kind || e["outcome"] != "sent" {
			t.Errorf("%v audited as %v", tc.args, e)
		}
	}
}
