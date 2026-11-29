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
	return Request{Tool: "messages_send", Account: "acct", ChatID: chat, Text: text, LastInbound: inbound}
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
	r.IsReaction = true
	if d := send(t, g, r); !d.Allowed {
		t.Fatalf("reaction: want allowed, got %+v", d)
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
	if log[0].Outcome != "blocked" || log[0].Rule != RuleReplyFirst || log[1].Outcome != "sent" {
		t.Fatalf("unexpected audit order/content: %+v", log)
	}
	st, err := g.Status(context.Background(), "acct")
	if err != nil || st.SentLastHour != 1 || st.HourCap != cfg.NewHourCap || !st.NewAccount {
		t.Fatalf("status: %v %+v", err, st)
	}
}
