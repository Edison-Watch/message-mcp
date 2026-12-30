// Package policy is the send gate: every outgoing message, reply, reaction
// or file passes Check before it reaches a network, and every attempt is
// written to an append-only audit log.
package policy

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Config struct {
	SendingEnabled   bool          // kill switch; MESSAGE_MCP_SENDING=off turns it off
	ReplyFirstWindow time.Duration // must have an inbound message this recent; 0 disables
	HourCap, DayCap  int           // sends per account
	NewAccountPeriod time.Duration // after linking, the stricter caps apply this long
	NewHourCap       int
	NewDayCap        int
	BroadcastChats   int           // same text to more than this many chats ...
	BroadcastWindow  time.Duration // ... within this window is blocked
}

func DefaultConfig() Config {
	return Config{
		SendingEnabled:   os.Getenv("MESSAGE_MCP_SENDING") != "off",
		ReplyFirstWindow: 14 * 24 * time.Hour,
		HourCap:          30,
		DayCap:           200,
		NewAccountPeriod: 14 * 24 * time.Hour,
		NewHourCap:       10,
		NewDayCap:        50,
		BroadcastChats:   3,
		BroadcastWindow:  10 * time.Minute,
	}
}

// Rule names, returned to the agent and stored in the audit log.
const (
	RuleKillSwitch = "kill_switch"
	RuleReplyFirst = "reply_first"
	RuleHourCap    = "rate_cap_hour"
	RuleDayCap     = "rate_cap_day"
	RuleBroadcast  = "no_broadcast"
)

// What a send carries. Stored in the audit log; reactions skip the broadcast rule.
const (
	KindText  = "text"
	KindReply = "reply"
	KindMedia = "media"
	KindReact = "react"
)

type Request struct {
	Tool        string // the MCP tool called, e.g. whatsapp_send
	Network     string // network ID
	Kind        string // KindText, KindReply, KindMedia or KindReact
	Account     string // network ID and login ID, "whatsapp:123"
	ChatID      string
	Text        string    // message text, caption, emoji, or "file:<sha256>"
	LastInbound time.Time // newest message from someone else in this chat; zero if none
}

