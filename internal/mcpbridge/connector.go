package mcpbridge

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/exhttp"
	"go.mau.fi/util/random"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const ghostPrefix = "ghost_"

// Connector is a bridgev2.MatrixConnector backed by a local Store.
type Connector struct {
	Bridge   *bridgev2.Bridge
	Store    *Store
	Server   string    // fake server name used in all IDs, e.g. "mcp.local"
	UserMXID id.UserID // the single local user that owns all logins
	MediaDir string
	Log      zerolog.Logger
	// HTTPSettings are what the network's HTTP and websocket clients are
	// built from (bridgev2.MatrixConnectorWithHTTPSettings); see UseProxy.
	HTTPSettings exhttp.ClientSettings

	bot *Intent

	waitLock sync.Mutex
	waiters  map[id.EventID]chan *bridgev2.MessageStatus

	stateLock sync.Mutex
	states    map[networkid.UserLoginID]status.BridgeState
}

var (
	_ bridgev2.MatrixConnector                 = (*Connector)(nil)
	_ bridgev2.MatrixConnectorWithServer       = (*Connector)(nil)
	_ bridgev2.MatrixConnectorWithHTTPSettings = (*Connector)(nil)
	_ bridgev2.MatrixAPI                       = (*Intent)(nil)
)

func New(store *Store, server, mediaDir string, log zerolog.Logger) *Connector {
	return &Connector{
		Store:        store,
		Server:       server,
		UserMXID:     id.NewUserID("me", server),
		MediaDir:     mediaDir,
		Log:          log,
		HTTPSettings: exhttp.SensibleClientSettings,
		waiters:      map[id.EventID]chan *bridgev2.MessageStatus{},
		states:       map[networkid.UserLoginID]status.BridgeState{},
	}
}

// UseProxy builds every HTTP client the network makes through proxyURL,
// from the start. Setting the bridge's proxy alone is not enough for Meta:
// mautrix-meta applies it to a client after creating the client, and the
// realtime socket (gateway.facebook.com) keeps the websocket client it was
// created with, so it went direct. Meta then saw the sign-in from the proxy
// and the same session from the server's own address, and locked it.
func (c *Connector) UseProxy(proxyURL string) error {
	settings, err := exhttp.SensibleClientSettings.WithProxy(proxyURL)
	if err != nil {
		return err
	}
	c.HTTPSettings = settings
	return nil
}

func (c *Connector) GetHTTPClientSettings() exhttp.ClientSettings { return c.HTTPSettings }

func (c *Connector) Init(br *bridgev2.Bridge) {
	c.Bridge = br
	c.bot = &Intent{c: c, mxid: id.NewUserID("bridgebot", c.Server)}
}

func (c *Connector) Start(ctx context.Context) error { return c.Store.Init(ctx) }
func (c *Connector) PreStop()                        {}
func (c *Connector) Stop()                           {}

// BotIntent is required by bridgev2.NewBridge (botIntentGetter).
func (c *Connector) BotIntent() bridgev2.MatrixAPI { return c.bot }

func (c *Connector) GetCapabilities() *bridgev2.MatrixCapabilities {
	return &bridgev2.MatrixCapabilities{AutoJoinInvites: true, BatchSending: true, ArbitraryMemberChange: true}
}

func (c *Connector) ServerName() string { return c.Server }

// GetPublicAddress and GetRouter make Connector a MatrixConnectorWithServer.
// The LINE connector refuses to start without that interface but never calls
// either method. No HTTP server runs, so there is no address and the router
// is never served.
func (c *Connector) GetPublicAddress() string  { return "" }
func (c *Connector) GetRouter() *http.ServeMux { return http.NewServeMux() }

func (c *Connector) ParseGhostMXID(userID id.UserID) (networkid.UserID, bool) {
	local, server, err := userID.Parse()
	if err != nil || server != c.Server || !strings.HasPrefix(local, ghostPrefix) {
		return "", false
	}
	decoded, err := id.DecodeUserLocalpart(strings.TrimPrefix(local, ghostPrefix))
	if err != nil {
		return "", false
	}
	return networkid.UserID(decoded), true
}

