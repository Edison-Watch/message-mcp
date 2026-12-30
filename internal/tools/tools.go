// Package tools exposes one or more bridgev2 bridges as a single set of MCP tools.
package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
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

	// server gets the per-network tools and is told when the list changes.
	server   *server.MCPServer
	toolNet  map[string]*Net // per-network tool name to its network
	linkedMu sync.Mutex
	linked   []string // networks with an account, as last announced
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

func (n *Net) user(ctx context.Context) (*bridgev2.User, error) {
	return n.Bridge.GetUserByMXID(ctx, n.MC.UserMXID)
}

// ---------- registration ----------

func (t *Tools) Register(s *server.MCPServer) {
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
	s.AddTool(mcp.NewTool("login_start",
		mcp.WithDescription("Start linking an account. Returns the first login step. Once linked, that network's tools (<network>_chats, _read, _send, _react) appear. Networks:\n"+strings.Join(netLines, "\n")),
		mcp.WithString("network", mcp.Required(), mcp.Enum(t.netIDs()...), mcp.Description("Network ID")),
		mcp.WithString("flow", mcp.Description("Login flow ID. Leave empty for the network's default flow, shown in networks_list.")),
	), t.loginStart)
	s.AddTool(mcp.NewTool("login_submit",
		mcp.WithDescription("Submit fields for a user-input login step. Enter cookies, passwords, verification codes and tokens only in the local login form."),
		mcp.WithObject("values", mcp.Required(), mcp.Description("Field id to value")),
	), t.loginSubmit)
	s.AddTool(mcp.NewTool("login_status", mcp.WithDescription("Get the current login step, e.g. whether the user has scanned the QR or entered the code.")), t.loginStatus)
	s.AddTool(mcp.NewTool("logout",
		mcp.WithDescription("Unlink an account. This removes the linked device and its stored session. A network's tools disappear with its last account."),
		mcp.WithString("network", mcp.Required(), mcp.Enum(t.netIDs()...), mcp.Description("Network ID")),
		mcp.WithString("login_id", mcp.Required(), mcp.Description("login_id from accounts_list")),
	), t.accountLogout)

	// Safety
	s.AddTool(mcp.NewTool("policy_status", mcp.WithDescription("Current send limits per account, how much budget is left, and whether sending is enabled.")), t.policyStatus)
	s.AddTool(mcp.NewTool("audit_log", mcp.WithDescription("Recent send and react attempts on all networks, allowed and blocked, with the network and reason."),
		mcp.WithNumber("limit", mcp.Description("Max entries (default 20)"))), t.auditLog)

	t.registerPerNetwork(s)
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
		return mcp.NewToolResultText("No accounts linked. Use networks_list, then login_start."), nil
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
	t.login = &loginSession{told: n.isLinked(ctx), net: n, proc: proc, ctx: loginCtx, cancel: cancel, formHost: t.formHost, browser: t.browser, inboxURL: inboxURL,
		onComplete: func() { t.AccountsChanged(n.Bridge.BackgroundCtx) }}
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
	t.tellCaller(ctx, ls)
	return ls.result(t.exportDir)
}

func (t *Tools) loginSubmit(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	t.mu.Lock()
	ls := t.login
	t.mu.Unlock()
	if ls == nil {
		return errResult("no login in progress; call login_start first")
	}
	raw, _ := req.GetArguments()["values"].(map[string]any)
	values := map[string]string{}
	for k, v := range raw {
		values[k] = fmt.Sprint(v)
	}
	if err := ls.submit(values); err != nil {
		return errResult("login step failed: %v", err)
	}
	t.tellCaller(ctx, ls)
	return ls.result(t.exportDir)
}

func (t *Tools) loginStatus(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	t.mu.Lock()
	ls := t.login
	t.mu.Unlock()
	if ls == nil {
		return jsonResult(map[string]any{"status": "not_started"})
	}
	t.tellCaller(ctx, ls)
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
	t.AccountsChanged(ctx)
	if !n.isLinked(ctx) {
		t.notifyCaller(ctx)
	}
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

// chats lists a network's chats that pass filter, most recently active first.
func (n *Net) chats(ctx context.Context, filter func(*bridgev2.Portal) bool, limit int) ([]chatSummary, error) {
	var out []chatSummary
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
	sort.Slice(out, func(i, j int) bool { return out[i].ts > out[j].ts })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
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

// send runs the policy gate, then the send, then records the outcome. build
// makes the content once the gate allows it, so a blocked file is never stored.
func (t *Tools) send(ctx context.Context, n *Net, p *bridgev2.Portal, tool, kind string, evtType event.Type, build func() (any, error), policyText string) (*mcp.CallToolResult, error) {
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
	r := policy.Request{Tool: tool, Network: n.ID, Kind: kind, Account: n.ID + ":" + login, ChatID: p.MXID.String(), Text: policyText, LastInbound: inbound}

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
	content, err := build()
	if err != nil {
		_ = t.gate.Record(ctx, r, d, "failed", "", err.Error())
		return nil, err
	}
	evtID, sendErr := n.MC.SendAsUser(ctx, p.MXID, evtType, content, sendTimeout)
	if sendErr != nil {
		_ = t.gate.Record(ctx, r, d, "failed", evtID.String(), sendErr.Error())
		return errResult("%v", sendErr)
	}
	_ = t.gate.Record(ctx, r, d, "sent", evtID.String(), "")
	return jsonResult(map[string]any{"status": "sent", "network": n.ID, "message_id": evtID.String()})
}

// ---------- media ----------

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (t *Tools) mediaDownload(ctx context.Context, n *Net, evt *event.Event) (*mcp.CallToolResult, error) {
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
