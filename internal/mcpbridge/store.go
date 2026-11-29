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
	"os"
	"strings"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/Edison-Watch/message-mcp/internal/secure"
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
CREATE INDEX IF NOT EXISTS mcp_event_ts ON mcp_event (ts);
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
// Message content and media files are encrypted at rest with Box.
type Store struct {
	db  *sql.DB
	box *secure.Box
}

func NewStore(db *sql.DB, box *secure.Box) *Store { return &Store{db: db, box: box} }

func (s *Store) Init(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return err
	}
	// Added in M1; ignore the error when the column already exists.
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE mcp_media ADD COLUMN created INTEGER NOT NULL DEFAULT 0`)
	return s.encryptLegacyRows(ctx)
}

// encryptLegacyRows seals message content written before encryption existed.
func (s *Store) encryptLegacyRows(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT event_id, content FROM mcp_event WHERE content NOT LIKE 'enc:v1:%'`)
	if err != nil {
		return err
	}
	plain := map[string]string{}
	for rows.Next() {
		var eid, content string
		if rows.Scan(&eid, &content) == nil {
			plain[eid] = content
		}
	}
	rows.Close()
	for eid, content := range plain {
		if _, err := s.db.ExecContext(ctx, `UPDATE mcp_event SET content=? WHERE event_id=?`, s.box.SealString(content), eid); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) PutEvent(ctx context.Context, evt *event.Event) error {
	content, err := json.Marshal(&evt.Content)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO mcp_event (event_id, room_id, sender, ts, type, content) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (event_id) DO UPDATE SET content=excluded.content`,
		evt.ID, evt.RoomID, evt.Sender, evt.Timestamp, evt.Type.Type, s.box.SealString(string(content)))
	return err
}

// DeleteEvent removes an event, e.g. a send the network rejected.
func (s *Store) DeleteEvent(ctx context.Context, eventID id.EventID) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM mcp_event WHERE event_id=?`, eventID)
	return err
}

func (s *Store) scanEvent(row interface{ Scan(...any) error }) (*event.Event, error) {
	var evt event.Event
	var evtType, content string
	if err := row.Scan(&evt.ID, &evt.RoomID, &evt.Sender, &evt.Timestamp, &evtType, &content); err != nil {
		return nil, err
	}
	plain, err := s.box.OpenString(content)
	if err != nil {
		return nil, err
	}
	evt.Type = event.Type{Type: evtType, Class: event.MessageEventType}
	evt.Content.VeryRaw = json.RawMessage(plain)
	_ = evt.Content.ParseRaw(evt.Type)
	return &evt, nil
}

const eventCols = `event_id, room_id, sender, ts, type, content`

func (s *Store) GetEvent(ctx context.Context, eventID id.EventID) (*event.Event, error) {
	evt, err := s.scanEvent(s.db.QueryRowContext(ctx, `SELECT `+eventCols+` FROM mcp_event WHERE event_id=?`, eventID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return evt, err
}

func (s *Store) queryEvents(ctx context.Context, q string, args ...any) ([]*event.Event, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*event.Event
	for rows.Next() {
		evt, err := s.scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, evt)
	}
	return out, rows.Err()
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
		q += ` AND type IN (?` + strings.Repeat(",?", len(types)-1) + `)`
		for _, t := range types {
			args = append(args, t)
		}
	}
	q += ` ORDER BY ts DESC LIMIT ?`
	return s.queryEvents(ctx, q, append(args, limit)...)
}

// SearchMessages scans stored messages (newest first) for text containing
// query. Content is encrypted, so matching happens after decryption; the
// retention window keeps the scan small.
func (s *Store) SearchMessages(ctx context.Context, query string, roomID id.RoomID, limit int) ([]*event.Event, error) {
	q := `SELECT ` + eventCols + ` FROM mcp_event WHERE type=?`
	args := []any{event.EventMessage.Type}
	if roomID != "" {
		q += ` AND room_id=?`
		args = append(args, roomID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY ts DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	needle := strings.ToLower(query)
	var out []*event.Event
	for rows.Next() && len(out) < limit {
		evt, err := s.scanEvent(rows)
		if err != nil {
			return nil, err
		}
		if m, ok := evt.Content.Parsed.(*event.MessageEventContent); ok && strings.Contains(strings.ToLower(m.Body), needle) {
			out = append(out, evt)
		}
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

// LastInbound returns the newest message time in a room from anyone for whom
// isOwn returns false (i.e. not the user or their own account's ghost).
func (s *Store) LastInbound(ctx context.Context, roomID id.RoomID, isOwn func(id.UserID) bool) (time.Time, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT sender, MAX(ts) FROM mcp_event WHERE room_id=? AND type='m.room.message' GROUP BY sender`, roomID)
	if err != nil {
		return time.Time{}, err
	}
	defer rows.Close()
	var newest int64
	for rows.Next() {
		var sender id.UserID
		var ts int64
		if err := rows.Scan(&sender, &ts); err != nil {
			return time.Time{}, err
		}
		if !isOwn(sender) && ts > newest {
			newest = ts
		}
	}
	if newest == 0 {
		return time.Time{}, rows.Err()
	}
	return time.UnixMilli(newest), rows.Err()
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
		`INSERT INTO mcp_media (media_id, path, file_name, mime_type, created) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT (media_id) DO UPDATE SET path=excluded.path`, mediaID, path, fileName, mimeType, time.Now().UnixMilli())
	return err
}

func (s *Store) GetMedia(ctx context.Context, mediaID string) (path, fileName, mimeType string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT path, file_name, mime_type FROM mcp_media WHERE media_id=?`, mediaID).
		Scan(&path, &fileName, &mimeType)
	return
}

// WriteMediaFile stores media encrypted.
func (s *Store) WriteMediaFile(path string, plain []byte) error {
	return os.WriteFile(path, s.box.Seal(plain), 0o600)
}

// ReadMediaFile returns decrypted media.
func (s *Store) ReadMediaFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return s.box.OpenBytes(raw)
}

// Prune deletes messages and media older than cutoff. Returns counts.
func (s *Store) Prune(ctx context.Context, cutoff time.Time) (events, media int64, err error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM mcp_event WHERE ts < ?`, cutoff.UnixMilli())
	if err != nil {
		return 0, 0, err
	}
	events, _ = res.RowsAffected()
	rows, err := s.db.QueryContext(ctx, `SELECT media_id, path FROM mcp_media WHERE created < ?`, cutoff.UnixMilli())
	if err != nil {
		return events, 0, err
	}
	var ids []string
	for rows.Next() {
		var mid, path string
		if rows.Scan(&mid, &path) == nil {
			_ = os.Remove(path)
			ids = append(ids, mid)
		}
	}
	rows.Close()
	for _, mid := range ids {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM mcp_media WHERE media_id=?`, mid); err == nil {
			media++
		}
	}
	return events, media, nil
}
