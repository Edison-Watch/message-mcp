package tools

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/Edison-Watch/message-mcp/internal/policy"
)

// Each network has its own tools, named <network>_<verb>, so a tool's name
// says which app it touches. All are registered; only those of networks with a
// linked account are listed.

// Verbs are the per-network tools, without the network prefix.
var Verbs = []string{"chats", "read", "send", "react"}

// AccountPoll is how often to look for accounts the network itself removed,
// e.g. unlinked from the phone.
const AccountPoll = 30 * time.Second

// ---------- tool list ----------

// ServerOptions are the options the MCP server needs before Register.
func (t *Tools) ServerOptions() []server.ServerOption {
	hooks := &server.Hooks{}
	// A list hook rather than WithToolFilter, which also blocks calls: a client
	// with an old list should hear "not linked", not "tool not found".
	hooks.AddAfterListTools(func(ctx context.Context, _ any, _ *mcp.ListToolsRequest, res *mcp.ListToolsResult) {
		linked := t.linkedNets(ctx)
		var out []mcp.Tool
		for _, tool := range res.Tools {
			if n := t.toolNet[tool.Name]; n == nil || slices.Contains(linked, n.ID) {
				out = append(out, tool)
			}
		}
		res.Tools = out
	})
	return []server.ServerOption{server.WithToolCapabilities(true), server.WithHooks(hooks)}
}

// isLinked reports whether the network has an account, connected or not:
// stored history stays readable while an account is offline.
func (n *Net) isLinked(ctx context.Context) bool {
	user, err := n.user(ctx)
	return err == nil && user != nil && len(user.GetUserLogins()) > 0
}

// AccountsChanged tells clients to refresh their tool list if the set of
// linked networks differs from what they were last told.
func (t *Tools) AccountsChanged(ctx context.Context) {
	t.linkedMu.Lock()
	defer t.linkedMu.Unlock()
	now := t.linkedNets(ctx)
	if t.server == nil || slices.Equal(now, t.linked) {
		return
	}
	t.linked = now
	t.server.SendNotificationToAllClients(mcp.MethodNotificationToolsListChanged, nil)
}

// tellCaller notifies the caller once when its login is complete and the
// network's tools are new.
func (t *Tools) tellCaller(ctx context.Context, ls *loginSession) {
	ls.mu.Lock()
	tell := !ls.told && ls.err == nil && ls.step != nil && ls.step.Type == bridgev2.LoginStepTypeComplete
	ls.told = ls.told || tell
	ls.mu.Unlock()
	if tell {
		t.notifyCaller(ctx)
	}
}

// notifyCaller sends list_changed on the running call, ahead of its reply. The
// broadcast in AccountsChanged reaches only sessions that are listening, which
// a gateway that opens a session per call is not.
func (t *Tools) notifyCaller(ctx context.Context) {
	// Fails only when the caller has no session to notify.
	_ = t.server.SendNotificationToClient(ctx, mcp.MethodNotificationToolsListChanged, nil)
}

func (t *Tools) linkedNets(ctx context.Context) []string {
	var out []string
	for _, n := range t.nets {
		if n.isLinked(ctx) {
			out = append(out, n.ID)
		}
	}
	return out
}

// WatchAccounts keeps the tool list right when an account goes away without a
// logout call, checking at every interval. It returns when ctx ends.
func (t *Tools) WatchAccounts(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			t.AccountsChanged(ctx)
		}
	}
}

// ---------- registration ----------

type netHandler func(context.Context, *call) (*mcp.CallToolResult, error)

