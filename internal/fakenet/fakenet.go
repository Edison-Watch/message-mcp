// Package fakenet is an in-memory bridgev2 network for tests. It records
// what the bridge sends it and lets tests inject incoming messages, so the
// whole MCP stack can be exercised without a real messaging account.
package fakenet

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.mau.fi/util/configupgrade"
	"go.mau.fi/util/l10n"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
	"maunium.net/go/mautrix/bridgev2/networkid"
	"maunium.net/go/mautrix/bridgev2/simplevent"
	"maunium.net/go/mautrix/bridgev2/status"
	"maunium.net/go/mautrix/event"
)

// Sent is one outgoing message or reaction as the network received it.
type Sent struct {
	Chat     string
	Text     string
	ReplyTo  string // network message ID being replied to
	Reaction string // emoji, for reactions
	Target   string // network message ID reacted to
	Media    []byte
	FileName string
}

type Connector struct {
	ID, Name string
	Br       *bridgev2.Bridge
	// LoginStartHook, when set, runs at the start of every login, e.g. to
	// simulate a network that never answers.
	LoginStartHook func(context.Context) error

	mu    sync.Mutex
	sent  []Sent
	names map[networkid.UserID]string
	seq   int
}

var (
	_ bridgev2.NetworkConnector           = (*Connector)(nil)
	_ bridgev2.ReactionHandlingNetworkAPI = (*Client)(nil)
	_ bridgev2.LoginProcessUserInput      = (*Login)(nil)
)

func New(id, name string) *Connector {
	return &Connector{ID: id, Name: name, names: map[networkid.UserID]string{}}
}

func (c *Connector) Init(br *bridgev2.Bridge)      { c.Br = br }
func (c *Connector) Start(context.Context) error   { return nil }
func (c *Connector) GetDBMetaTypes() database.MetaTypes { return database.MetaTypes{} }
func (c *Connector) GetCapabilities() *bridgev2.NetworkGeneralCapabilities {
	return &bridgev2.NetworkGeneralCapabilities{}
}
func (c *Connector) GetConfig() (string, any, configupgrade.Upgrader) { return "", nil, nil }
func (c *Connector) GetBridgeInfoVersion() (int, int)               { return 1, 1 }
func (c *Connector) GetName() bridgev2.BridgeName {
	return bridgev2.BridgeName{DisplayName: c.Name, NetworkID: c.ID, BeeperBridgeType: c.ID, DefaultPort: 1, DefaultCommandPrefix: "!" + c.ID}
}

func (c *Connector) LoadUserLogin(_ context.Context, login *bridgev2.UserLogin) error {
	login.Client = &Client{c: c, login: login}
	return nil
}

func (c *Connector) GetLoginFlows() []bridgev2.LoginFlow {
	return []bridgev2.LoginFlow{{Name: l10n.Unlocalized("Test"), Description: l10n.Unlocalized("username only"), ID: "test"}}
}

func (c *Connector) CreateLogin(_ context.Context, user *bridgev2.User, _ string) (bridgev2.LoginProcess, error) {
	return &Login{c: c, user: user}, nil
}

// Sent returns everything the bridge has sent to this network so far.
func (c *Connector) Sent() []Sent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Sent(nil), c.sent...)
}

func (c *Connector) record(s Sent) {
	c.mu.Lock()
	c.sent = append(c.sent, s)
	c.mu.Unlock()
}

func (c *Connector) nextID(prefix string) networkid.MessageID {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	return networkid.MessageID(fmt.Sprintf("%s-%d", prefix, c.seq))
}

// Receive injects an incoming message from a contact (or from the account
// itself if fromMe). media, when set, arrives as an image.
func (c *Connector) Receive(login *bridgev2.UserLogin, chat, sender, senderName, text string, media []byte, fromMe bool) networkid.MessageID {
	c.mu.Lock()
	c.names[networkid.UserID(sender)] = senderName
	c.mu.Unlock()
	msgID := c.nextID("in")
	evt := &simplevent.Message[string]{
		EventMeta: simplevent.EventMeta{
			Type:         bridgev2.RemoteEventMessage,
			PortalKey:    networkid.PortalKey{ID: networkid.PortalID(chat), Receiver: login.ID},
			Sender:       bridgev2.EventSender{Sender: networkid.UserID(sender), IsFromMe: fromMe},
			CreatePortal: true,
			Timestamp:    time.Now(),
		},
		ID:   msgID,
		Data: text,
		ConvertMessageFunc: func(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, text string) (*bridgev2.ConvertedMessage, error) {
			content := &event.MessageEventContent{MsgType: event.MsgText, Body: text}
			if media != nil {
				uri, file, err := intent.UploadMedia(ctx, portal.MXID, media, "photo.png", "image/png")
				if err != nil {
					return nil, err
				}
				content = &event.MessageEventContent{MsgType: event.MsgImage, Body: text, FileName: "photo.png", URL: uri, File: file,
					Info: &event.FileInfo{MimeType: "image/png", Size: len(media)}}
			}
			return &bridgev2.ConvertedMessage{Parts: []*bridgev2.ConvertedMessagePart{{Type: event.EventMessage, Content: content}}}, nil
		},
	}
	login.QueueRemoteEvent(evt)
	return msgID
}

// ---------- login ----------

type Login struct {
	c    *Connector
	user *bridgev2.User
}

