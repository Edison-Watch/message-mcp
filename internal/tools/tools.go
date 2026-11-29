// Package tools exposes a bridgev2 bridge as MCP tools.
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/Edison-Watch/message-mcp/internal/mcpbridge"
	"github.com/Edison-Watch/message-mcp/internal/policy"
)

const (
	sendTimeout  = 45 * time.Second
	maxMediaSize = 64 << 20
)

type Tools struct {
	br        *bridgev2.Bridge
	mc        *mcpbridge.Connector
	gate      *policy.Gate
	exportDir string
	login     *loginSession
	mu        sync.Mutex
}

func New(br *bridgev2.Bridge, mc *mcpbridge.Connector, gate *policy.Gate, exportDir string) *Tools {
	return &Tools{br: br, mc: mc, gate: gate, exportDir: exportDir}
}

func jsonResult(v any) (*mcp.CallToolResult, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return mcp.NewToolResultText(string(b)), nil
}

func errResult(format string, a ...any) (*mcp.CallToolResult, error) {
	return mcp.NewToolResultError(fmt.Sprintf(format, a...)), nil
}

// Register adds all tools to an MCP server.
func (t *Tools) Register(s *server.MCPServer) {
	network := t.br.Network.GetName().DisplayName
	chatID := mcp.WithString("chat_id", mcp.Required(), mcp.Description("Chat ID from chats_list"))
	messageID := mcp.WithString("message_id", mcp.Required(), mcp.Description("Message ID from messages_read"))

	// Accounts
	s.AddTool(mcp.NewTool("accounts_list", mcp.WithDescription("List linked messaging accounts and their connection state.")), t.accountsList)
	var flows []string
	for _, f := range t.br.Network.GetLoginFlows() {
		flows = append(flows, fmt.Sprintf("%q (%s)", f.ID, f.Description))
	}
	s.AddTool(mcp.NewTool("account_login_start",
		mcp.WithDescription("Start linking a "+network+" account. Returns the first login step. Flows: "+strings.Join(flows, "; ")),
		mcp.WithString("flow", mcp.Required(), mcp.Description("Login flow ID")),
	), t.loginStart)
	s.AddTool(mcp.NewTool("account_login_submit",
		mcp.WithDescription("Submit input for the current login step, e.g. {\"phone_number\": \"+447700900123\"}. Keys are the field ids from the step."),
		mcp.WithObject("values", mcp.Required(), mcp.Description("Field id to value")),
	), t.loginSubmit)
	s.AddTool(mcp.NewTool("account_login_status", mcp.WithDescription("Get the current login step, e.g. whether the user has entered the pairing code yet.")), t.loginStatus)
	s.AddTool(mcp.NewTool("account_logout",
		mcp.WithDescription("Unlink an account. This removes the linked device and its stored session."),
		mcp.WithString("login_id", mcp.Required(), mcp.Description("login_id from accounts_list")),
	), t.accountLogout)

	// Chats
	s.AddTool(mcp.NewTool("chats_list",
		mcp.WithDescription("List chats, most recently active first."),
		mcp.WithNumber("limit", mcp.Description("Max chats (default 30)")),
	), t.chatsList)
	s.AddTool(mcp.NewTool("chats_search",
		mcp.WithDescription("Find chats whose name contains the query."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Text to look for in chat names")),
		mcp.WithNumber("limit", mcp.Description("Max chats (default 30)")),
	), t.chatsSearch)
	s.AddTool(mcp.NewTool("chat_info", mcp.WithDescription("Details about one chat: name, type, members, last activity, whether the agent may reply."), chatID), t.chatInfo)

	// Messages
	s.AddTool(mcp.NewTool("messages_read",
		mcp.WithDescription("Read messages in a chat, oldest first."),
		chatID,
		mcp.WithNumber("limit", mcp.Description("Max messages (default 20)")),
		mcp.WithString("before", mcp.Description("Only messages older than this message_id (for paging back)")),
	), t.messagesRead)
	s.AddTool(mcp.NewTool("messages_search",
		mcp.WithDescription("Search stored messages (last 30 days) for text, newest first."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Text to look for")),
		mcp.WithString("chat_id", mcp.Description("Limit to one chat")),
		mcp.WithNumber("limit", mcp.Description("Max results (default 20)")),
	), t.messagesSearch)
	s.AddTool(mcp.NewTool("messages_send",
		mcp.WithDescription("Send a text message. Subject to the policy gate (see policy_status)."),
		chatID, mcp.WithString("text", mcp.Required(), mcp.Description("Message text")),
	), t.messagesSend)
	s.AddTool(mcp.NewTool("messages_reply",
		mcp.WithDescription("Reply to a specific message. Subject to the policy gate."),
		messageID, mcp.WithString("text", mcp.Required(), mcp.Description("Reply text")),
	), t.messagesReply)
	s.AddTool(mcp.NewTool("messages_react",
		mcp.WithDescription("React to a message with an emoji. Subject to the policy gate."),
		messageID, mcp.WithString("emoji", mcp.Required(), mcp.Description("A single emoji, e.g. 👍")),
	), t.messagesReact)

	// Media
	s.AddTool(mcp.NewTool("media_download",
		mcp.WithDescription("Save the image, video, voice note or file attached to a message to a local file and return its path."),
		messageID,
	), t.mediaDownload)
	s.AddTool(mcp.NewTool("media_send",
		mcp.WithDescription("Send a local file (image, video, audio or document) to a chat. Subject to the policy gate."),
		chatID,
		mcp.WithString("file_path", mcp.Required(), mcp.Description("Absolute path of the file to send")),
		mcp.WithString("caption", mcp.Description("Optional caption")),
	), t.mediaSend)

	// Groups
	s.AddTool(mcp.NewTool("groups_list",
		mcp.WithDescription("List group chats. To post in a group, use messages_send with its chat_id."),
		mcp.WithNumber("limit", mcp.Description("Max groups (default 50)")),
	), t.groupsList)
	s.AddTool(mcp.NewTool("group_members", mcp.WithDescription("List the members of a group chat."), chatID), t.groupMembers)

	// Safety
	s.AddTool(mcp.NewTool("policy_status", mcp.WithDescription("Current send limits, how much budget is left, and whether sending is enabled.")), t.policyStatus)
	s.AddTool(mcp.NewTool("audit_log",
		mcp.WithDescription("Recent send attempts, allowed and blocked, with the reason."),
		mcp.WithNumber("limit", mcp.Description("Max entries (default 20)")),
	), t.auditLog)
}

func (t *Tools) user(ctx context.Context) (*bridgev2.User, error) {
	return t.br.GetUserByMXID(ctx, t.mc.UserMXID)
}

// ---------- accounts ----------

func (t *Tools) accountsList(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	user, err := t.user(ctx)
	if err != nil {
		return nil, err
	}
	states := t.mc.LoginStates()
	var out []map[string]any
	for _, ul := range user.GetUserLogins() {
		out = append(out, map[string]any{
			"network":  t.br.Network.GetName().NetworkID,
			"login_id": string(ul.ID),
			"account":  ul.RemoteName,
			"state":    string(states[ul.ID].StateEvent),
		})
	}
	if len(out) == 0 {
		return mcp.NewToolResultText("No accounts linked. Use account_login_start."), nil
	}
	return jsonResult(out)
}

func (t *Tools) loginStart(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	user, err := t.user(ctx)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	if t.login != nil && t.login.proc != nil {
		t.login.proc.Cancel()
	}
	proc, err := t.br.Network.CreateLogin(ctx, user, req.GetString("flow", ""))
	if err != nil {
		t.mu.Unlock()
		return errResult("could not start login: %v", err)
	}
	t.login = &loginSession{proc: proc, started: time.Now()}
	ls := t.login
	t.mu.Unlock()
	step, err := proc.Start(t.br.BackgroundCtx)
	ls.set(step, err)
	if err == nil {
		ls.advance(t.br.BackgroundCtx)
	}
	return jsonResult(describeStep(step, err, false))
}

func (t *Tools) loginSubmit(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	t.mu.Lock()
	ls := t.login
	t.mu.Unlock()
	if ls == nil {
		return errResult("no login in progress; call account_login_start first")
	}
	raw, _ := req.GetArguments()["values"].(map[string]any)
	values := map[string]string{}
	for k, v := range raw {
		values[k] = fmt.Sprint(v)
	}
	if err := ls.submit(t.br.BackgroundCtx, t.br.BackgroundCtx, values); err != nil {
		return errResult("login step failed: %v", err)
	}
	step, err, waiting := ls.snapshot()
	return jsonResult(describeStep(step, err, waiting))
}

func (t *Tools) loginStatus(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	t.mu.Lock()
	ls := t.login
	t.mu.Unlock()
	if ls == nil {
		return jsonResult(describeStep(nil, nil, false))
	}
	step, err, waiting := ls.snapshot()
	return jsonResult(describeStep(step, err, waiting))
}

func (t *Tools) accountLogout(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ul, err := t.br.GetExistingUserLoginByID(ctx, networkid.UserLoginID(req.GetString("login_id", "")))
	if err != nil {
		return nil, err
	} else if ul == nil {
		return errResult("unknown login_id")
	}
	ul.Logout(ctx)
	return jsonResult(map[string]any{"status": "logged_out", "login_id": string(ul.ID)})
}

// ---------- chats ----------

type chatSummary struct {
	ID       string `json:"chat_id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	LastTime string `json:"last_message_at,omitempty"`
	ts       int64
}

func chatType(p *bridgev2.Portal) string {
	switch p.RoomType {
	case database.RoomTypeDM:
		return "dm"
	case database.RoomTypeSpace:
		return "space"
	default:
		return "group"
	}
}

func (t *Tools) chats(ctx context.Context, filter func(*bridgev2.Portal) bool, limit int) ([]chatSummary, error) {
	portals, err := t.br.GetAllPortalsWithMXID(ctx)
	if err != nil {
		return nil, err
	}
	activity, err := t.mc.Store.LastActivity(ctx)
	if err != nil {
		return nil, err
	}
	var out []chatSummary
	for _, p := range portals {
		if p.RoomType == database.RoomTypeSpace || (filter != nil && !filter(p)) {
			continue
		}
		c := chatSummary{ID: p.MXID.String(), Name: p.Name, Type: chatType(p), ts: activity[p.MXID]}
		if c.ts > 0 {
			c.LastTime = time.UnixMilli(c.ts).Format(time.RFC3339)
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ts > out[j].ts })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (t *Tools) chatsList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	chats, err := t.chats(ctx, nil, req.GetInt("limit", 30))
	if err != nil {
		return nil, err
	} else if len(chats) == 0 {
		return mcp.NewToolResultText("No chats yet. They appear as messages arrive or history syncs."), nil
	}
	return jsonResult(chats)
}

func (t *Tools) chatsSearch(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	q := strings.ToLower(req.GetString("query", ""))
	chats, err := t.chats(ctx, func(p *bridgev2.Portal) bool { return strings.Contains(strings.ToLower(p.Name), q) }, req.GetInt("limit", 30))
	if err != nil {
		return nil, err
	} else if len(chats) == 0 {
		return mcp.NewToolResultText("No chats match."), nil
	}
	return jsonResult(chats)
}

func (t *Tools) portal(ctx context.Context, chatID string) (*bridgev2.Portal, error) {
	p, err := t.br.GetPortalByMXID(ctx, id.RoomID(chatID))
	if err != nil {
		return nil, err
	} else if p == nil {
		return nil, fmt.Errorf("unknown chat_id %s", chatID)
	}
	return p, nil
}

func (t *Tools) chatInfo(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	p, err := t.portal(ctx, req.GetString("chat_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	members, err := t.mc.Store.Members(ctx, p.MXID)
	if err != nil {
		return nil, err
	}
	inbound, err := t.mc.Store.LastInbound(ctx, p.MXID, t.isOwn(ctx))
	if err != nil {
		return nil, err
	}
	info := map[string]any{
		"chat_id": p.MXID.String(), "name": p.Name, "type": chatType(p), "topic": p.Topic,
		"network": t.br.Network.GetName().NetworkID, "members": len(t.realMembers(members)),
	}
	cfg := t.gate.Config()
	if inbound.IsZero() {
		info["agent_can_reply"] = false
		info["why"] = "no message from the other side yet (reply-first)"
	} else {
		info["last_inbound_at"] = inbound.Format(time.RFC3339)
		info["agent_can_reply"] = cfg.ReplyFirstWindow == 0 || time.Since(inbound) <= cfg.ReplyFirstWindow
	}
	return jsonResult(info)
}

func (t *Tools) realMembers(members map[id.UserID]*event.MemberEventContent) []id.UserID {
	var out []id.UserID
	for uid, m := range members {
		if _, ok := t.mc.ParseGhostMXID(uid); ok && m.Membership == event.MembershipJoin {
			out = append(out, uid)
		}
	}
	return out
}

func (t *Tools) groupsList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	chats, err := t.chats(ctx, func(p *bridgev2.Portal) bool { return p.RoomType != database.RoomTypeDM }, req.GetInt("limit", 50))
	if err != nil {
		return nil, err
	} else if len(chats) == 0 {
		return mcp.NewToolResultText("No group chats yet."), nil
	}
	return jsonResult(chats)
}

func (t *Tools) groupMembers(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	p, err := t.portal(ctx, req.GetString("chat_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	members, err := t.mc.Store.Members(ctx, p.MXID)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, uid := range t.realMembers(members) {
		ghostID, _ := t.mc.ParseGhostMXID(uid)
		out = append(out, map[string]any{"name": t.senderName(ctx, uid), "id": string(ghostID), "is_me": t.isOwn(ctx)(uid)})
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["name"]) < fmt.Sprint(out[j]["name"]) })
	return jsonResult(map[string]any{"chat_id": p.MXID.String(), "name": p.Name, "member_count": len(out), "members": out})
}

// ---------- messages ----------

// isOwn reports whether a sender is the local user: the agent, or the user's
// own account ghost (messages they typed on their phone).
func (t *Tools) isOwn(ctx context.Context) func(id.UserID) bool {
	user, _ := t.user(ctx)
	return func(sender id.UserID) bool {
		if sender == t.mc.UserMXID {
			return true
		}
		ghostID, ok := t.mc.ParseGhostMXID(sender)
		if !ok || user == nil {
			return false
		}
		for _, ul := range user.GetUserLogins() {
			if ul.Client != nil && ul.Client.IsThisUser(ctx, ghostID) {
				return true
			}
		}
		return false
	}
}

func (t *Tools) senderName(ctx context.Context, sender id.UserID) string {
	if sender == t.mc.UserMXID {
		return "me (via agent)"
	}
	if uid, ok := t.mc.ParseGhostMXID(sender); ok {
		if t.isOwn(ctx)(sender) {
			return "me"
		}
		if g, err := t.br.GetGhostByID(ctx, uid); err == nil && g != nil && g.Name != "" {
			return g.Name
		}
		return string(uid)
	}
	return sender.String()
}

func (t *Tools) formatMessage(ctx context.Context, e *event.Event) map[string]any {
	m, ok := e.Content.Parsed.(*event.MessageEventContent)
	if !ok {
		return nil
	}
	item := map[string]any{
		"message_id": e.ID.String(),
		"chat_id":    e.RoomID.String(),
		"from":       t.senderName(ctx, e.Sender),
		"at":         time.UnixMilli(e.Timestamp).Format(time.RFC3339),
		"text":       m.Body,
	}
	switch m.MsgType {
	case event.MsgText, event.MsgNotice, event.MsgEmote:
	default:
		item["kind"] = strings.TrimPrefix(string(m.MsgType), "m.")
		if m.URL != "" {
			item["has_media"] = true
			item["file_name"] = m.FileName
			if m.Body != "" && m.Body != m.FileName {
				item["caption"] = m.Body
			}
		}
	}
	if r := m.RelatesTo.GetReplyTo(); r != "" {
		item["reply_to"] = r.String()
	}
	return item
}

func (t *Tools) messagesRead(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	roomID := id.RoomID(req.GetString("chat_id", ""))
	limit := req.GetInt("limit", 20)
	var before time.Time
	if b := req.GetString("before", ""); b != "" {
		anchor, err := t.mc.Store.GetEvent(ctx, id.EventID(b))
		if err != nil || anchor == nil {
			return errResult("unknown before message_id %s", b)
		}
		before = time.UnixMilli(anchor.Timestamp)
	}
	evts, err := t.mc.Store.RecentEvents(ctx, roomID, []string{event.EventMessage.Type, event.EventReaction.Type}, limit*3, before)
	if err != nil {
		return nil, err
	}
	reactions := map[id.EventID][]string{}
	var msgs []*event.Event
	for _, e := range evts {
		if e.Type.Type == event.EventReaction.Type {
			if r, ok := e.Content.Parsed.(*event.ReactionEventContent); ok {
				reactions[r.RelatesTo.EventID] = append(reactions[r.RelatesTo.EventID], r.RelatesTo.Key+" "+t.senderName(ctx, e.Sender))
			}
		} else if len(msgs) < limit {
			msgs = append(msgs, e)
		}
	}
	var out []map[string]any
	for i := len(msgs) - 1; i >= 0; i-- {
		item := t.formatMessage(ctx, msgs[i])
		if item == nil {
			continue
		}
		delete(item, "chat_id")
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

func (t *Tools) messagesSearch(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	evts, err := t.mc.Store.SearchMessages(ctx, req.GetString("query", ""), id.RoomID(req.GetString("chat_id", "")), req.GetInt("limit", 20))
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, e := range evts {
		if item := t.formatMessage(ctx, e); item != nil {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		return mcp.NewToolResultText("No messages match."), nil
	}
	return jsonResult(out)
}

// send runs the policy gate, then the send, then records the outcome.
func (t *Tools) send(ctx context.Context, tool string, roomID id.RoomID, evtType event.Type, content any, policyText string, isReaction bool) (*mcp.CallToolResult, error) {
	p, err := t.portal(ctx, roomID.String())
	if err != nil {
		return errResult("%v", err)
	}
	account := string(p.Receiver)
	if account == "" {
		if user, _ := t.user(ctx); user != nil {
			if ul := user.GetDefaultLogin(); ul != nil {
				account = string(ul.ID)
			}
		}
	}
	inbound, err := t.mc.Store.LastInbound(ctx, roomID, t.isOwn(ctx))
	if err != nil {
		return nil, err
	}
	r := policy.Request{Tool: tool, Account: account, ChatID: roomID.String(), Text: policyText, LastInbound: inbound, IsReaction: isReaction}

	t.gate.Lock()
	defer t.gate.Unlock()
	d, err := t.gate.Check(ctx, r)
	if err != nil {
		return nil, err
	}
	if !d.Allowed {
		_ = t.gate.Record(ctx, r, d, "blocked", "", "")
		return errResult("blocked by policy [%s]: %s", d.Rule, d.Reason)
	}
	evtID, sendErr := t.mc.SendAsUser(ctx, roomID, evtType, content, sendTimeout)
	if sendErr != nil {
		_ = t.gate.Record(ctx, r, d, "failed", evtID.String(), sendErr.Error())
		return errResult("%v", sendErr)
	}
	_ = t.gate.Record(ctx, r, d, "sent", evtID.String(), "")
	return jsonResult(map[string]any{"status": "sent", "message_id": evtID.String()})
}

func (t *Tools) messagesSend(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	text := req.GetString("text", "")
	return t.send(ctx, "messages_send", id.RoomID(req.GetString("chat_id", "")), event.EventMessage,
		&event.MessageEventContent{MsgType: event.MsgText, Body: text}, text, false)
}

func (t *Tools) target(ctx context.Context, messageID string) (*event.Event, error) {
	evt, err := t.mc.Store.GetEvent(ctx, id.EventID(messageID))
	if err != nil {
		return nil, err
	} else if evt == nil {
		return nil, fmt.Errorf("unknown message_id %s", messageID)
	}
	return evt, nil
}

func (t *Tools) messagesReply(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	orig, err := t.target(ctx, req.GetString("message_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	text := req.GetString("text", "")
	content := &event.MessageEventContent{MsgType: event.MsgText, Body: text}
	content.RelatesTo = (&event.RelatesTo{}).SetReplyTo(orig.ID)
	return t.send(ctx, "messages_reply", orig.RoomID, event.EventMessage, content, text, false)
}

func (t *Tools) messagesReact(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	orig, err := t.target(ctx, req.GetString("message_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	emoji := req.GetString("emoji", "")
	content := &event.ReactionEventContent{RelatesTo: event.RelatesTo{Type: event.RelAnnotation, EventID: orig.ID, Key: emoji}}
	return t.send(ctx, "messages_react", orig.RoomID, event.EventReaction, content, emoji, true)
}

// ---------- media ----------

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (t *Tools) mediaDownload(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	evt, err := t.target(ctx, req.GetString("message_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	m, ok := evt.Content.Parsed.(*event.MessageEventContent)
	if !ok || m.URL == "" {
		return errResult("this message has no media, or it failed to download from the network")
	}
	parsed, err := m.URL.Parse()
	if err != nil {
		return errResult("bad media reference: %v", err)
	}
	path, fileName, mimeType, err := t.mc.Store.GetMedia(ctx, parsed.FileID)
	if err != nil {
		return errResult("media not stored locally: %v", err)
	}
	data, err := t.mc.Store.ReadMediaFile(path)
	if err != nil {
		return errResult("could not read media: %v", err)
	}
	if fileName == "" {
		fileName = m.FileName
	}
	if fileName == "" {
		fileName = parsed.FileID
		if exts, _ := mime.ExtensionsByType(mimeType); len(exts) > 0 {
			fileName += exts[0]
		}
	}
	if err = os.MkdirAll(t.exportDir, 0o700); err != nil {
		return nil, err
	}
	out := filepath.Join(t.exportDir, parsed.FileID[:8]+"-"+unsafeName.ReplaceAllString(filepath.Base(fileName), "_"))
	if err = os.WriteFile(out, data, 0o600); err != nil {
		return nil, err
	}
	return jsonResult(map[string]any{"path": out, "mime_type": mimeType, "size": len(data), "kind": strings.TrimPrefix(string(m.MsgType), "m.")})
}

func (t *Tools) mediaSend(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	roomID := id.RoomID(req.GetString("chat_id", ""))
	path := req.GetString("file_path", "")
	caption := req.GetString("caption", "")
	st, err := os.Stat(path)
	if err != nil {
		return errResult("cannot read file: %v", err)
	} else if st.IsDir() {
		return errResult("file_path is a directory")
	} else if st.Size() > maxMediaSize {
		return errResult("file is %d MB; the limit is %d MB", st.Size()>>20, maxMediaSize>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return errResult("cannot read file: %v", err)
	}
	mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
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
	name := filepath.Base(path)
	uri, _, err := t.mc.BotIntent().UploadMedia(ctx, roomID, data, name, mimeType)
	if err != nil {
		return nil, err
	}
	body := name
	if caption != "" {
		body = caption
	}
	content := &event.MessageEventContent{
		MsgType: msgType, Body: body, FileName: name, URL: uri,
		Info: &event.FileInfo{MimeType: mimeType, Size: len(data)},
	}
	sum := sha256.Sum256(data)
	return t.send(ctx, "media_send", roomID, event.EventMessage, content, "file "+hex.EncodeToString(sum[:])+" "+caption, false)
}

// ---------- safety ----------

func (t *Tools) policyStatus(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	user, err := t.user(ctx)
	if err != nil {
		return nil, err
	}
	var out []policy.Status
	for _, ul := range user.GetUserLogins() {
		st, err := t.gate.Status(ctx, string(ul.ID))
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	if len(out) == 0 {
		return jsonResult(map[string]any{"sending_enabled": t.gate.Config().SendingEnabled, "accounts": "none linked"})
	}
	return jsonResult(out)
}

func (t *Tools) auditLog(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	entries, err := t.gate.Audit(ctx, req.GetInt("limit", 20))
	if err != nil {
		return nil, err
	} else if len(entries) == 0 {
		return mcp.NewToolResultText("No send attempts yet."), nil
	}
	return jsonResult(entries)
}
