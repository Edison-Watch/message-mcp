// Package tools exposes a bridgev2 bridge as MCP tools.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/Edison-Watch/message-mcp/internal/mcpbridge"
)

const sendTimeout = 45 * time.Second

type Tools struct {
	br    *bridgev2.Bridge
	mc    *mcpbridge.Connector
	login *loginSession
	mu    sync.Mutex
}

func New(br *bridgev2.Bridge, mc *mcpbridge.Connector) *Tools {
	return &Tools{br: br, mc: mc}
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

	s.AddTool(mcp.NewTool("accounts_list",
		mcp.WithDescription("List linked messaging accounts and their connection state."),
	), t.accountsList)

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
	s.AddTool(mcp.NewTool("account_login_status",
		mcp.WithDescription("Get the current login step, e.g. whether the user has entered the pairing code yet."),
	), t.loginStatus)

	s.AddTool(mcp.NewTool("chats_list",
		mcp.WithDescription("List chats, most recently active first."),
		mcp.WithNumber("limit", mcp.Description("Max chats (default 30)")),
		mcp.WithString("query", mcp.Description("Only chats whose name contains this text")),
	), t.chatsList)
	s.AddTool(mcp.NewTool("messages_read",
		mcp.WithDescription("Read recent messages in a chat, oldest first."),
		mcp.WithString("chat_id", mcp.Required(), mcp.Description("Chat ID from chats_list")),
		mcp.WithNumber("limit", mcp.Description("Max messages (default 20)")),
	), t.messagesRead)
	s.AddTool(mcp.NewTool("messages_send",
		mcp.WithDescription("Send a text message to a chat."),
		mcp.WithString("chat_id", mcp.Required(), mcp.Description("Chat ID from chats_list")),
		mcp.WithString("text", mcp.Required(), mcp.Description("Message text")),
	), t.messagesSend)
	s.AddTool(mcp.NewTool("messages_reply",
		mcp.WithDescription("Reply to a specific message."),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("Message ID from messages_read")),
		mcp.WithString("text", mcp.Required(), mcp.Description("Reply text")),
	), t.messagesReply)
	s.AddTool(mcp.NewTool("messages_react",
		mcp.WithDescription("React to a message with an emoji."),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("Message ID from messages_read")),
		mcp.WithString("emoji", mcp.Required(), mcp.Description("A single emoji, e.g. 👍")),
	), t.messagesReact)
}

func (t *Tools) user(ctx context.Context) (*bridgev2.User, error) {
	return t.br.GetUserByMXID(ctx, t.mc.UserMXID)
}

func (t *Tools) accountsList(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	user, err := t.user(ctx)
	if err != nil {
		return nil, err
	}
	states := t.mc.LoginStates()
	var out []map[string]any
	for _, ul := range user.GetUserLogins() {
		st := states[ul.ID]
		out = append(out, map[string]any{
			"network":  t.br.Network.GetName().NetworkID,
			"login_id": string(ul.ID),
			"account":  ul.RemoteName,
			"state":    string(st.StateEvent),
		})
	}
	if len(out) == 0 {
		return mcp.NewToolResultText("No accounts linked. Use account_login_start."), nil
	}
	return jsonResult(out)
}