func (t *Tools) registerPerNetwork(s *server.MCPServer) {
	t.toolNet = map[string]*Net{}
	for _, n := range t.nets {
		chatID := "Chat ID from " + n.ID + "_chats"
		messageID := "Message ID from " + n.ID + "_read"
		add := func(verb, desc string, h netHandler, args ...mcp.ToolOption) {
			name := n.ID + "_" + verb
			t.toolNet[name] = n
			s.AddTool(mcp.NewTool(name, append([]mcp.ToolOption{mcp.WithDescription(desc)}, args...)...),
				func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
					if !n.isLinked(ctx) {
						return errResult("%s is not linked. Link it with login_start (network %q).", n.ID, n.ID)
					}
					c := &call{t: t, n: n, verb: verb, req: req}
					if err := c.checkIDs(); err != nil {
						return errResult("%v", err)
					}
					return h(ctx, c)
				})
		}

		add("chats", n.Name+" chats, most recently active first. Filter by name or to groups, or pass chat_id for one chat's details and members.", t.netChats,
			mcp.WithString("query", mcp.Description("Only chats whose name contains this text")),
			mcp.WithBoolean("groups_only", mcp.Description("Only group chats")),
			mcp.WithString("chat_id", mcp.Description("Return this chat's details and members. Use alone (limit caps the members).")),
			mcp.WithString("login_id", mcp.Description("Only chats for this login from accounts_list. Results say whether history is shared across logins.")),
			mcp.WithBoolean("exclusive_only", mcp.Description("Only chats whose history belongs to login_id alone. Requires login_id.")),
			mcp.WithNumber("limit", mcp.Description("Max chats, or max members with chat_id (default 30)")))

		media := "saves one message's attachment to a local file and returns its path"
		if t.remote {
			media = "returns one message's attachment (images inline, other files as an embedded resource)"
		}
		add("read", "Read "+n.Name+" messages. chat_id: a chat's history, oldest first. query: search the last 30 days, newest first (add chat_id to search one chat). media_message_id: "+media+".", t.netRead,
			mcp.WithString("chat_id", mcp.Description(chatID)),
			mcp.WithString("query", mcp.Description("Text to search for")),
			mcp.WithString("before", mcp.Description("Only messages older than this message_id, for paging back. History only, not with query.")),
			mcp.WithNumber("limit", mcp.Description("Max messages (default 20)")),
			mcp.WithString("media_message_id", mcp.Description("Get the image, video, voice note or file attached to this message. Use alone.")))

		file := "a file (file_path, or file_base64 with file_name)"
		if t.remote {
			file = "a file (file_base64 with file_name)"
		}
		add("send", "Send to a "+n.Name+" chat: text, "+file+", or both (text becomes the caption). reply_to makes it a reply. Subject to the policy gate (see policy_status).", t.netSend,
			mcp.WithString("chat_id", mcp.Required(), mcp.Description(chatID)),
			mcp.WithString("text", mcp.Description("Message text, or the caption when a file is sent")),
			mcp.WithString("reply_to", mcp.Description("Reply to this message in the same chat. "+messageID)),
			mcp.WithString("file_base64", mcp.Description("The file's bytes, base64-encoded. Requires file_name.")),
			mcp.WithString("file_name", mcp.Description("File name, e.g. photo.jpg (with file_base64)")),
			mcp.WithString("file_path", mcp.Description("Absolute path of a local file (local mode only)")))

		add("react", "React to a "+n.Name+" message with an emoji. Subject to the policy gate.", t.netReact,
			mcp.WithString("message_id", mcp.Required(), mcp.Description(messageID)),
			mcp.WithString("emoji", mcp.Required(), mcp.Description("A single emoji, e.g. 👍")))
	}
	t.linkedMu.Lock()
	defer t.linkedMu.Unlock()
	t.server, t.linked = s, t.linkedNets(context.Background())
}

// ---------- arguments ----------

// call is one call to a per-network tool.
type call struct {
	t    *Tools
	n    *Net
	verb string
	req  mcp.CallToolRequest
}

func (c *call) tool() string           { return c.n.ID + "_" + c.verb }
func (c *call) str(name string) string { return c.req.GetString(name, "") }

// limit treats zero and negative values as "not set".
func (c *call) limit(def int) int {
	if v := c.req.GetInt("limit", def); v > 0 {
		return v
	}
	return def
}

// given returns which of the named arguments were set. Empty strings and false
// count as unset: agents often fill in every optional argument.
func (c *call) given(names ...string) []string {
	var out []string
	for _, name := range names {
		if v, ok := c.req.GetArguments()[name]; ok && v != nil && v != "" && v != false {
			out = append(out, name)
		}
	}
	return out
}

// checkIDs rejects chat and message IDs of another network, so that a tool's
// name always matches the app it touched. An ID ends in its network's server
// name, compared whole: WhatsApp's is a suffix of the others'.
func (c *call) checkIDs() error {
	for _, arg := range []string{"chat_id", "message_id", "reply_to", "before", "media_message_id"} {
		v := c.str(arg)
		if v == "" {
			continue
		}
		srv := v[strings.LastIndexByte(v, ':')+1:]
		if srv == c.n.MC.Server {
			continue
		}
		for _, other := range c.t.nets {
			if srv == other.MC.Server {
				return fmt.Errorf("%s: %s belongs to %s. Use %s_%s", c.tool(), arg, other.ID, other.ID, c.verb)
			}
		}
		return fmt.Errorf("%s: unknown %s %s", c.tool(), arg, v)
	}
	return nil
}