func (l *Login) Start(ctx context.Context) (*bridgev2.LoginStep, error) {
	if l.c.LoginStartHook != nil {
		if err := l.c.LoginStartHook(ctx); err != nil {
			return nil, err
		}
	}
	return &bridgev2.LoginStep{
		Type: bridgev2.LoginStepTypeUserInput, StepID: "fake.username",
		UserInputParams: &bridgev2.LoginUserInputParams{Fields: []bridgev2.LoginInputDataField{
			{Type: bridgev2.LoginInputFieldTypeUsername, ID: "username", Name: l10n.Unlocalized("Username")},
		}},
	}, nil
}

func (l *Login) Cancel() {}

func (l *Login) SubmitUserInput(ctx context.Context, input map[string]string) (*bridgev2.LoginStep, error) {
	ul, err := l.user.NewLogin(ctx, &database.UserLogin{ID: networkid.UserLoginID(input["username"]), RemoteName: input["username"]},
		&bridgev2.NewLoginParams{LoadUserLogin: l.c.LoadUserLogin})
	if err != nil {
		return nil, err
	}
	go ul.Client.Connect(ul.Log.WithContext(context.Background()))
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete, StepID: "fake.complete",
		CompleteParams: &bridgev2.LoginCompleteParams{UserLoginID: ul.ID, UserLogin: ul}}, nil
}

// ---------- client ----------

type Client struct {
	c     *Connector
	login *bridgev2.UserLogin
}

func (cl *Client) Connect(context.Context) {
	cl.login.BridgeState.Send(status.BridgeState{StateEvent: status.StateConnected})
}
func (cl *Client) Disconnect()                       {}
func (cl *Client) IsLoggedIn() bool                  { return true }
func (cl *Client) LogoutRemote(context.Context)      {}
func (cl *Client) IsThisUser(_ context.Context, id networkid.UserID) bool {
	return string(id) == string(cl.login.ID)
}

func (cl *Client) GetChatInfo(_ context.Context, portal *bridgev2.Portal) (*bridgev2.ChatInfo, error) {
	dm := database.RoomTypeDM
	name := "Chat " + string(portal.ID)
	return &bridgev2.ChatInfo{Name: &name, Type: &dm, Members: &bridgev2.ChatMemberList{IsFull: true, Members: []bridgev2.ChatMember{
		{EventSender: bridgev2.EventSender{IsFromMe: true, Sender: networkid.UserID(cl.login.ID)}, Membership: event.MembershipJoin},
	}}}, nil
}

func (cl *Client) GetUserInfo(_ context.Context, ghost *bridgev2.Ghost) (*bridgev2.UserInfo, error) {
	cl.c.mu.Lock()
	name := cl.c.names[ghost.ID]
	cl.c.mu.Unlock()
	if name == "" {
		name = string(ghost.ID)
	}
	return &bridgev2.UserInfo{Name: &name}, nil
}

func (cl *Client) GetCapabilities(context.Context, *bridgev2.Portal) *event.RoomFeatures {
	full := event.CapLevelFullySupported
	files := &event.FileFeatures{MimeTypes: map[string]event.CapabilitySupportLevel{"*/*": full}, Caption: full, MaxSize: 100 << 20}
	return &event.RoomFeatures{
		ID: "fake", Reply: full, Reaction: full, ReactionCount: 1,
		File: event.FileFeatureMap{event.CapabilityMsgType(event.MsgImage): files, event.CapabilityMsgType(event.MsgFile): files},
	}
}

func (cl *Client) HandleMatrixMessage(ctx context.Context, msg *bridgev2.MatrixMessage) (*bridgev2.MatrixMessageResponse, error) {
	s := Sent{Chat: string(msg.Portal.ID), Text: msg.Content.Body, FileName: msg.Content.FileName}
	if msg.ReplyTo != nil {
		s.ReplyTo = string(msg.ReplyTo.ID)
	}
	if msg.Content.URL != "" || msg.Content.File != nil {
		data, err := cl.c.Br.Bot.DownloadMedia(ctx, msg.Content.URL, msg.Content.File)
		if err != nil {
			return nil, fmt.Errorf("fake network could not fetch media: %w", err)
		}
		s.Media = data
	}
	cl.c.record(s)
	return &bridgev2.MatrixMessageResponse{DB: &database.Message{
		ID: cl.c.nextID("out"), SenderID: networkid.UserID(cl.login.ID), Timestamp: time.Now(),
	}}, nil
}

func (cl *Client) PreHandleMatrixReaction(_ context.Context, msg *bridgev2.MatrixReaction) (bridgev2.MatrixReactionPreResponse, error) {
	return bridgev2.MatrixReactionPreResponse{
		SenderID: networkid.UserID(cl.login.ID), EmojiID: networkid.EmojiID(msg.Content.RelatesTo.Key), Emoji: msg.Content.RelatesTo.Key,
	}, nil
}

func (cl *Client) HandleMatrixReaction(_ context.Context, msg *bridgev2.MatrixReaction) (*database.Reaction, error) {
	cl.c.record(Sent{Chat: string(msg.Portal.ID), Reaction: msg.Content.RelatesTo.Key, Target: string(msg.TargetMessage.ID)})
	return &database.Reaction{}, nil
}

func (cl *Client) HandleMatrixReactionRemove(context.Context, *bridgev2.MatrixReactionRemove) error { return nil }