func (c *Connector) FormatGhostMXID(userID networkid.UserID) id.UserID {
	return id.NewUserID(ghostPrefix+id.EncodeUserLocalpart(string(userID)), c.Server)
}

func (c *Connector) GhostIntent(userID networkid.UserID) bridgev2.MatrixAPI {
	return &Intent{c: c, mxid: c.FormatGhostMXID(userID)}
}

// NewUserIntent would set up double puppeting. There is no homeserver to
// puppet, so the bridge falls back to sending the user's own messages via
// their ghost.
// Returning no intent (and no error) is how bridgev2 represents "not set up".
func (c *Connector) NewUserIntent(ctx context.Context, userID id.UserID, accessToken string) (bridgev2.MatrixAPI, string, error) {
	return nil, accessToken, nil
}

func (c *Connector) SendBridgeStatus(ctx context.Context, state *status.BridgeState) error {
	c.stateLock.Lock()
	c.states[state.RemoteID] = *state
	c.stateLock.Unlock()
	c.Log.Debug().Str("login", string(state.RemoteID)).Str("state", string(state.StateEvent)).Msg("Bridge state")
	return nil
}

// LoginStates returns the latest connection state reported for each login.
func (c *Connector) LoginStates() map[networkid.UserLoginID]status.BridgeState {
	c.stateLock.Lock()
	defer c.stateLock.Unlock()
	out := make(map[networkid.UserLoginID]status.BridgeState, len(c.states))
	for k, v := range c.states {
		out[k] = v
	}
	return out
}

func (c *Connector) SendMessageStatus(ctx context.Context, st *bridgev2.MessageStatus, info *bridgev2.MessageStatusEventInfo) {
	if info == nil {
		return
	}
	c.waitLock.Lock()
	ch, ok := c.waiters[info.SourceEventID]
	c.waitLock.Unlock()
	if ok {
		select {
		case ch <- st:
		default:
		}
	}
}

func (c *Connector) GenerateContentURI(ctx context.Context, mediaID networkid.MediaID) (id.ContentURIString, error) {
	return id.ContentURIString(fmt.Sprintf("mxc://%s/%s", c.Server, base64.RawURLEncoding.EncodeToString(mediaID))), nil
}

func (c *Connector) ParseContentURI(ctx context.Context, uri id.ContentURIString) (networkid.MediaID, error) {
	parsed, err := uri.Parse()
	if err != nil {
		return nil, err
	}
	return base64.RawURLEncoding.DecodeString(parsed.FileID)
}

func (c *Connector) GetPowerLevels(ctx context.Context, roomID id.RoomID) (*event.PowerLevelsEventContent, error) {
	content, err := c.Store.GetState(ctx, roomID, event.StatePowerLevels, "")
	if err != nil || content == nil {
		return &event.PowerLevelsEventContent{}, err
	}
	if pl, ok := content.Parsed.(*event.PowerLevelsEventContent); ok {
		return pl, nil
	}
	return &event.PowerLevelsEventContent{}, nil
}

func (c *Connector) GetMembers(ctx context.Context, roomID id.RoomID) (map[id.UserID]*event.MemberEventContent, error) {
	return c.Store.Members(ctx, roomID)
}

func (c *Connector) GetMemberInfo(ctx context.Context, roomID id.RoomID, userID id.UserID) (*event.MemberEventContent, error) {
	content, err := c.Store.GetState(ctx, roomID, event.StateMember, userID.String())
	if err != nil || content == nil {
		return nil, err
	}
	m, _ := content.Parsed.(*event.MemberEventContent)
	return m, nil
}

func (c *Connector) BatchSend(ctx context.Context, roomID id.RoomID, req *mautrix.ReqBeeperBatchSend, extras []*bridgev2.MatrixSendExtra) (*mautrix.RespBeeperBatchSend, error) {
	resp := &mautrix.RespBeeperBatchSend{EventIDs: make([]id.EventID, len(req.Events))}
	for i, evt := range req.Events {
		if evt.ID == "" {
			evt.ID = c.newEventID()
		}
		evt.RoomID = roomID
		if evt.Timestamp == 0 {
			evt.Timestamp = time.Now().UnixMilli()
		}
		if err := c.Store.PutEvent(ctx, evt); err != nil {
			return nil, err
		}
		resp.EventIDs[i] = evt.ID
	}
	return resp, nil
}