func (c *call) portal(ctx context.Context) (*bridgev2.Portal, error) {
	v := c.str("chat_id")
	p, err := c.n.Bridge.GetPortalByMXID(ctx, id.RoomID(v))
	if err == nil && p == nil {
		err = fmt.Errorf("unknown chat_id %s", v)
	}
	return p, err
}

// message loads the message an argument names.
func (c *call) message(ctx context.Context, arg string) (*event.Event, error) {
	v := c.str(arg)
	evt, err := c.n.MC.Store.GetEvent(ctx, id.EventID(v))
	if err == nil && evt == nil {
		err = fmt.Errorf("unknown %s %s", arg, v)
	}
	return evt, err
}

// ---------- chats ----------

func (t *Tools) netChats(ctx context.Context, c *call) (*mcp.CallToolResult, error) {
	filters := c.given("query", "groups_only", "login_id", "exclusive_only")
	if c.str("chat_id") != "" {
		if len(filters) > 0 {
			return errResult("%s: chat_id is used alone, not with %s", c.tool(), strings.Join(filters, ", "))
		}
		return t.chatDetails(ctx, c)
	}
	loginID, exclusive := c.str("login_id"), c.req.GetBool("exclusive_only", false)
	if exclusive && loginID == "" {
		return errResult("%s: exclusive_only requires login_id", c.tool())
	}
	inLogin := func(*bridgev2.Portal) bool { return true }
	if loginID != "" {
		var err error
		if inLogin, err = c.n.loginFilter(ctx, loginID, exclusive); err != nil {
			return errResult("%v", err)
		}
	}
	query, groups := strings.ToLower(c.str("query")), c.req.GetBool("groups_only", false)
	chats, err := c.n.chats(ctx, func(p *bridgev2.Portal) bool {
		return inLogin(p) && (!groups || p.RoomType != database.RoomTypeDM) &&
			strings.Contains(strings.ToLower(p.Name), query)
	}, c.limit(30))
	if err != nil {
		return nil, err
	} else if len(chats) == 0 {
		if query != "" || groups {
			return mcp.NewToolResultText("No chats match."), nil
		}
		return mcp.NewToolResultText("No chats yet. They appear as messages arrive or history syncs."), nil
	}
	if loginID != "" {
		for i := range chats {
			chats[i].LoginID = loginID
			chats[i].LoginScope = "exclusive"
			if chats[i].shared {
				chats[i].LoginScope = "shared"
			}
		}
	}
	return jsonResult(chats)
}

// loginFilter keeps the chats of one login.
func (n *Net) loginFilter(ctx context.Context, loginID string, exclusive bool) (func(*bridgev2.Portal) bool, error) {
	login, err := n.Bridge.GetExistingUserLoginByID(ctx, networkid.UserLoginID(loginID))
	if err != nil {
		return nil, err
	} else if login == nil || login.UserMXID != n.MC.UserMXID {
		return nil, fmt.Errorf("unknown login_id on %s", n.ID)
	}
	// Shared rooms have no receiver. Only include them when the bridge
	// records this login as a participant.
	shared := map[networkid.PortalKey]bool{}
	if !exclusive {
		memberships, err := n.Bridge.DB.UserPortal.GetAllForLogin(ctx, login.UserLogin)
		if err != nil {
			return nil, err
		}
		for _, m := range memberships {
			if m.Portal.Receiver == "" {
				shared[m.Portal] = true
			}
		}
	}
	return func(p *bridgev2.Portal) bool { return string(p.Receiver) == loginID || shared[p.PortalKey] }, nil
}

func (t *Tools) chatDetails(ctx context.Context, c *call) (*mcp.CallToolResult, error) {
	n := c.n
	p, err := c.portal(ctx)
	if err != nil {
		return errResult("%v", err)
	}
	stored, err := n.MC.Store.Members(ctx, p.MXID)
	if err != nil {
		return nil, err
	}
	own := t.isOwn(ctx, n)
	inbound, err := n.MC.Store.LastInbound(ctx, p.MXID, own)
	if err != nil {
		return nil, err
	}
	members := []map[string]any{}
	for _, uid := range realMembers(n, stored) {
		ghostID, _ := n.MC.ParseGhostMXID(uid)
		members = append(members, map[string]any{"name": t.senderName(ctx, n, uid), "id": string(ghostID), "is_me": own(uid)})
	}
	sort.Slice(members, func(i, j int) bool { return fmt.Sprint(members[i]["name"]) < fmt.Sprint(members[j]["name"]) })
	info := map[string]any{
		"chat_id": p.MXID.String(), "network": n.ID, "name": p.Name, "type": chatType(p), "topic": p.Topic,
		"member_count": len(members), "members": members[:min(len(members), c.limit(30))],
	}
	window := t.gate.Config().ReplyFirstWindow
	if inbound.IsZero() {
		info["agent_can_reply"] = false
		info["why"] = "no message from the other side yet (reply-first)"
	} else {
		info["last_inbound_at"] = inbound.Format(time.RFC3339)
		info["agent_can_reply"] = window == 0 || time.Since(inbound) <= window
	}
	return jsonResult(info)
}

