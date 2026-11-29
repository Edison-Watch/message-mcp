package mcpbridge

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/Edison-Watch/message-mcp/internal/secure"
)

func newStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	box, _ := secure.New(bytes.Repeat([]byte{1}, 32), "test")
	s := NewStore(db, box)
	if err := s.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, db
}

func msg(eid, room, sender, body string, ts time.Time) *event.Event {
	return &event.Event{
		ID: id.EventID(eid), RoomID: id.RoomID(room), Sender: id.UserID(sender), Type: event.EventMessage,
		Timestamp: ts.UnixMilli(), Content: event.Content{Parsed: &event.MessageEventContent{MsgType: event.MsgText, Body: body}},
	}
}

func TestStoreEncryptsSearchesAndPrunes(t *testing.T) {
	ctx := context.Background()
	s, db := newStore(t)
	now := time.Now()
	me := "@me:mcp.local"
	for _, e := range []*event.Event{
		msg("$1", "!a", "@ghost_friend:mcp.local", "hey whatsup", now.Add(-2*time.Hour)),
		msg("$2", "!a", me, "all good", now.Add(-time.Hour)),
		msg("$3", "!b", "@ghost_other:mcp.local", "old news", now.Add(-40*24*time.Hour)),
	} {
		if err := s.PutEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}

	// Rows written before encryption get sealed on the next Init.
	_, _ = db.Exec(`INSERT INTO mcp_event VALUES ('$0','!c','@x:mcp.local',?,'m.room.message','{"body":"legacy"}')`, now.UnixMilli())
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if e, err := s.GetEvent(ctx, "$0"); err != nil || e.Content.AsMessage().Body != "legacy" {
		t.Fatalf("legacy row after migration: %v %v", e, err)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM mcp_event WHERE content NOT LIKE 'enc:v1:%'`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows still plaintext", n)
	}

	// Content is not readable in the database file.
	var raw string
	_ = db.QueryRow(`SELECT content FROM mcp_event WHERE event_id='$1'`).Scan(&raw)
	if !strings.HasPrefix(raw, "enc:v1:") || strings.Contains(raw, "whatsup") {
		t.Fatalf("content stored in plaintext: %s", raw)
	}

	// Search decrypts.
	hits, err := s.SearchMessages(ctx, "WHATSUP", "", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != "$1" {
		t.Fatalf("search: %v %v", err, hits)
	}

	// Reply-first looks at the newest message not from me.
	in, err := s.LastInbound(ctx, "!a", func(u id.UserID) bool { return u == id.UserID(me) })
	if err != nil || in.UnixMilli() != now.Add(-2*time.Hour).UnixMilli() {
		t.Fatalf("last inbound: %v %v", in, err)
	}

	// Media is encrypted on disk and pruned with the window.
	dir := t.TempDir()
	path := filepath.Join(dir, "m1")
	if err := s.WriteMediaFile(path, []byte("JPEGDATA")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); bytes.Contains(b, []byte("JPEGDATA")) {
		t.Fatal("media stored in plaintext")
	}
	if b, err := s.ReadMediaFile(path); err != nil || string(b) != "JPEGDATA" {
		t.Fatalf("media round trip: %q %v", b, err)
	}
	_ = s.PutMedia(ctx, "m1", path, "a.jpg", "image/jpeg")
	_, _ = db.Exec(`UPDATE mcp_media SET created=? WHERE media_id='m1'`, now.Add(-31*24*time.Hour).UnixMilli())

	ev, md, err := s.Prune(ctx, now.Add(-30*24*time.Hour))
	if err != nil || ev != 1 || md != 1 {
		t.Fatalf("prune: events=%d media=%d err=%v", ev, md, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("pruned media file still on disk")
	}
}
