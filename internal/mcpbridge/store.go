// Package mcpbridge implements bridgev2's MatrixConnector without Matrix.
//
// mautrix bridges talk to "Matrix" only through the MatrixConnector and
// MatrixAPI interfaces. This package satisfies them with a local SQLite
// store, so a network connector (WhatsApp, Telegram, ...) can run in-process
// and be driven by MCP tools instead of a homeserver.
package mcpbridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const schema = `
CREATE TABLE IF NOT EXISTS mcp_event (
	event_id  TEXT PRIMARY KEY,
	room_id   TEXT NOT NULL,
	sender    TEXT NOT NULL,
	ts        INTEGER NOT NULL,
	type      TEXT NOT NULL,
	content   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS mcp_event_room_ts ON mcp_event (room_id, ts);
CREATE TABLE IF NOT EXISTS mcp_state (
	room_id   TEXT NOT NULL,
	type      TEXT NOT NULL,
	state_key TEXT NOT NULL,
	content   TEXT NOT NULL,
	PRIMARY KEY (room_id, type, state_key)
);
CREATE TABLE IF NOT EXISTS mcp_media (
	media_id  TEXT PRIMARY KEY,
	path      TEXT NOT NULL,
	file_name TEXT NOT NULL,
	mime_type TEXT NOT NULL
);
`

// Store keeps everything the bridge would normally have sent to a homeserver.
type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) Init(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, schema)
	return err
}

func (s *Store) PutEvent(ctx context.Context, evt *event.Event) error {
	content, err := json.Marshal(&evt.Content)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO mcp_event (event_id, room_id, sender, ts, type, content) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (event_id) DO UPDATE SET content=excluded.content`,
		evt.ID, evt.RoomID, evt.Sender, evt.Timestamp, evt.Type.Type, string(content))
	return err
}

func scanEvent(row interface{ Scan(...any) error }) (*event.Event, error) {
	var evt event.Event
	var evtType, content string
	if err := row.Scan(&evt.ID, &evt.RoomID, &evt.Sender, &evt.Timestamp, &evtType, &content); err != nil {
		return nil, err
	}
	evt.Type = event.Type{Type: evtType, Class: event.MessageEventType}
	evt.Content.VeryRaw = json.RawMessage(content)
	_ = evt.Content.ParseRaw(evt.Type)
	return &evt, nil
}

const eventCols = `event_id, room_id, sender, ts, type, content`

func (s *Store) GetEvent(ctx context.Context, eventID id.EventID) (*event.Event, error) {
	evt, err := scanEvent(s.db.QueryRowContext(ctx, `SELECT `+eventCols+` FROM mcp_event WHERE event_id=?`, eventID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return evt, err
}

// RecentEvents returns up to limit events of the given types in a room, newest
// first, optionally only those older than before.
func (s *Store) RecentEvents(ctx context.Context, roomID id.RoomID, types []string, limit int, before time.Time) ([]*event.Event, error) {
	q := `SELECT ` + eventCols + ` FROM mcp_event WHERE room_id=?`
	args := []any{roomID}
	if !before.IsZero() {
		q += ` AND ts < ?`
		args = append(args, before.UnixMilli())
	}
	if len(types) > 0 {
		q += ` AND type IN (?` + repeat(",?", len(types)-1) + `)`
		for _, t := range types {
			args = append(args, t)
		}
	}
	q += ` ORDER BY ts DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*event.Event
	for rows.Next() {
		evt, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, evt)
	}
	return out, rows.Err()
}

// LastActivity returns the timestamp of the newest message per room.
func (s *Store) LastActivity(ctx context.Context) (map[id.RoomID]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT room_id, MAX(ts) FROM mcp_event WHERE type='m.room.message' GROUP BY room_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[id.RoomID]int64{}
	for rows.Next() {
		var r id.RoomID
		var ts int64
		if err := rows.Scan(&r, &ts); err != nil {
			return nil, err
		}
		out[r] = ts
	}
	return out, rows.Err()
}

func (s *Store) PutState(ctx context.Context, roomID id.RoomID, evtType event.Type, stateKey string, content *event.Content) error {
	raw, err := json.Marshal(content)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO mcp_state (room_id, type, state_key, content) VALUES (?, ?, ?, ?)
		 ON CONFLICT (room_id, type, state_key) DO UPDATE SET content=excluded.content`,
		roomID, evtType.Type, stateKey, string(raw))
	return err
}

func (s *Store) GetState(ctx context.Context, roomID id.RoomID, evtType event.Type, stateKey string) (*event.Content, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT content FROM mcp_state WHERE room_id=? AND type=? AND state_key=?`,
		roomID, evtType.Type, stateKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	c := &event.Content{VeryRaw: json.RawMessage(raw)}
	_ = c.ParseRaw(evtType)
	return c, nil
}

func (s *Store) Members(ctx context.Context, roomID id.RoomID) (map[id.UserID]*event.MemberEventContent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT state_key, content FROM mcp_state WHERE room_id=? AND type=?`, roomID, event.StateMember.Type)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[id.UserID]*event.MemberEventContent{}
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		var m event.MemberEventContent
		if json.Unmarshal([]byte(raw), &m) == nil {
			out[id.UserID(key)] = &m
		}
	}
	return out, rows.Err()
}

func (s *Store) PutMedia(ctx context.Context, mediaID, path, fileName, mimeType string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO mcp_media (media_id, path, file_name, mime_type) VALUES (?, ?, ?, ?)
		 ON CONFLICT (media_id) DO UPDATE SET path=excluded.path`, mediaID, path, fileName, mimeType)
	return err
}

func (s *Store) GetMedia(ctx context.Context, mediaID string) (path, fileName, mimeType string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT path, file_name, mime_type FROM mcp_media WHERE media_id=?`, mediaID).
		Scan(&path, &fileName, &mimeType)
	return
}

func repeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}
