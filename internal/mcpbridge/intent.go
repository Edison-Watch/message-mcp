package mcpbridge

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"go.mau.fi/util/random"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// Intent is a bridgev2.MatrixAPI for one user (a ghost or the bridge bot).
// Everything it "sends" lands in the local Store.
type Intent struct {
	c    *Connector
	mxid id.UserID
}

func (in *Intent) GetMXID() id.UserID  { return in.mxid }
func (in *Intent) IsDoublePuppet() bool { return false }

func (in *Intent) SendMessage(ctx context.Context, roomID id.RoomID, evtType event.Type, content *event.Content, extra *bridgev2.MatrixSendExtra) (*mautrix.RespSendEvent, error) {
	ts := time.Now()
	if extra != nil && !extra.Timestamp.IsZero() {
		ts = extra.Timestamp
	}
	evt := &event.Event{
		ID:        in.c.newEventID(),
		RoomID:    roomID,
		Sender:    in.mxid,
		Type:      evtType,
		Timestamp: ts.UnixMilli(),
		Content:   *content,
	}
	if err := in.c.Store.PutEvent(ctx, evt); err != nil {
		return nil, err
	}
	return &mautrix.RespSendEvent{EventID: evt.ID}, nil
}

func (in *Intent) SendState(ctx context.Context, roomID id.RoomID, evtType event.Type, stateKey string, content *event.Content, ts time.Time) (*mautrix.RespSendEvent, error) {
	if err := in.c.Store.PutState(ctx, roomID, evtType, stateKey, content); err != nil {
		return nil, err
	}
	return &mautrix.RespSendEvent{EventID: in.c.newEventID()}, nil
}

func (in *Intent) MarkRead(context.Context, id.RoomID, id.EventID, time.Time) error { return nil }
func (in *Intent) MarkUnread(context.Context, id.RoomID, bool) error                { return nil }
func (in *Intent) MarkTyping(context.Context, id.RoomID, bridgev2.TypingType, time.Duration) error {
	return nil
}

func (in *Intent) mediaPath(ctx context.Context, uri id.ContentURIString) (string, error) {
	parsed, err := uri.Parse()
	if err != nil {
		return "", err
	}
	path, _, _, err := in.c.Store.GetMedia(ctx, parsed.FileID)
	return path, err
}

func (in *Intent) DownloadMedia(ctx context.Context, uri id.ContentURIString, _ *event.EncryptedFileInfo) ([]byte, error) {
	path, err := in.mediaPath(ctx, uri)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

func (in *Intent) DownloadMediaToFile(ctx context.Context, uri id.ContentURIString, _ *event.EncryptedFileInfo, _ bool, callback func(*os.File) error) error {
	path, err := in.mediaPath(ctx, uri)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return callback(f)
}

func (in *Intent) newMedia() (mediaID, path string, err error) {
	if err = os.MkdirAll(in.c.MediaDir, 0o700); err != nil {
		return
	}
	mediaID = base64.RawURLEncoding.EncodeToString(random.Bytes(18))
	return mediaID, filepath.Join(in.c.MediaDir, mediaID), nil
}

func (in *Intent) mxc(mediaID string) id.ContentURIString {
	return id.ContentURIString("mxc://" + in.c.Server + "/" + mediaID)
}

func (in *Intent) UploadMedia(ctx context.Context, _ id.RoomID, data []byte, fileName, mimeType string) (id.ContentURIString, *event.EncryptedFileInfo, error) {
	mediaID, path, err := in.newMedia()
	if err != nil {
		return "", nil, err
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		return "", nil, err
	}
	return in.mxc(mediaID), nil, in.c.Store.PutMedia(ctx, mediaID, path, fileName, mimeType)
}

func (in *Intent) UploadMediaStream(ctx context.Context, _ id.RoomID, _ int64, _ bool, cb bridgev2.FileStreamCallback) (id.ContentURIString, *event.EncryptedFileInfo, error) {
	mediaID, path, err := in.newMedia()
	if err != nil {
		return "", nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", nil, err
	}
	res, err := cb(f)
	_ = f.Close()
	if err != nil {
		_ = os.Remove(path)
		return "", nil, err
	}
	if res.ReplacementFile != "" {
		if err = moveFile(res.ReplacementFile, path); err != nil {
			return "", nil, err
		}
	}
	return in.mxc(mediaID), nil, in.c.Store.PutMedia(ctx, mediaID, path, res.FileName, res.MimeType)
}

func moveFile(src, dst string) error {
	if os.Rename(src, dst) == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	_ = os.Remove(src)
	return out.Close()
}

func (in *Intent) SetDisplayName(context.Context, string) error             { return nil }
func (in *Intent) SetAvatarURL(context.Context, id.ContentURIString) error { return nil }
func (in *Intent) SetExtraProfileMeta(context.Context, any) error          { return nil }
func (in *Intent) SetProfile(context.Context, any) error                   { return nil }

func (in *Intent) CreateRoom(ctx context.Context, req *mautrix.ReqCreateRoom) (id.RoomID, error) {
	roomID := req.BeeperLocalRoomID
	if roomID == "" {
		roomID = id.RoomID("!" + base64.RawURLEncoding.EncodeToString(random.Bytes(18)) + ":" + in.c.Server)
	}
	for _, st := range req.InitialState {
		key := ""
		if st.StateKey != nil {
			key = *st.StateKey
		}
		if err := in.c.Store.PutState(ctx, roomID, st.Type, key, &st.Content); err != nil {
			return "", err
		}
	}
	if req.Name != "" {
		_ = in.c.Store.PutState(ctx, roomID, event.StateRoomName, "", &event.Content{Parsed: &event.RoomNameEventContent{Name: req.Name}})
	}
	for _, member := range append(req.BeeperInitialMembers, req.Invite...) {
		_ = in.c.Store.PutState(ctx, roomID, event.StateMember, member.String(),
			&event.Content{Parsed: &event.MemberEventContent{Membership: event.MembershipJoin}})
	}
	return roomID, nil
}

func (in *Intent) DeleteRoom(context.Context, id.RoomID, bool) error { return nil }

func (in *Intent) EnsureJoined(ctx context.Context, roomID id.RoomID, _ ...bridgev2.EnsureJoinedParams) error {
	return in.c.Store.PutState(ctx, roomID, event.StateMember, in.mxid.String(),
		&event.Content{Parsed: &event.MemberEventContent{Membership: event.MembershipJoin}})
}

func (in *Intent) EnsureInvited(ctx context.Context, roomID id.RoomID, userID id.UserID) error {
	return in.c.Store.PutState(ctx, roomID, event.StateMember, userID.String(),
		&event.Content{Parsed: &event.MemberEventContent{Membership: event.MembershipJoin}})
}

func (in *Intent) TagRoom(context.Context, id.RoomID, event.RoomTag, bool) error { return nil }
func (in *Intent) MuteRoom(context.Context, id.RoomID, time.Time) error          { return nil }

func (in *Intent) GetEvent(ctx context.Context, roomID id.RoomID, eventID id.EventID) (*event.Event, error) {
	evt, err := in.c.Store.GetEvent(ctx, eventID)
	if err == nil && evt == nil {
		err = errors.New("event not found")
	}
	return evt, err
}