type Decision struct {
	Allowed bool   `json:"allowed"`
	Rule    string `json:"rule,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

type Gate struct {
	db  *sql.DB
	cfg Config
	Now func() time.Time
	mu  sync.Mutex
}

const schema = `
CREATE TABLE IF NOT EXISTS mcp_audit (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	ts         INTEGER NOT NULL,
	tool       TEXT NOT NULL,
	account    TEXT NOT NULL,
	chat_id    TEXT NOT NULL,
	text_hash  TEXT NOT NULL,
	outcome    TEXT NOT NULL, -- blocked | sent | failed
	rule       TEXT NOT NULL,
	reason     TEXT NOT NULL,
	message_id TEXT NOT NULL,
	network    TEXT NOT NULL DEFAULT '',
	kind       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS mcp_audit_account_ts ON mcp_audit (account, ts);
CREATE TABLE IF NOT EXISTS mcp_account (
	account   TEXT PRIMARY KEY,
	linked_at INTEGER NOT NULL
);
`

func New(ctx context.Context, db *sql.DB, cfg Config) (*Gate, error) {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, err
	}
	if err := migrateAudit(ctx, db); err != nil {
		return nil, fmt.Errorf("audit log migration: %w", err)
	}
	return &Gate{db: db, cfg: cfg, Now: time.Now}, nil
}

// migrateAudit adds the network and kind columns to audit logs written before
// tools were named per network, and fills them in from the account and the old
// tool name. It fills rows on every start, in case an older binary wrote some.
func migrateAudit(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, col := range []string{"network", "kind"} {
		var n int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('mcp_audit') WHERE name=?`, col).Scan(&n); err != nil {
			return err
		} else if n == 0 {
			if _, err = tx.ExecContext(ctx, `ALTER TABLE mcp_audit ADD COLUMN `+col+` TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE mcp_audit SET
		network = substr(account, 1, max(instr(account, ':') - 1, 0)),
		kind = CASE tool WHEN 'messages_reply' THEN 'reply' WHEN 'messages_react' THEN 'react' WHEN 'media_send' THEN 'media' ELSE 'text' END
		WHERE kind = ''`); err != nil {
		return err
	}
	return tx.Commit()
}

func (g *Gate) Config() Config { return g.cfg }

// Lock serializes check, send and record so concurrent sends can't race
// past a cap. Callers hold it for the whole send.
func (g *Gate) Lock()   { g.mu.Lock() }
func (g *Gate) Unlock() { g.mu.Unlock() }

// LinkedAt returns when an account was first seen, recording now if new.
func (g *Gate) LinkedAt(ctx context.Context, account string) (time.Time, error) {
	now := g.Now().UnixMilli()
	if _, err := g.db.ExecContext(ctx,
		`INSERT INTO mcp_account (account, linked_at) VALUES (?, ?) ON CONFLICT (account) DO NOTHING`, account, now); err != nil {
		return time.Time{}, err
	}
	var ms int64
	err := g.db.QueryRowContext(ctx, `SELECT linked_at FROM mcp_account WHERE account=?`, account).Scan(&ms)
	return time.UnixMilli(ms), err
}

// NormalizeHash makes near-identical texts collide: case, whitespace,
// punctuation and digits are ignored.
func NormalizeHash(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || (r > unicode.MaxASCII && !unicode.IsSpace(r) && !unicode.IsPunct(r)) {
			b.WriteRune(r)
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

func (g *Gate) countSent(ctx context.Context, account string, since time.Time) (int, error) {
	var n int
	err := g.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM mcp_audit WHERE account=? AND outcome='sent' AND ts>=?`, account, since.UnixMilli()).Scan(&n)
	return n, err
}

// Caps returns the hour and day caps that currently apply to an account.
func (g *Gate) Caps(ctx context.Context, account string) (hour, day int, isNew bool, err error) {
	linked, err := g.LinkedAt(ctx, account)
	if err != nil {
		return 0, 0, false, err
	}
	if g.Now().Sub(linked) < g.cfg.NewAccountPeriod {
		return g.cfg.NewHourCap, g.cfg.NewDayCap, true, nil
	}
	return g.cfg.HourCap, g.cfg.DayCap, false, nil
}

// Check evaluates the rules in order and returns the first violation.
func (g *Gate) Check(ctx context.Context, r Request) (Decision, error) {
	now := g.Now()
	if !g.cfg.SendingEnabled {
		return Decision{Rule: RuleKillSwitch, Reason: "sending is disabled (MESSAGE_MCP_SENDING=off)"}, nil
	}
	if g.cfg.ReplyFirstWindow > 0 && (r.LastInbound.IsZero() || now.Sub(r.LastInbound) > g.cfg.ReplyFirstWindow) {
		return Decision{Rule: RuleReplyFirst, Reason: fmt.Sprintf(
			"reply-first: this chat has no message from the other side in the last %d days; the agent can't start conversations",
			int(g.cfg.ReplyFirstWindow.Hours()/24))}, nil
	}
	hourCap, dayCap, isNew, err := g.Caps(ctx, r.Account)
	if err != nil {
		return Decision{}, err
	}
	suffix := ""
	if isNew {
		suffix = " (stricter limits for the first 14 days after linking)"
	}
	if n, err := g.countSent(ctx, r.Account, now.Add(-time.Hour)); err != nil {
		return Decision{}, err
	} else if n >= hourCap {
		return Decision{Rule: RuleHourCap, Reason: fmt.Sprintf("rate cap: %d sends in the last hour, limit %d%s", n, hourCap, suffix)}, nil
	}
	if n, err := g.countSent(ctx, r.Account, now.Add(-24*time.Hour)); err != nil {
		return Decision{}, err
	} else if n >= dayCap {
		return Decision{Rule: RuleDayCap, Reason: fmt.Sprintf("rate cap: %d sends in the last 24 hours, limit %d%s", n, dayCap, suffix)}, nil
	}
	if r.Kind != KindReact && g.cfg.BroadcastChats > 0 {
		var chats int
		err := g.db.QueryRowContext(ctx,
			`SELECT COUNT(DISTINCT chat_id) FROM mcp_audit WHERE account=? AND outcome='sent' AND text_hash=? AND chat_id<>? AND ts>=? AND kind<>'react'`,
			r.Account, NormalizeHash(r.Text), r.ChatID, now.Add(-g.cfg.BroadcastWindow).UnixMilli()).Scan(&chats)
		if err != nil {
			return Decision{}, err
		}
		if chats >= g.cfg.BroadcastChats {
			return Decision{Rule: RuleBroadcast, Reason: fmt.Sprintf(
				"no broadcast: the same text already went to %d other chats in the last %d minutes",
				chats, int(g.cfg.BroadcastWindow.Minutes()))}, nil
		}
	}
	return Decision{Allowed: true}, nil
}

// Record appends an attempt to the audit log.
func (g *Gate) Record(ctx context.Context, r Request, d Decision, outcome, messageID, failure string) error {
	reason := d.Reason
	if failure != "" {
		reason = failure
	}
	_, err := g.db.ExecContext(ctx,
		`INSERT INTO mcp_audit (ts, tool, account, chat_id, text_hash, outcome, rule, reason, message_id, network, kind) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		g.Now().UnixMilli(), r.Tool, r.Account, r.ChatID, NormalizeHash(r.Text), outcome, d.Rule, reason, messageID, r.Network, r.Kind)
	return err
}

type AuditEntry struct {
	At        string `json:"at"`
	Network   string `json:"network"`
	Tool      string `json:"tool"`
	Kind      string `json:"kind"`
	ChatID    string `json:"chat_id"`
	Outcome   string `json:"outcome"`
	Rule      string `json:"rule,omitempty"`
	Reason    string `json:"reason,omitempty"`
	MessageID string `json:"message_id,omitempty"`
}

func (g *Gate) Audit(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, err := g.db.QueryContext(ctx,
		`SELECT ts, network, tool, kind, chat_id, outcome, rule, reason, message_id FROM mcp_audit ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var ts int64
		if err := rows.Scan(&ts, &e.Network, &e.Tool, &e.Kind, &e.ChatID, &e.Outcome, &e.Rule, &e.Reason, &e.MessageID); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(ts).Format(time.RFC3339)
		out = append(out, e)
	}
	return out, rows.Err()
}

type Status struct {
	SendingEnabled bool   `json:"sending_enabled"`
	Account        string `json:"account"`
	NewAccount     bool   `json:"new_account_limits"`
	SentLastHour   int    `json:"sent_last_hour"`
	HourCap        int    `json:"hour_cap"`
	SentLastDay    int    `json:"sent_last_24h"`
	DayCap         int    `json:"day_cap"`
	ReplyFirstDays int    `json:"reply_first_window_days"`
	BroadcastRule  string `json:"broadcast_rule"`
}

func (g *Gate) Status(ctx context.Context, account string) (Status, error) {
	hourCap, dayCap, isNew, err := g.Caps(ctx, account)
	if err != nil {
		return Status{}, err
	}
	now := g.Now()
	h, err := g.countSent(ctx, account, now.Add(-time.Hour))
	if err != nil {
		return Status{}, err
	}
	d, err := g.countSent(ctx, account, now.Add(-24*time.Hour))
	if err != nil {
		return Status{}, err
	}
	return Status{
		SendingEnabled: g.cfg.SendingEnabled, Account: account, NewAccount: isNew,
		SentLastHour: h, HourCap: hourCap, SentLastDay: d, DayCap: dayCap,
		ReplyFirstDays: int(g.cfg.ReplyFirstWindow.Hours() / 24),
		BroadcastRule: fmt.Sprintf("same text to at most %d chats per %d minutes",
			g.cfg.BroadcastChats, int(g.cfg.BroadcastWindow.Minutes())),
	}, nil
}
