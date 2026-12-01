// message-mcp: messaging accounts for AI agents, over stdio MCP.
//
// Runs one mautrix bridgev2 network connector per network, all in-process,
// each with an MCP-backed MatrixConnector instead of a homeserver. stdout
// carries only MCP JSON-RPC; logs go to <data-dir>/message-mcp.log.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/template"
	"time"

	"github.com/mark3labs/mcp-go/server"
	_ "github.com/mattn/go-sqlite3"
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
	"github.com/Edison-Watch/message-mcp/internal/policy"
	"github.com/Edison-Watch/message-mcp/internal/secure"
	"github.com/Edison-Watch/message-mcp/internal/tools"
)

// retention is how long messages and media are kept on disk.
const retention = 30 * 24 * time.Hour

var version = "0.2.0-m2"

func defaultDataDir() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "message-mcp")
	}
	return ".message-mcp"
}

// loadConfig builds the same default config the stock bridge generates
// (network example + mautrix base example), then applies our overrides.
func loadConfig(def networks.Def, net bridgev2.NetworkConnector) (*bridgeconfig.Config, error) {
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
	cfg.Bridge.Backfill = cfg.Backfill
	all := &bridgeconfig.Permissions{SendEvents: true, Commands: true, Login: true, Admin: true}
	cfg.Bridge.Permissions = bridgeconfig.PermissionConfig{"*": all}
	cfg.Bridge.BridgeNotices = false
	cfg.Bridge.BridgeStatusNotices = "none"
	cfg.Bridge.CleanupUnknownRooms = false
	return &cfg, nil
}

func main() {
	dataDir := flag.String("data-dir", defaultDataDir(), "where account sessions, messages and logs are stored")
	only := flag.String("networks", "", "comma-separated network IDs to enable (default: all)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("message-mcp", version)
		for _, d := range networks.All() {
			fmt.Printf("  %-10s %s\n", d.ID, d.Name)
		}
		return
	}
	if err := run(*dataDir, *only); err != nil {
		fmt.Fprintln(os.Stderr, "message-mcp:", err)
		os.Exit(1)
	}
}

func openDB(path string, log zerolog.Logger) (*dbutil.Database, error) {
	db, err := dbutil.NewWithDialect("file:"+path+"?_txlock=immediate", "sqlite3-fk-wal")
	if err != nil {
		return nil, err
	}
	db.Log = dbutil.ZeroLogger(log)
	return db, nil
}