// ---------- read ----------

func (t *Tools) netRead(ctx context.Context, c *call) (*mcp.CallToolResult, error) {
	switch {
	case c.str("media_message_id") != "":
		if extra := c.given("chat_id", "query", "before", "limit"); len(extra) > 0 {
			return errResult("%s: media_message_id is used alone, not with %s", c.tool(), strings.Join(extra, ", "))
		}
		evt, err := c.message(ctx, "media_message_id")
		if err != nil {
			return errResult("%v", err)
		}
		return t.mediaDownload(ctx, c.n, evt)
	case c.str("before") != "" && (c.str("query") != "" || c.str("chat_id") == ""):
		return errResult("%s: before pages a chat's history: use it with chat_id and without query", c.tool())
	case c.str("query") != "":
		return t.searchMessages(ctx, c)
	case c.str("chat_id") != "":
		return t.readHistory(ctx, c)
	}
	return errResult("%s: pass chat_id, query or media_message_id", c.tool())
}

func (t *Tools) readHistory(ctx context.Context, c *call) (*mcp.CallToolResult, error) {
	n := c.n
	p, err := c.portal(ctx)
	if err != nil {
		return errResult("%v", err)
	}
	limit := c.limit(20)
	var before time.Time
	if c.str("before") != "" {
		anchor, err := c.message(ctx, "before")
		if err != nil {
			return errResult("%v", err)
		} else if anchor.RoomID != p.MXID {
			return errResult("%s: the before message is not in chat_id", c.tool())
		}
		before = time.UnixMilli(anchor.Timestamp)
	}
	evts, err := n.MC.Store.RecentEvents(ctx, p.MXID, []string{event.EventMessage.Type, event.EventReaction.Type}, limit*3, before)
	if err != nil {
		return nil, err
	}
	reactions := map[id.EventID][]string{}
	var msgs []*event.Event
	for _, e := range evts {
		if e.Type.Type == event.EventReaction.Type {
			if r, ok := e.Content.Parsed.(*event.ReactionEventContent); ok {
				reactions[r.RelatesTo.EventID] = append(reactions[r.RelatesTo.EventID], r.RelatesTo.Key+" "+t.senderName(ctx, n, e.Sender))
			}
		} else if len(msgs) < limit {
			msgs = append(msgs, e)
		}
	}
	// A burst of reactions can fill the whole event window. Keep the
	// reaction annotations bounded, but still return the requested messages.
	if len(msgs) < limit && len(evts) == limit*3 {
		msgs, err = n.MC.Store.RecentEvents(ctx, p.MXID, []string{event.EventMessage.Type}, limit, before)
		if err != nil {
			return nil, err
		}
	}
	var out []map[string]any
	for i := len(msgs) - 1; i >= 0; i-- {
		item := t.formatMessage(ctx, n, msgs[i])
		if item == nil {
			continue
		}
		delete(item, "chat_id")
		delete(item, "network")
		if rs := reactions[msgs[i].ID]; len(rs) > 0 {
			item["reactions"] = rs
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return mcp.NewToolResultText("No messages stored for this chat."), nil
	}
	return jsonResult(out)
}

func (t *Tools) searchMessages(ctx context.Context, c *call) (*mcp.CallToolResult, error) {
	evts, err := c.n.MC.Store.SearchMessages(ctx, c.str("query"), id.RoomID(c.str("chat_id")), c.limit(20))
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, e := range evts {
		if item := t.formatMessage(ctx, c.n, e); item != nil {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		// Checked only now: a chat the network deleted has no portal, but its
		// stored messages stay searchable.
		if c.str("chat_id") != "" {
			if _, err := c.portal(ctx); err != nil {
				return errResult("%v", err)
			}
		}
		return mcp.NewToolResultText("No messages match."), nil
	}
	return jsonResult(out)
}

// ---------- send ----------

func (t *Tools) netSend(ctx context.Context, c *call) (*mcp.CallToolResult, error) {
	text, b64, name, path := c.str("text"), c.str("file_base64"), c.str("file_name"), c.str("file_path")
	switch {
	case c.str("chat_id") == "":
		return errResult("%s: chat_id is required", c.tool())
	case path != "" && t.remote:
		return errResult("this server is remote and can't read your files: send the file as file_base64 with file_name")
	case path != "" && b64 != "":
		return errResult("%s: pass file_path or file_base64, not both", c.tool())
	case b64 != "" && name == "":
		return errResult("%s: file_name is required with file_base64", c.tool())
	case name != "" && b64 == "":
		return errResult("%s: file_name needs file_base64", c.tool())
	case text == "" && b64 == "" && path == "":
		return errResult("%s: pass text or a file", c.tool())
	}
	p, err := c.portal(ctx)
	if err != nil {
		return errResult("%v", err)
	}
	kind := policy.KindText
	var reply *event.RelatesTo
	if c.str("reply_to") != "" {
		orig, err := c.message(ctx, "reply_to")
		if err != nil {
			return errResult("%v", err)
		} else if orig.RoomID != p.MXID {
			return errResult("%s: the reply_to message is not in chat_id", c.tool())
		}
		kind, reply = policy.KindReply, (&event.RelatesTo{}).SetReplyTo(orig.ID)
	}
	policyText := text
	build := func() (any, error) {
		return &event.MessageEventContent{MsgType: event.MsgText, Body: text, RelatesTo: reply}, nil
	}
	if b64 != "" || path != "" {
		data, err := readFile(b64, path)
		if err != nil {
			return errResult("%v", err)
		}
		if path == "" {
			path = name
		}
		build = func() (any, error) {
			content, err := c.n.mediaContent(ctx, p, data, filepath.Base(path), text)
			if err != nil {
				return nil, err
			}
			content.RelatesTo = reply
			return content, nil
		}
		sum := sha256.Sum256(data)
		kind, policyText = policy.KindMedia, "file "+hex.EncodeToString(sum[:])+" "+text
	}
	return t.send(ctx, c.n, p, c.tool(), kind, event.EventMessage, build, policyText)
}

// readFile returns the bytes to send, from base64 or a local path.
func readFile(b64, path string) ([]byte, error) {
	if b64 != "" {
		if base64.StdEncoding.DecodedLen(len(b64)) > maxMediaSize {
			return nil, fmt.Errorf("file is larger than the %d MB limit", maxMediaSize>>20)
		}
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, fmt.Errorf("file_base64 is not valid base64: %w", err)
		}
		return data, nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read file: %w", err)
	} else if st.IsDir() {
		return nil, fmt.Errorf("file_path is a directory")
	} else if st.Size() > maxMediaSize {
		return nil, fmt.Errorf("file is %d MB; the limit is %d MB", st.Size()>>20, maxMediaSize>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read file: %w", err)
	}
	return data, nil
}

// mediaContent stores a file and builds the message that carries it.
func (n *Net) mediaContent(ctx context.Context, p *bridgev2.Portal, data []byte, name, caption string) (*event.MessageEventContent, error) {
	mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))
	if mimeType == "" {
		mimeType = http.DetectContentType(data)
	}
	mimeType = strings.SplitN(mimeType, ";", 2)[0]
	msgType := event.MsgFile
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		msgType = event.MsgImage
	case strings.HasPrefix(mimeType, "video/"):
		msgType = event.MsgVideo
	case strings.HasPrefix(mimeType, "audio/"):
		msgType = event.MsgAudio
	}
	uri, _, err := n.MC.BotIntent().UploadMedia(ctx, p.MXID, data, name, mimeType)
	if err != nil {
		return nil, err
	}
	body := name
	if caption != "" {
		body = caption
	}
	return &event.MessageEventContent{
		MsgType: msgType, Body: body, FileName: name, URL: uri,
		Info: &event.FileInfo{MimeType: mimeType, Size: len(data)},
	}, nil
}

func (t *Tools) netReact(ctx context.Context, c *call) (*mcp.CallToolResult, error) {
	emoji := c.str("emoji")
	if c.str("message_id") == "" || emoji == "" {
		return errResult("%s: message_id and emoji are required", c.tool())
	}
	orig, err := c.message(ctx, "message_id")
	if err != nil {
		return errResult("%v", err)
	}
	p, err := c.n.Bridge.GetPortalByMXID(ctx, orig.RoomID)
	if err != nil {
		return nil, err
	} else if p == nil {
		return errResult("the chat for this message no longer exists")
	}
	build := func() (any, error) {
		return &event.ReactionEventContent{RelatesTo: event.RelatesTo{Type: event.RelAnnotation, EventID: orig.ID, Key: emoji}}, nil
	}
	return t.send(ctx, c.n, p, c.tool(), policy.KindReact, event.EventReaction, build, emoji)
}
