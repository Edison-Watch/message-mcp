// Package tools exposes one or more bridgev2 bridges as a single set of MCP tools.
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"go.mau.fi/util/l10n"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/Edison-Watch/message-mcp/internal/browserlogin"
	"github.com/Edison-Watch/message-mcp/internal/loginprefs"
	"github.com/Edison-Watch/message-mcp/internal/mcpbridge"
	"github.com/Edison-Watch/message-mcp/internal/policy"
)

const (
	sendTimeout  = 45 * time.Second
	maxMediaSize = 64 << 20
)

// Net is one running network bridge.
type Net struct {
	ID   string
	Name string
	Note string
	loginprefs.Prefs
	Bridge *bridgev2.Bridge
	MC     *mcpbridge.Connector
}

type Tools struct {
	nets      []*Net
	gate      *policy.Gate
	exportDir string
	login     *loginSession
	mu        sync.Mutex
	// Remote mode: forms on the public URL, media as content instead of paths.
	formHost FormHost
	remote   bool
	// browser is a local Chromium-based browser used for sign-in windows, or "".
	browser string
}

// SetRemote switches the tools to remote mode (see FormHost). The server cannot
// open windows on the user's machine, so browser sign-in is off.
func (t *Tools) SetRemote(host FormHost) { t.formHost, t.remote, t.browser = host, true, "" }

func New(nets []*Net, gate *policy.Gate, exportDir string) *Tools {
	return &Tools{nets: nets, gate: gate, exportDir: exportDir, browser: browserlogin.Find()}
}

const existingFlow = "existing"

func (t *Tools) canOpenInbox(n *Net) bool {
	return !t.remote && t.browser != "" && n.InboxURL != "" && n.BrowserFlow != "" &&
		!slices.Contains(n.HiddenFlows, n.BrowserFlow)
}

// Networks with a regular inbox tab use their local form by default.
// Only an explicit browser flow should open an isolated window for them.
func (t *Tools) defaultFlow(n *Net) string {
	usable := func(id string) bool { return id != "" && !slices.Contains(n.HiddenFlows, id) }
	if t.canOpenInbox(n) && usable(n.PasswordFlow) {
		return n.PasswordFlow
	}
	if t.browser != "" && usable(n.BrowserFlow) {
		return n.BrowserFlow
	}
	if usable(n.PasswordFlow) {
		return n.PasswordFlow
	}
	if usable(n.BrowserFlow) {
		return n.BrowserFlow
	}
	if flows := t.advertisedFlows(n); len(flows) > 0 {
		return flows[0].ID
	}
	return ""
}

// advertisedFlows leaves out HiddenFlows (they need developer credentials).
func (t *Tools) advertisedFlows(n *Net) []bridgev2.LoginFlow {
	var out []bridgev2.LoginFlow
	for _, f := range n.Bridge.Network.GetLoginFlows() {
		if !slices.Contains(n.HiddenFlows, f.ID) {
			out = append(out, f)
		}
	}
	if t.canOpenInbox(n) {
		out = append(out, bridgev2.LoginFlow{ID: existingFlow,
			Name: l10n.Unlocalized("Use regular browser profile"), Description: l10n.Unlocalized("Open the regular inbox tab and finish linking manually in the local form.")})
	}
	return out
}