// migrateLegacyDB renames the M0/M1 single-network database to whatsapp.db.
func migrateLegacyDB(dataDir string) {
	legacy, next := filepath.Join(dataDir, "message-mcp.db"), filepath.Join(dataDir, "whatsapp.db")
	if _, err := os.Stat(legacy); err != nil {
		return
	}
	if _, err := os.Stat(next); err == nil {
		return
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Rename(legacy+suffix, next+suffix)
	}
	// M0/M1 ran with an empty bridge ID; bridgev2 scopes rows by it.
	db, err := sql.Open("sqlite3", "file:"+next)
	if err != nil {
		return
	}
	defer db.Close()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		return
	}
	var tables []string
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			tables = append(tables, t)
		}
	}
	rows.Close()
	for _, t := range tables {
		var n int
		if db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name='bridge_id'`, t).Scan(&n) == nil && n > 0 {
			_, _ = db.Exec(`UPDATE "` + t + `" SET bridge_id='whatsapp' WHERE bridge_id=''`)
		}
	}
}

// startNetwork builds and starts one bridge. Errors are returned, not fatal:
// one broken network must not take the others down.
func startNetwork(ctx context.Context, def networks.Def, dataDir string, box *secure.Box, log zerolog.Logger) (*tools.Net, error) {
	nlog := log.With().Str("network", def.ID).Logger()
	db, err := openDB(filepath.Join(dataDir, def.ID+".db"), nlog.With().Str("component", "db").Logger())
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	conn := def.New()
	cfg, err := loadConfig(def, conn)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	mc := mcpbridge.New(mcpbridge.NewStore(db.RawDB, box), def.Server,
		filepath.Join(dataDir, "media", def.ID), nlog.With().Str("component", "mcpbridge").Logger())
	br := bridgev2.NewBridge(networkid.BridgeID(def.ID), db, nlog, &cfg.Bridge, mc, conn, commands.NewProcessor)
	if err = br.Start(ctx); err != nil {
		return nil, err
	}
	return &tools.Net{ID: def.ID, Name: def.Name, Note: def.Note, Bridge: br, MC: mc}, nil
}

func run(dataDir, only string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(dataDir, "message-mcp.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	log := zerolog.New(logFile).With().Timestamp().Logger().Level(zerolog.DebugLevel)

	box, err := secure.Open(dataDir)
	if err != nil {
		return fmt.Errorf("encryption key: %w", err)
	}
	if box.KeySource != "keychain" {
		log.Warn().Msg("No OS keychain available; the data key is stored in data.key in the data directory")
	}
	migrateLegacyDB(dataDir)

	enabled := map[string]bool{}
	for _, id := range strings.Split(only, ",") {
		if id = strings.TrimSpace(id); id != "" {
			enabled[id] = true
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var nets []*tools.Net
	for _, def := range networks.All() {
		if len(enabled) > 0 && !enabled[def.ID] {
			continue
		}
		n, err := startNetwork(ctx, def, dataDir, box, log)
		if err != nil {
			log.Err(err).Str("network", def.ID).Msg("Network failed to start; continuing without it")
			continue
		}
		defer n.Bridge.StopWithTimeout(5 * time.Second)
		nets = append(nets, n)
		log.Info().Str("network", def.ID).Msg("Network started")
	}
	if len(nets) == 0 {
		return fmt.Errorf("no network could start; see %s", filepath.Join(dataDir, "message-mcp.log"))
	}
	lockDown(dataDir)

	policyDB, err := sql.Open("sqlite3", "file:"+filepath.Join(dataDir, "policy.db")+"?_txlock=immediate&_journal_mode=WAL")
	if err != nil {
		return err
	}
	defer policyDB.Close()
	gate, err := policy.New(ctx, policyDB, policy.DefaultConfig())
	if err != nil {
		return fmt.Errorf("policy: %w", err)
	}
	lockDown(dataDir)

	exportDir := filepath.Join(dataDir, "exports")
	go retentionLoop(ctx, nets, exportDir, log)

	s := server.NewMCPServer("message-mcp", version, server.WithToolCapabilities(false))
	tools.New(nets, gate, exportDir).Register(s)
	log.Info().Str("data_dir", dataDir).Int("networks", len(nets)).Msg("Serving MCP over stdio")
	return server.ServeStdio(s)
}

// lockDown keeps the data directory and databases owner-only: network
// session keys live in the databases.
func lockDown(dataDir string) {
	_ = os.Chmod(dataDir, 0o700)
	matches, _ := filepath.Glob(filepath.Join(dataDir, "*.db*"))
	for _, m := range matches {
		_ = os.Chmod(m, 0o600)
	}
}

// retentionLoop prunes stored messages and media past the retention window,
// and clears files handed to the agent by media_download after a day.
func retentionLoop(ctx context.Context, nets []*tools.Net, exportDir string, log zerolog.Logger) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		for _, n := range nets {
			events, media, err := n.MC.Store.Prune(ctx, time.Now().Add(-retention))
			if err != nil {
				log.Err(err).Str("network", n.ID).Msg("Retention prune failed")
			} else if events+media > 0 {
				log.Info().Str("network", n.ID).Int64("events", events).Int64("media", media).Msg("Pruned old data")
			}
		}
		if entries, err := os.ReadDir(exportDir); err == nil {
			for _, e := range entries {
				if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 24*time.Hour {
					_ = os.Remove(filepath.Join(exportDir, e.Name()))
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
