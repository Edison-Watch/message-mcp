// Package app assembles network bridges; shared by the binary and the tests.
package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"gopkg.in/yaml.v3"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/bridgeconfig"
	"maunium.net/go/mautrix/bridgev2/commands"
	"maunium.net/go/mautrix/bridgev2/matrix/mxmain"
	"maunium.net/go/mautrix/bridgev2/networkid"

	"github.com/Edison-Watch/message-mcp/internal/mcpbridge"
	"github.com/Edison-Watch/message-mcp/internal/networks"
	"github.com/Edison-Watch/message-mcp/internal/secure"
	"github.com/Edison-Watch/message-mcp/internal/tools"
)

// loadConfig builds the same default config the stock bridge generates
// (network example + mautrix base example), then applies our overrides.
func LoadConfig(def networks.Def, net bridgev2.NetworkConnector) (*bridgeconfig.Config, error) {
	example, data, _ := net.GetConfig()
	if def.PatchExample != nil {
		example = def.PatchExample(example)
	}
	var buf strings.Builder
	buf.WriteString("network:\n")
	for _, line := range strings.Split(example, "\n") {
		buf.WriteString("    " + line + "\n")
	}
	tpl, err := template.New("base").Delims("$<<", ">>").Parse(mxmain.MatrixExampleConfigBase)
	if err != nil {
		return nil, err
	}
	if err = tpl.Execute(&buf, net.GetName()); err != nil {
		return nil, err
	}
	var cfg bridgeconfig.Config
	if err = yaml.Unmarshal([]byte(buf.String()), &cfg); err != nil {
		return nil, err
	}
	if data != nil {
		if err = cfg.Network.Decode(data); err != nil {
			return nil, err
		}
	}
	// Import recent history at login (mautrix ships with backfill off). Without
	// this, WhatsApp's one-time history sync at pairing is discarded and chats
	// only appear once a new message arrives.
	cfg.Backfill.Enabled = true
	cfg.Backfill.MaxInitialMessages = 50
	if def.BackfillQueue {
		cfg.Backfill.Queue.Enabled = true
		cfg.Backfill.Queue.MaxBatches = backfillMaxBatches
		cfg.Backfill.Queue.BatchDelay = backfillBatchDelay
	}
	cfg.Bridge.Backfill = cfg.Backfill
	if def.Proxied {
		// Meta judges a sign-in by where it comes from: a data center far from
		// the user looks like someone else's. The proxy puts the connections
		// where the user is.
		cfg.Proxy.URL = os.Getenv(tools.ProxyEnv)
	}
	// The bridge reads its own copy (mxmain copies it the same way).
	cfg.Bridge.Proxy = cfg.Proxy
	all := &bridgeconfig.Permissions{SendEvents: true, Commands: true, Login: true, Admin: true}
	cfg.Bridge.Permissions = bridgeconfig.PermissionConfig{"*": all}
	cfg.Bridge.BridgeNotices = false
	cfg.Bridge.BridgeStatusNotices = "none"
	cfg.Bridge.CleanupUnknownRooms = false
	return &cfg, nil
}

// The backfill queue fetches up to this many batches (of batch_size, 100
// messages) per chat, one batch at a time across all chats, this many
// seconds apart. Short enough that a chat's history shows up within a minute
// or two of sign-in, long enough not to flood the network with requests.
const (
	backfillMaxBatches = 10
	backfillBatchDelay = 2
)

func OpenDB(path string, log zerolog.Logger) (*dbutil.Database, error) {
	db, err := dbutil.NewWithDialect("file:"+path+"?_txlock=immediate", "sqlite3-fk-wal")
	if err != nil {
		return nil, err
	}
	db.Log = dbutil.ZeroLogger(log)
	return db, nil
}

// StartNetwork builds and starts one bridge. Errors are returned, not fatal:
// one broken network must not take the others down.
func StartNetwork(ctx context.Context, def networks.Def, dataDir string, box *secure.Box, log zerolog.Logger) (*tools.Net, error) {
	nlog := log.With().Str("network", def.ID).Logger()
	db, err := OpenDB(filepath.Join(dataDir, def.ID+".db"), nlog.With().Str("component", "db").Logger())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	conn := def.New()
	cfg, err := LoadConfig(def, conn)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("config: %w", err)
	}
	mc := mcpbridge.New(mcpbridge.NewStore(db.RawDB, box), def.Server,
		filepath.Join(dataDir, "media", def.ID), nlog.With().Str("component", "mcpbridge").Logger())
	proxied := cfg.Bridge.Proxy.URL != ""
	if proxied {
		// Before NewBridge: clients built from here on are proxied from the start.
		if err = mc.UseProxy(cfg.Bridge.Proxy.URL); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("%s: %w", tools.ProxyEnv, err)
		}
	}
	br := bridgev2.NewBridge(networkid.BridgeID(def.ID), db, nlog, &cfg.Bridge, mc, conn, commands.NewProcessor)
	if err = br.Start(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if r, ok := conn.(interface{ ResetHTTPTransport() }); ok && proxied {
		// mautrix-meta's media downloader only picks up the proxy here.
		r.ResetHTTPTransport()
	}
	return &tools.Net{ID: def.ID, Name: def.Name, Note: def.Note, Prefs: def.Prefs, Bridge: br, MC: mc}, nil
}
