package policy

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

func newGate(t *testing.T, cfg Config) (*Gate, *time.Time) {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	g, err := New(context.Background(), db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	g.Now = func() time.Time { return now }
	return g, &now
}

func send(t *testing.T, g *Gate, r Request) Decision {
	t.Helper()
	d, err := g.Check(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	outcome := "blocked"
	if d.Allowed {
		outcome = "sent"
	}
	if err := g.Record(context.Background(), r, d, outcome, "", ""); err != nil {
		t.Fatal(err)
	}
	return d
}

func req(chat, text string, inbound time.Time) Request {
	return Request{Tool: "whatsapp_send", Network: "whatsapp", Kind: KindText, Account: "acct", ChatID: chat, Text: text, LastInbound: inbound}
}

func TestKillSwitch(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SendingEnabled = false
	g, now := newGate(t, cfg)
	if d := send(t, g, req("c1", "hi", now.Add(-time.Minute))); d.Allowed || d.Rule != RuleKillSwitch {
		t.Fatalf("want kill switch, got %+v", d)
	}
}

func TestReplyFirst(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SendingEnabled = true
	g, now := newGate(t, cfg)
	if d := send(t, g, req("c1", "hi", time.Time{})); d.Rule != RuleReplyFirst {
		t.Fatalf("no inbound: want reply_first, got %+v", d)
	}
	if d := send(t, g, req("c1", "hi", now.Add(-15*24*time.Hour))); d.Rule != RuleReplyFirst {
		t.Fatalf("stale inbound: want reply_first, got %+v", d)
	}
	if d := send(t, g, req("c1", "hi", now.Add(-13*24*time.Hour))); !d.Allowed {
		t.Fatalf("recent inbound: want allowed, got %+v", d)
	}
}

func TestNewAccountHourCap(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SendingEnabled = true
	g, now := newGate(t, cfg)
	in := now.Add(-time.Minute)
	for i := 0; i < cfg.NewHourCap; i++ {
		if d := send(t, g, req(fmt.Sprintf("c%d", i%3), fmt.Sprintf("message %c", 'a'+i), in)); !d.Allowed {
			t.Fatalf("send %d blocked: %+v", i, d)
		}
	}
	if d := send(t, g, req("c1", "one more", in)); d.Rule != RuleHourCap {
		t.Fatalf("want hour cap after %d sends, got %+v", cfg.NewHourCap, d)
	}
	// An hour later the window has moved on.
	*now = now.Add(61 * time.Minute)
	if d := send(t, g, req("c1", "later", now.Add(-time.Minute))); !d.Allowed {
		t.Fatalf("after an hour: want allowed, got %+v", d)
	}
}

func TestMatureAccountUsesNormalCaps(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SendingEnabled = true
	g, now := newGate(t, cfg)
	if _, err := g.LinkedAt(context.Background(), "acct"); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(15 * 24 * time.Hour)
	h, d, isNew, err := g.Caps(context.Background(), "acct")
	if err != nil || isNew || h != cfg.HourCap || d != cfg.DayCap {
		t.Fatalf("want normal caps, got %d/%d new=%v err=%v", h, d, isNew, err)
	}
}

func TestNoBroadcast(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SendingEnabled = true
	g, now := newGate(t, cfg)
	in := now.Add(-time.Minute)
	for i := 1; i <= cfg.BroadcastChats; i++ {
		if d := send(t, g, req(fmt.Sprintf("c%d", i), "Big SALE today!!", in)); !d.Allowed {
			t.Fatalf("chat %d blocked: %+v", i, d)
		}
	}
	// Near-identical text (case, punctuation, digits) to a 4th chat is blocked.
	if d := send(t, g, req("c9", "big sale today 2", in)); d.Rule != RuleBroadcast {
		t.Fatalf("want no_broadcast, got %+v", d)
	}
	// Same text again in a chat that already got it is fine.
	if d := send(t, g, req("c1", "Big SALE today!!", in)); !d.Allowed {
		t.Fatalf("repeat in same chat: want allowed, got %+v", d)
	}
	// Reactions are exempt.
	r := req("c9", "👍", in)
	r.Tool, r.Kind = "whatsapp_react", KindReact
	if d := send(t, g, r); !d.Allowed {
		t.Fatalf("reaction: want allowed, got %+v", d)
	}
	// Past reactions don't count towards a text's broadcast either.
	for i := range cfg.BroadcastChats {
		r := req(fmt.Sprintf("r%d", i), "ok", in)
		r.Tool, r.Kind = "whatsapp_react", KindReact
		send(t, g, r)
	}
	if d := send(t, g, req("c9", "ok", in)); !d.Allowed {
		t.Fatalf("text after same-text reactions: want allowed, got %+v", d)
	}
	// After the window, the text can go out again.
	*now = now.Add(11 * time.Minute)
	if d := send(t, g, req("c9", "big sale today", now.Add(-time.Minute))); !d.Allowed {
		t.Fatalf("after window: want allowed, got %+v", d)
	}
}

func TestAuditAndStatus(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SendingEnabled = true
	g, now := newGate(t, cfg)
	send(t, g, req("c1", "hi", now.Add(-time.Minute)))
	send(t, g, req("c2", "cold message", time.Time{}))
	log, err := g.Audit(context.Background(), 10)
	if err != nil || len(log) != 2 {
		t.Fatalf("audit: %v %+v", err, log)
	}
	if log[0].Outcome != "blocked" || log[0].Rule != RuleReplyFirst || log[1].Outcome != "sent" ||
		log[0].Network != "whatsapp" || log[0].Kind != KindText || log[0].Tool != "whatsapp_send" {
		t.Fatalf("unexpected audit order/content: %+v", log)
	}
	st, err := g.Status(context.Background(), "acct")
	if err != nil || st.SentLastHour != 1 || st.HourCap != cfg.NewHourCap || !st.NewAccount {
		t.Fatalf("status: %v %+v", err, st)
	}
}

// Audit logs from before per-network tool names gain a network and a kind.
func TestAuditMigration(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE mcp_audit (id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER NOT NULL, tool TEXT NOT NULL,
		account TEXT NOT NULL, chat_id TEXT NOT NULL, text_hash TEXT NOT NULL, outcome TEXT NOT NULL, rule TEXT NOT NULL,
		reason TEXT NOT NULL, message_id TEXT NOT NULL);
		INSERT INTO mcp_audit (ts, tool, account, chat_id, text_hash, outcome, rule, reason, message_id) VALUES
		(1, 'messages_send', 'telegram:a:b', 'c', 'h', 'sent', '', '', ''), (2, 'messages_reply', 'whatsapp:1', 'c', 'h', 'sent', '', '', ''),
		(3, 'media_send', 'whatsapp:1', 'c', 'h', 'blocked', 'r', 'why', ''), (4, 'messages_react', 'line:1', 'c', 'h', 'sent', '', '', ''),
		(5, 'messages_send', 'noprefix', 'c', 'h', 'sent', '', '', '')`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second start changes nothing
		g, err := New(context.Background(), db, DefaultConfig())
		if err != nil {
			t.Fatal(err)
		}
		log, err := g.Audit(context.Background(), 10)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range log {
			got = append(got, e.Network+"/"+e.Kind)
		}
		if want := "[/text line/react whatsapp/media whatsapp/reply telegram/text]"; fmt.Sprint(got) != want {
			t.Fatalf("got %v, want %s", got, want)
		}
		if log[2].Reason != "why" || log[2].Tool != "media_send" {
			t.Fatalf("migration changed an old entry: %+v", log[2])
		}
	}
}