func (t *Tools) loginStart(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	flow := req.GetString("flow", "")
	user, err := t.user(ctx)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	if t.login != nil && t.login.proc != nil {
		t.login.proc.Cancel()
	}
	proc, err := t.br.Network.CreateLogin(ctx, user, flow)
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

func (t *Tools) chatsList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	limit := req.GetInt("limit", 30)
	query := strings.ToLower(req.GetString("query", ""))
	portals, err := t.br.GetAllPortalsWithMXID(ctx)
	if err != nil {
		return nil, err
	}
	activity, err := t.mc.Store.LastActivity(ctx)
	if err != nil {
		return nil, err
	}
	type chat struct {
		ID       string `json:"chat_id"`
		Name     string `json:"name"`
		Type     string `json:"type"`
		LastTime string `json:"last_message_at,omitempty"`
		ts       int64
	}
	var chats []chat
	for _, p := range portals {
		if query != "" && !strings.Contains(strings.ToLower(p.Name), query) {
			continue
		}
		kind := "group"
		if p.RoomType == "dm" {
			kind = "dm"
		}
		c := chat{ID: p.MXID.String(), Name: p.Name, Type: kind, ts: activity[p.MXID]}
		if c.ts > 0 {
			c.LastTime = time.UnixMilli(c.ts).Format(time.RFC3339)
		}
		chats = append(chats, c)
	}
	sort.Slice(chats, func(i, j int) bool { return chats[i].ts > chats[j].ts })
	if len(chats) > limit {
		chats = chats[:limit]
	}
	if len(chats) == 0 {
		return mcp.NewToolResultText("No chats yet. They appear as messages arrive or history syncs."), nil
	}
	return jsonResult(chats)
}

func (t *Tools) senderName(ctx context.Context, sender id.UserID) string {
	if sender == t.mc.UserMXID {
		return "me (via agent)"
	}
	if uid, ok := t.mc.ParseGhostMXID(sender); ok {
		if g, err := t.br.GetGhostByID(ctx, uid); err == nil && g != nil && g.Name != "" {
			return g.Name
		}
		return string(uid)
	}
	return sender.String()
}

func (t *Tools) messagesRead(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	roomID := id.RoomID(req.GetString("chat_id", ""))
	limit := req.GetInt("limit", 20)
	evts, err := t.mc.Store.RecentEvents(ctx, roomID, []string{event.EventMessage.Type, event.EventReaction.Type}, limit*3, time.Time{})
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
		e := msgs[i]
		m, ok := e.Content.Parsed.(*event.MessageEventContent)
		if !ok {
			continue
		}
		item := map[string]any{
			"message_id": e.ID.String(),
			"from":       t.senderName(ctx, e.Sender),
			"at":         time.UnixMilli(e.Timestamp).Format(time.RFC3339),
			"text":       m.Body,
		}
		if m.MsgType != event.MsgText && m.MsgType != event.MsgNotice {
			item["kind"] = string(m.MsgType)
		}
		if r := m.RelatesTo.GetReplyTo(); r != "" {
			item["reply_to"] = r.String()
		}
		if rs := reactions[e.ID]; len(rs) > 0 {
			item["reactions"] = rs
		}
		out = append(out, item)
	}
	if len(out) == 0 {
		return mcp.NewToolResultText("No messages stored for this chat yet."), nil
	}
	return jsonResult(out)
}

func (t *Tools) send(ctx context.Context, roomID id.RoomID, evtType event.Type, content any) (*mcp.CallToolResult, error) {
	if portal, err := t.br.GetPortalByMXID(ctx, roomID); err != nil || portal == nil {
		return errResult("unknown chat_id %s", roomID)
	}
	evtID, err := t.mc.SendAsUser(ctx, roomID, evtType, content, sendTimeout)
	if err != nil {
		return errResult("%v", err)
	}
	return jsonResult(map[string]any{"status": "sent", "message_id": evtID.String()})
}

func (t *Tools) messagesSend(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return t.send(ctx, id.RoomID(req.GetString("chat_id", "")), event.EventMessage,
		&event.MessageEventContent{MsgType: event.MsgText, Body: req.GetString("text", "")})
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
	content := &event.MessageEventContent{MsgType: event.MsgText, Body: req.GetString("text", "")}
	content.RelatesTo = (&event.RelatesTo{}).SetReplyTo(orig.ID)
	return t.send(ctx, orig.RoomID, event.EventMessage, content)
}

func (t *Tools) messagesReact(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	orig, err := t.target(ctx, req.GetString("message_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	content := &event.ReactionEventContent{RelatesTo: event.RelatesTo{
		Type: event.RelAnnotation, EventID: orig.ID, Key: req.GetString("emoji", ""),
	}}
	return t.send(ctx, orig.RoomID, event.EventReaction, content)
}