func (c *Connector) GenerateDeterministicRoomID(key networkid.PortalKey) id.RoomID {
	return id.RoomID(fmt.Sprintf("!%s.%s:%s", key.ID, key.Receiver, c.Server))
}

func (c *Connector) GenerateDeterministicEventID(roomID id.RoomID, _ networkid.PortalKey, messageID networkid.MessageID, partID networkid.PartID) id.EventID {
	data := make([]byte, 0, len(roomID)+len(messageID)+len(partID)+2)
	data = append(data, roomID...)
	data = append(data, 0)
	data = append(data, messageID...)
	data = append(data, 0)
	data = append(data, partID...)
	hash := sha256.Sum256(data)
	return id.EventID(fmt.Sprintf("$%s:%s", base64.RawURLEncoding.EncodeToString(hash[:]), c.Server))
}

func (c *Connector) GenerateReactionEventID(roomID id.RoomID, _ *database.Message, _ networkid.UserID, _ networkid.EmojiID) id.EventID {
	return c.newEventID()
}

func (c *Connector) newEventID() id.EventID {
	return id.EventID(fmt.Sprintf("$%s:%s", base64.RawURLEncoding.EncodeToString(random.Bytes(24)), c.Server))
}

// SendAsUser injects an event from the local user into the bridge, as if they
// had sent it in the Matrix room, and waits for the network's verdict.
func (c *Connector) SendAsUser(ctx context.Context, roomID id.RoomID, evtType event.Type, content any, timeout time.Duration) (evtID id.EventID, err error) {
	evtID, err = c.sendAsUser(ctx, roomID, evtType, content, timeout)
	if err != nil && evtID != "" {
		// Keep local history truthful: a rejected send never happened.
		_ = c.Store.DeleteEvent(context.WithoutCancel(ctx), evtID)
	}
	return evtID, err
}

func (c *Connector) sendAsUser(ctx context.Context, roomID id.RoomID, evtType event.Type, content any, timeout time.Duration) (id.EventID, error) {
	evt := &event.Event{
		Sender:    c.UserMXID,
		Type:      evtType,
		RoomID:    roomID,
		ID:        c.newEventID(),
		Timestamp: time.Now().UnixMilli(),
		Content:   event.Content{Parsed: content},
	}
	raw, err := json.Marshal(&evt.Content)
	if err != nil {
		return "", err
	}
	evt.Content = event.Content{VeryRaw: raw}
	if err = evt.Content.ParseRaw(evtType); err != nil {
		return "", err
	}

	ch := make(chan *bridgev2.MessageStatus, 4)
	c.waitLock.Lock()
	c.waiters[evt.ID] = ch
	c.waitLock.Unlock()
	defer func() {
		c.waitLock.Lock()
		delete(c.waiters, evt.ID)
		c.waitLock.Unlock()
	}()

	if err = c.Store.PutEvent(ctx, evt); err != nil {
		return "", err
	}
	res := c.Bridge.QueueMatrixEvent(ctx, evt)
	if res.Ignored {
		return evt.ID, errors.New("the bridge ignored the event")
	} else if res.Error != nil && !res.Queued {
		return evt.ID, res.Error
	}
	deadline := time.After(timeout)
	for {
		select {
		case st := <-ch:
			switch st.Status {
			case event.MessageStatusSuccess:
				return evt.ID, nil
			case event.MessageStatusPending:
				continue
			default:
				msg := st.Message
				if msg == "" && st.InternalError != nil {
					msg = st.InternalError.Error()
				}
				return evt.ID, fmt.Errorf("send failed: %s %s", st.ErrorReason, msg)
			}
		case <-deadline:
			return evt.ID, errors.New("timed out waiting for the network to confirm the send")
		case <-ctx.Done():
			return evt.ID, ctx.Err()
		}
	}
}