// loginNote says how the default flow works.
func (t *Tools) loginNote(n *Net) string {
	if t.canOpenInbox(n) {
		return n.Note
	}
	if t.defaultFlow(n) == n.PasswordFlow && n.PasswordNote != "" {
		return n.PasswordNote
	}
	return n.Note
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

// ---------- routing ----------

func (t *Tools) netByID(id string) *Net {
	for _, n := range t.nets {
		if n.ID == id {
			return n
		}
	}
	return nil
}

func (t *Tools) netIDs() []string {
	var ids []string
	for _, n := range t.nets {
		ids = append(ids, n.ID)
	}
	return ids
}

// portal finds which network owns a chat ID.
func (t *Tools) portal(ctx context.Context, chatID string) (*Net, *bridgev2.Portal, error) {
	for _, n := range t.nets {
		p, err := n.Bridge.GetPortalByMXID(ctx, id.RoomID(chatID))
		if err != nil {
			return nil, nil, err
		} else if p != nil {
			return n, p, nil
		}
	}
	return nil, nil, fmt.Errorf("unknown chat_id %s", chatID)
}

// target finds which network stores a message ID.
func (t *Tools) target(ctx context.Context, messageID string) (*Net, *event.Event, error) {
	for _, n := range t.nets {
		evt, err := n.MC.Store.GetEvent(ctx, id.EventID(messageID))
		if err != nil {
			return nil, nil, err
		} else if evt != nil {
			return n, evt, nil
		}
	}
	return nil, nil, fmt.Errorf("unknown message_id %s", messageID)
}

func (n *Net) user(ctx context.Context) (*bridgev2.User, error) {
	return n.Bridge.GetUserByMXID(ctx, n.MC.UserMXID)
}

// ---------- registration ----------

func (t *Tools) Register(s *server.MCPServer) {
	chatID := mcp.WithString("chat_id", mcp.Required(), mcp.Description("Chat ID from chats_list"))
	messageID := mcp.WithString("message_id", mcp.Required(), mcp.Description("Message ID from messages_read"))

	var netLines []string
	for _, n := range t.nets {
		var flows []string
		for _, f := range t.advertisedFlows(n) {
			flows = append(flows, fmt.Sprintf("%q", f.ID))
		}
		netLines = append(netLines, fmt.Sprintf("%s (%s): default flow %q: %s (flows %s)",
			n.ID, n.Name, t.defaultFlow(n), t.loginNote(n), strings.Join(flows, ", ")))
	}

	// Accounts
	s.AddTool(mcp.NewTool("networks_list", mcp.WithDescription("List the messaging networks this server supports and how to log in to each.")), t.networksList)
	s.AddTool(mcp.NewTool("accounts_list", mcp.WithDescription("List linked accounts on all networks and their connection state.")), t.accountsList)
	s.AddTool(mcp.NewTool("account_login_start",
		mcp.WithDescription("Start linking an account. Returns the first login step. Networks:\n"+strings.Join(netLines, "\n")),
		mcp.WithString("network", mcp.Required(), mcp.Description("Network ID: "+strings.Join(t.netIDs(), ", "))),
		mcp.WithString("flow", mcp.Description("Login flow ID. Leave empty for the network's default flow, shown in networks_list.")),
	), t.loginStart)
	s.AddTool(mcp.NewTool("account_login_submit",
		mcp.WithDescription("Submit fields for a user-input login step. Enter cookies, passwords, verification codes and tokens only in the local login form."),
		mcp.WithObject("values", mcp.Required(), mcp.Description("Field id to value")),
	), t.loginSubmit)
	s.AddTool(mcp.NewTool("account_login_status", mcp.WithDescription("Get the current login step, e.g. whether the user has scanned the QR or entered the code.")), t.loginStatus)
	s.AddTool(mcp.NewTool("account_logout",
		mcp.WithDescription("Unlink an account. This removes the linked device and its stored session."),
		mcp.WithString("network", mcp.Required(), mcp.Description("Network ID")),
		mcp.WithString("login_id", mcp.Required(), mcp.Description("login_id from accounts_list")),
	), t.accountLogout)

	// Chats
	netFilter := mcp.WithString("network", mcp.Description("Only this network"))
	s.AddTool(mcp.NewTool("chats_list", mcp.WithDescription("List chats across all networks, most recently active first."),
		mcp.WithString("login_id", mcp.Description("Only chats for this login from accounts_list. Requires network. Results indicate whether history is shared across logins.")),
		mcp.WithBoolean("exclusive_only", mcp.Description("Only chats whose history belongs to this login alone. Requires login_id and network.")),
		mcp.WithNumber("limit", mcp.Description("Max chats (default 30)")), netFilter), t.chatsList)
	s.AddTool(mcp.NewTool("chats_search", mcp.WithDescription("Find chats whose name contains the query."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Text to look for in chat names")),
		mcp.WithNumber("limit", mcp.Description("Max chats (default 30)")), netFilter), t.chatsSearch)
	s.AddTool(mcp.NewTool("chat_info", mcp.WithDescription("Details about one chat: network, name, type, members, last activity, whether the agent may reply."), chatID), t.chatInfo)

	// Messages
	s.AddTool(mcp.NewTool("messages_read", mcp.WithDescription("Read messages in a chat, oldest first."),
		chatID, mcp.WithNumber("limit", mcp.Description("Max messages (default 20)")),
		mcp.WithString("before", mcp.Description("Only messages older than this message_id (for paging back)"))), t.messagesRead)
	s.AddTool(mcp.NewTool("messages_search", mcp.WithDescription("Search stored messages (last 30 days) across networks, newest first."),
		mcp.WithString("query", mcp.Required(), mcp.Description("Text to look for")),
		mcp.WithString("chat_id", mcp.Description("Limit to one chat")), netFilter,
		mcp.WithNumber("limit", mcp.Description("Max results (default 20)"))), t.messagesSearch)
	s.AddTool(mcp.NewTool("messages_send", mcp.WithDescription("Send a text message. Subject to the policy gate (see policy_status)."),
		chatID, mcp.WithString("text", mcp.Required(), mcp.Description("Message text"))), t.messagesSend)
	s.AddTool(mcp.NewTool("messages_reply", mcp.WithDescription("Reply to a specific message. Subject to the policy gate."),
		messageID, mcp.WithString("text", mcp.Required(), mcp.Description("Reply text"))), t.messagesReply)
	s.AddTool(mcp.NewTool("messages_react", mcp.WithDescription("React to a message with an emoji. Subject to the policy gate."),
		messageID, mcp.WithString("emoji", mcp.Required(), mcp.Description("A single emoji, e.g. 👍"))), t.messagesReact)

	// Media
	downloadDesc := "Save the image, video, voice note or file attached to a message to a local file and return its path."
	sendDesc := "Send a file (image, video, audio or document) to a chat, from file_path or file_base64. Subject to the policy gate."
	if t.remote {
		downloadDesc = "Return the image, video, voice note or file attached to a message (images inline, other files as an embedded resource)."
		sendDesc = "Send a file (image, video, audio or document) to a chat: pass its bytes as file_base64 plus file_name. Subject to the policy gate."
	}
	s.AddTool(mcp.NewTool("media_download", mcp.WithDescription(downloadDesc), messageID), t.mediaDownload)
	s.AddTool(mcp.NewTool("media_send", mcp.WithDescription(sendDesc), chatID,
		mcp.WithString("file_path", mcp.Description("Absolute path of a local file (local mode only)")),
		mcp.WithString("file_base64", mcp.Description("The file's bytes, base64-encoded")),
		mcp.WithString("file_name", mcp.Description("File name, e.g. photo.jpg (with file_base64)")),
		mcp.WithString("caption", mcp.Description("Optional caption"))), t.mediaSend)

	// Groups
	s.AddTool(mcp.NewTool("groups_list", mcp.WithDescription("List group chats. To post in a group, use messages_send with its chat_id."),
		mcp.WithNumber("limit", mcp.Description("Max groups (default 50)")), netFilter), t.groupsList)
	s.AddTool(mcp.NewTool("group_members", mcp.WithDescription("List the members of a group chat."), chatID), t.groupMembers)

	// Safety
	s.AddTool(mcp.NewTool("policy_status", mcp.WithDescription("Current send limits per account, how much budget is left, and whether sending is enabled.")), t.policyStatus)
	s.AddTool(mcp.NewTool("audit_log", mcp.WithDescription("Recent send attempts, allowed and blocked, with the reason."),
		mcp.WithNumber("limit", mcp.Description("Max entries (default 20)"))), t.auditLog)
}

// ---------- accounts ----------

func (t *Tools) networksList(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var out []map[string]any
	for _, n := range t.nets {
		var flows []map[string]string
		for _, f := range t.advertisedFlows(n) {
			flows = append(flows, map[string]string{"id": f.ID, "name": fmt.Sprint(f.Name), "description": fmt.Sprint(f.Description)})
		}
		out = append(out, map[string]any{"network": n.ID, "name": n.Name, "login": t.loginNote(n),
			"default_flow": t.defaultFlow(n), "flows": flows})
	}
	return jsonResult(out)
}

func (t *Tools) accountsList(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var out []map[string]any
	for _, n := range t.nets {
		user, err := n.user(ctx)
		if err != nil {
			return nil, err
		}
		states := n.MC.LoginStates()
		for _, ul := range user.GetUserLogins() {
			out = append(out, map[string]any{
				"network": n.ID, "login_id": string(ul.ID), "account": ul.RemoteName, "state": string(states[ul.ID].StateEvent),
			})
		}
	}
	if len(out) == 0 {
		return mcp.NewToolResultText("No accounts linked. Use networks_list, then account_login_start."), nil
	}
	return jsonResult(out)
}

func (t *Tools) loginStart(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	n := t.netByID(req.GetString("network", ""))
	if n == nil {
		return errResult("unknown network; choose one of: %s", strings.Join(t.netIDs(), ", "))
	}
	flow := req.GetString("flow", "")
	if flow == "" {
		flow = t.defaultFlow(n)
	}
	var inboxURL string
	if flow == existingFlow {
		if !t.canOpenInbox(n) {
			return errResult("the existing flow requires a supported network and a local browser")
		}
		flow, inboxURL = n.BrowserFlow, n.InboxURL
	}
	user, err := n.user(ctx)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	if t.login != nil && t.login.proc != nil {
		t.login.stop()
		t.login = nil
	}
	proc, err := n.Bridge.Network.CreateLogin(ctx, user, flow)
	if err != nil {
		t.mu.Unlock()
		return errResult("could not start %s login (flow %q): %v", n.ID, flow, err)
	}
	loginCtx, cancel := context.WithCancel(n.Bridge.BackgroundCtx)
	// Connectors log through the context; without a logger their warnings vanish.
	loginCtx = n.Bridge.Log.With().Str("login_network", n.ID).Logger().WithContext(loginCtx)
	t.login = &loginSession{net: n, proc: proc, ctx: loginCtx, cancel: cancel, formHost: t.formHost, browser: t.browser, inboxURL: inboxURL}
	ls := t.login
	// Keep a password challenge or a failed form from ever switching a
	// regular tab to an isolated window without an explicit flow change.
	if inboxURL != "" || (t.canOpenInbox(n) && flow == n.PasswordFlow) {
		ls.tabBrowser, ls.browser = t.browser, ""
	}
	t.mu.Unlock()
	if err := ls.transition(nil, func() (*bridgev2.LoginStep, error) { return proc.Start(loginCtx) }); err != nil {
		ls.logFailure("Could not start the sign-in", err, nil)
		return errResult("could not start %s login: %v", n.ID, err)
	}
	return ls.result(t.exportDir)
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
	if err := ls.submit(values); err != nil {
		return errResult("login step failed: %v", err)
	}
	return ls.result(t.exportDir)
}

func (t *Tools) loginStatus(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	t.mu.Lock()
	ls := t.login
	t.mu.Unlock()
	if ls == nil {
		return jsonResult(map[string]any{"status": "not_started"})
	}
	return ls.result(t.exportDir)
}

func (t *Tools) accountLogout(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	n := t.netByID(req.GetString("network", ""))
	if n == nil {
		return errResult("unknown network")
	}
	ul, err := n.Bridge.GetExistingUserLoginByID(ctx, networkid.UserLoginID(req.GetString("login_id", "")))
	if err != nil {
		return nil, err
	} else if ul == nil {
		return errResult("unknown login_id on %s", n.ID)
	}
	ul.Logout(ctx)
	return jsonResult(map[string]any{"status": "logged_out", "network": n.ID, "login_id": string(ul.ID)})
}

// ---------- chats ----------

type chatSummary struct {
	ID         string `json:"chat_id"`
	Network    string `json:"network"`
	LoginID    string `json:"login_id,omitempty"`
	LoginScope string `json:"login_scope,omitempty"`
	shared     bool
	Name       string `json:"name"`
	Type       string `json:"type"`
	LastTime   string `json:"last_message_at,omitempty"`
	ts         int64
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

func (t *Tools) chats(ctx context.Context, netID string, filter func(*bridgev2.Portal) bool, limit int) ([]chatSummary, error) {
	var out []chatSummary
	for _, n := range t.nets {
		if netID != "" && n.ID != netID {
			continue
		}
		portals, err := n.Bridge.GetAllPortalsWithMXID(ctx)
		if err != nil {
			return nil, err
		}
		activity, err := n.MC.Store.LastActivity(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range portals {
			if p.RoomType == database.RoomTypeSpace || (filter != nil && !filter(p)) {
				continue
			}
			c := chatSummary{ID: p.MXID.String(), Network: n.ID, Name: p.Name, Type: chatType(p), ts: activity[p.MXID]}
			c.shared = p.Receiver == ""
			if c.ts > 0 {
				c.LastTime = time.UnixMilli(c.ts).Format(time.RFC3339)
			}
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ts > out[j].ts })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (t *Tools) chatsList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	netID, loginID := req.GetString("network", ""), req.GetString("login_id", "")
	exclusive := req.GetBool("exclusive_only", false)
	if exclusive && loginID == "" {
		return errResult("exclusive_only requires login_id and network")
	}
	var filter func(*bridgev2.Portal) bool
	if loginID != "" {
		n := t.netByID(netID)
		if n == nil {
			return errResult("login_id requires a known network")
		}
		login, err := n.Bridge.GetExistingUserLoginByID(ctx, networkid.UserLoginID(loginID))
		if err != nil {
			return nil, err
		}
		if login == nil || login.UserMXID != n.MC.UserMXID {
			return errResult("unknown login_id on %s", netID)
		}
		// Shared rooms have no receiver. Only include them when the bridge
		// records this login as a participant.
		var shared map[networkid.PortalKey]bool
		if !exclusive {
			memberships, err := n.Bridge.DB.UserPortal.GetAllForLogin(ctx, login.UserLogin)
			if err != nil {
				return nil, err
			}
			shared = make(map[networkid.PortalKey]bool)
			for _, m := range memberships {
				if m.Portal.Receiver == "" {
					shared[m.Portal] = true
				}
			}
		}
		filter = func(p *bridgev2.Portal) bool {
			return string(p.Receiver) == loginID || shared[p.PortalKey]
		}
	}
	chats, err := t.chats(ctx, netID, filter, req.GetInt("limit", 30))
	if err != nil {
		return nil, err
	} else if len(chats) == 0 {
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

func (t *Tools) chatsSearch(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	q := strings.ToLower(req.GetString("query", ""))
	chats, err := t.chats(ctx, req.GetString("network", ""),
		func(p *bridgev2.Portal) bool { return strings.Contains(strings.ToLower(p.Name), q) }, req.GetInt("limit", 30))
	if err != nil {
		return nil, err
	} else if len(chats) == 0 {
		return mcp.NewToolResultText("No chats match."), nil
	}
	return jsonResult(chats)
}

func (t *Tools) chatInfo(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	n, p, err := t.portal(ctx, req.GetString("chat_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	members, err := n.MC.Store.Members(ctx, p.MXID)
	if err != nil {
		return nil, err
	}
	inbound, err := n.MC.Store.LastInbound(ctx, p.MXID, t.isOwn(ctx, n))
	if err != nil {
		return nil, err
	}
	info := map[string]any{
		"chat_id": p.MXID.String(), "network": n.ID, "name": p.Name, "type": chatType(p), "topic": p.Topic,
		"members": len(realMembers(n, members)),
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

func realMembers(n *Net, members map[id.UserID]*event.MemberEventContent) []id.UserID {
	var out []id.UserID
	for uid, m := range members {
		if _, ok := n.MC.ParseGhostMXID(uid); ok && m.Membership == event.MembershipJoin {
			out = append(out, uid)
		}
	}
	return out
}

func (t *Tools) groupsList(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	chats, err := t.chats(ctx, req.GetString("network", ""),
		func(p *bridgev2.Portal) bool { return p.RoomType != database.RoomTypeDM }, req.GetInt("limit", 50))
	if err != nil {
		return nil, err
	} else if len(chats) == 0 {
		return mcp.NewToolResultText("No group chats yet."), nil
	}
	return jsonResult(chats)
}

func (t *Tools) groupMembers(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	n, p, err := t.portal(ctx, req.GetString("chat_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	members, err := n.MC.Store.Members(ctx, p.MXID)
	if err != nil {
		return nil, err
	}
	own := t.isOwn(ctx, n)
	var out []map[string]any
	for _, uid := range realMembers(n, members) {
		ghostID, _ := n.MC.ParseGhostMXID(uid)
		out = append(out, map[string]any{"name": t.senderName(ctx, n, uid), "id": string(ghostID), "is_me": own(uid)})
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["name"]) < fmt.Sprint(out[j]["name"]) })
	return jsonResult(map[string]any{"chat_id": p.MXID.String(), "network": n.ID, "name": p.Name, "member_count": len(out), "members": out})
}

// ---------- messages ----------

// isOwn reports whether a sender is the local user: the agent, or the user's
// own account ghost (messages they typed in the app themselves).
func (t *Tools) isOwn(ctx context.Context, n *Net) func(id.UserID) bool {
	user, _ := n.user(ctx)
	return func(sender id.UserID) bool {
		if sender == n.MC.UserMXID {
			return true
		}
		ghostID, ok := n.MC.ParseGhostMXID(sender)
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

func (t *Tools) senderName(ctx context.Context, n *Net, sender id.UserID) string {
	if sender == n.MC.UserMXID {
		return "me (via agent)"
	}
	if uid, ok := n.MC.ParseGhostMXID(sender); ok {
		if t.isOwn(ctx, n)(sender) {
			return "me"
		}
		if g, err := n.Bridge.GetGhostByID(ctx, uid); err == nil && g != nil && g.Name != "" {
			return g.Name
		}
		return string(uid)
	}
	return sender.String()
}

func (t *Tools) formatMessage(ctx context.Context, n *Net, e *event.Event) map[string]any {
	m, ok := e.Content.Parsed.(*event.MessageEventContent)
	if !ok {
		return nil
	}
	item := map[string]any{
		"message_id": e.ID.String(),
		"chat_id":    e.RoomID.String(),
		"network":    n.ID,
		"from":       t.senderName(ctx, n, e.Sender),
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
	n, p, err := t.portal(ctx, req.GetString("chat_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	limit := req.GetInt("limit", 20)
	var before time.Time
	if b := req.GetString("before", ""); b != "" {
		anchor, err := n.MC.Store.GetEvent(ctx, id.EventID(b))
		if err != nil || anchor == nil {
			return errResult("unknown before message_id %s", b)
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

func (t *Tools) messagesSearch(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	query, limit, netID := req.GetString("query", ""), req.GetInt("limit", 20), req.GetString("network", "")
	chat := id.RoomID(req.GetString("chat_id", ""))
	type hit struct {
		item map[string]any
		ts   int64
	}
	var hits []hit
	for _, n := range t.nets {
		if netID != "" && n.ID != netID {
			continue
		}
		evts, err := n.MC.Store.SearchMessages(ctx, query, chat, limit)
		if err != nil {
			return nil, err
		}
		for _, e := range evts {
			if item := t.formatMessage(ctx, n, e); item != nil {
				hits = append(hits, hit{item, e.Timestamp})
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].ts > hits[j].ts })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	if len(hits) == 0 {
		return mcp.NewToolResultText("No messages match."), nil
	}
	out := make([]map[string]any, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return jsonResult(out)
}

// send runs the policy gate, then the send, then records the outcome.
func (t *Tools) send(ctx context.Context, n *Net, p *bridgev2.Portal, tool string, evtType event.Type, content any, policyText string, isReaction bool) (*mcp.CallToolResult, error) {
	login := string(p.Receiver)
	if login == "" {
		if user, _ := n.user(ctx); user != nil {
			if ul := user.GetDefaultLogin(); ul != nil {
				login = string(ul.ID)
			}
		}
	}
	inbound, err := n.MC.Store.LastInbound(ctx, p.MXID, t.isOwn(ctx, n))
	if err != nil {
		return nil, err
	}
	r := policy.Request{Tool: tool, Account: n.ID + ":" + login, ChatID: p.MXID.String(), Text: policyText, LastInbound: inbound, IsReaction: isReaction}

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
	evtID, sendErr := n.MC.SendAsUser(ctx, p.MXID, evtType, content, sendTimeout)
	if sendErr != nil {
		_ = t.gate.Record(ctx, r, d, "failed", evtID.String(), sendErr.Error())
		return errResult("%v", sendErr)
	}
	_ = t.gate.Record(ctx, r, d, "sent", evtID.String(), "")
	return jsonResult(map[string]any{"status": "sent", "network": n.ID, "message_id": evtID.String()})
}

func (t *Tools) messagesSend(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	n, p, err := t.portal(ctx, req.GetString("chat_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	text := req.GetString("text", "")
	return t.send(ctx, n, p, "messages_send", event.EventMessage, &event.MessageEventContent{MsgType: event.MsgText, Body: text}, text, false)
}

func (t *Tools) targetPortal(ctx context.Context, messageID string) (*Net, *bridgev2.Portal, *event.Event, error) {
	n, evt, err := t.target(ctx, messageID)
	if err != nil {
		return nil, nil, nil, err
	}
	p, err := n.Bridge.GetPortalByMXID(ctx, evt.RoomID)
	if err != nil {
		return nil, nil, nil, err
	} else if p == nil {
		return nil, nil, nil, fmt.Errorf("the chat for this message no longer exists")
	}
	return n, p, evt, nil
}

func (t *Tools) messagesReply(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	n, p, orig, err := t.targetPortal(ctx, req.GetString("message_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	text := req.GetString("text", "")
	content := &event.MessageEventContent{MsgType: event.MsgText, Body: text}
	content.RelatesTo = (&event.RelatesTo{}).SetReplyTo(orig.ID)
	return t.send(ctx, n, p, "messages_reply", event.EventMessage, content, text, false)
}

func (t *Tools) messagesReact(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	n, p, orig, err := t.targetPortal(ctx, req.GetString("message_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	emoji := req.GetString("emoji", "")
	content := &event.ReactionEventContent{RelatesTo: event.RelatesTo{Type: event.RelAnnotation, EventID: orig.ID, Key: emoji}}
	return t.send(ctx, n, p, "messages_react", event.EventReaction, content, emoji, true)
}

// ---------- media ----------

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (t *Tools) mediaDownload(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	n, evt, err := t.target(ctx, req.GetString("message_id", ""))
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
	path, fileName, mimeType, err := n.MC.Store.GetMedia(ctx, parsed.FileID)
	if err != nil {
		return errResult("media not stored locally: %v", err)
	}
	data, err := n.MC.Store.ReadMediaFile(path)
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
	kind := strings.TrimPrefix(string(m.MsgType), "m.")
	if t.remote {
		// The caller can't read files on this server: return the bytes.
		info := fmt.Sprintf(`{"file_name": %q, "mime_type": %q, "size": %d, "kind": %q}`, fileName, mimeType, len(data), kind)
		b64 := base64.StdEncoding.EncodeToString(data)
		if strings.HasPrefix(mimeType, "image/") {
			return mcp.NewToolResultImage(info, b64, mimeType), nil
		}
		return mcp.NewToolResultResource(info, mcp.BlobResourceContents{
			URI: "message-mcp://media/" + parsed.FileID + "/" + url.PathEscape(fileName), MIMEType: mimeType, Blob: b64,
		}), nil
	}
	if err = os.MkdirAll(t.exportDir, 0o700); err != nil {
		return nil, err
	}
	prefix := parsed.FileID
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	out := filepath.Join(t.exportDir, prefix+"-"+unsafeName.ReplaceAllString(filepath.Base(fileName), "_"))
	if err = os.WriteFile(out, data, 0o600); err != nil {
		return nil, err
	}
	return jsonResult(map[string]any{"path": out, "mime_type": mimeType, "size": len(data), "kind": kind})
}

func (t *Tools) mediaSend(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	n, p, err := t.portal(ctx, req.GetString("chat_id", ""))
	if err != nil {
		return errResult("%v", err)
	}
	path, caption := req.GetString("file_path", ""), req.GetString("caption", "")
	var data []byte
	if b64 := req.GetString("file_base64", ""); b64 != "" {
		if base64.StdEncoding.DecodedLen(len(b64)) > maxMediaSize {
			return errResult("file is larger than the %d MB limit", maxMediaSize>>20)
		}
		if data, err = base64.StdEncoding.DecodeString(b64); err != nil {
			return errResult("file_base64 is not valid base64: %v", err)
		}
		path = req.GetString("file_name", "")
		if path == "" {
			return errResult("file_name is required with file_base64")
		}
		path = filepath.Base(path)
	} else if t.remote {
		return errResult("this server is remote and can't read your files: send the file as file_base64 with file_name")
	} else {
		if path == "" {
			return errResult("pass file_path, or file_base64 with file_name")
		}
		st, err := os.Stat(path)
		if err != nil {
			return errResult("cannot read file: %v", err)
		} else if st.IsDir() {
			return errResult("file_path is a directory")
		} else if st.Size() > maxMediaSize {
			return errResult("file is %d MB; the limit is %d MB", st.Size()>>20, maxMediaSize>>20)
		}
		if data, err = os.ReadFile(path); err != nil {
			return errResult("cannot read file: %v", err)
		}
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
	uri, _, err := n.MC.BotIntent().UploadMedia(ctx, p.MXID, data, name, mimeType)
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
	return t.send(ctx, n, p, "media_send", event.EventMessage, content, "file "+hex.EncodeToString(sum[:])+" "+caption, false)
}

// ---------- safety ----------

func (t *Tools) policyStatus(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var out []policy.Status
	for _, n := range t.nets {
		user, err := n.user(ctx)
		if err != nil {
			return nil, err
		}
		for _, ul := range user.GetUserLogins() {
			st, err := t.gate.Status(ctx, n.ID+":"+string(ul.ID))
			if err != nil {
				return nil, err
			}
			out = append(out, st)
		}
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
