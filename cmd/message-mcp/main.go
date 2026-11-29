// message-mcp: messaging accounts for AI agents, over stdio MCP.
//
// Runs a mautrix bridgev2 network connector in-process with an MCP-backed
// MatrixConnector (no homeserver). stdout carries only MCP JSON-RPC; logs go
// to <data-dir>/message-mcp.log.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/template"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/mark3labs/mcp-go/server"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"gopkg.in/yaml.v3"

	"go.mau.fi/mautrix-whatsapp/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/bridgeconfig"
	"maunium.net/go/mautrix/bridgev2/commands"
	"maunium.net/go/mautrix/bridgev2/matrix/mxmain"

	"github.com/Edison-Watch/message-mcp/internal/mcpbridge"
	"github.com/Edison-Watch/message-mcp/internal/policy"
	"github.com/Edison-Watch/message-mcp/internal/secure"
	"github.com/Edison-Watch/message-mcp/internal/tools"
)

// retention is how long messages and media are kept on disk.
const retention = 30 * 24 * time.Hour

var version = "0.1.0-m1"

func defaultDataDir() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "message-mcp")
	}
	return ".message-mcp"
}

// loadConfig builds the same default config the stock bridge generates
// (network example + mautrix base example), then applies our overrides.
func loadConfig(net bridgev2.NetworkConnector) (*bridgeconfig.Config, error) {
	example, data, _ := net.GetConfig()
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
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("message-mcp", version)
		return
	}
	if err := run(*dataDir); err != nil {
		fmt.Fprintln(os.Stderr, "message-mcp:", err)
		os.Exit(1)
	}
}

func run(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(dataDir, "message-mcp.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	log := zerolog.New(logFile).With().Timestamp().Logger().Level(zerolog.DebugLevel)

	db, err := dbutil.NewWithDialect(
		"file:"+filepath.Join(dataDir, "message-mcp.db")+"?_txlock=immediate", "sqlite3-fk-wal")
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	db.Log = dbutil.ZeroLogger(log.With().Str("component", "db").Logger())
	lockDown(dataDir)

	wa := &connector.WhatsAppConnector{}
	cfg, err := loadConfig(wa)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	box, err := secure.Open(dataDir)
	if err != nil {
		return fmt.Errorf("encryption key: %w", err)
	}
	if box.KeySource != "keychain" {
		log.Warn().Msg("No OS keychain available; the data key is stored in data.key next to the database")
	}
	mc := mcpbridge.New(mcpbridge.NewStore(db.RawDB, box), "mcp.local", filepath.Join(dataDir, "media"),
		log.With().Str("component", "mcpbridge").Logger())
	br := bridgev2.NewBridge("", db, log, &cfg.Bridge, mc, wa, commands.NewProcessor)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err = br.Start(ctx); err != nil {
		return fmt.Errorf("start bridge: %w", err)
	}
	defer br.StopWithTimeout(5 * time.Second)
	lockDown(dataDir) // again: a fresh database file exists only after Start

	gate, err := policy.New(ctx, db.RawDB, policy.DefaultConfig())
	if err != nil {
		return fmt.Errorf("policy: %w", err)
	}
	exportDir := filepath.Join(dataDir, "exports")
	go retentionLoop(ctx, mc.Store, exportDir, log)

	s := server.NewMCPServer("message-mcp", version, server.WithToolCapabilities(false))
	tools.New(br, mc, gate, exportDir).Register(s)
	log.Info().Str("data_dir", dataDir).Msg("Serving MCP over stdio")
	return server.ServeStdio(s)
}

// retentionLoop prunes stored messages and media past the retention window,
// and clears files handed to the agent by media_download after a day.
func retentionLoop(ctx context.Context, store *mcpbridge.Store, exportDir string, log zerolog.Logger) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		events, media, err := store.Prune(ctx, time.Now().Add(-retention))
		if err != nil {
			log.Err(err).Msg("Retention prune failed")
		} else if events+media > 0 {
			log.Info().Int64("events", events).Int64("media", media).Msg("Pruned old data")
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

// lockDown keeps the data directory and database owner-only: WhatsApp
// session keys live in the database.
func lockDown(dataDir string) {
	_ = os.Chmod(dataDir, 0o700)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Chmod(filepath.Join(dataDir, "message-mcp.db"+suffix), 0o600)
	}
}
