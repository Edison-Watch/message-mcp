// message-mcp: messaging accounts for AI agents, over stdio MCP or, with
// --http, as a hosted server where each allowed user has separate accounts.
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
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mark3labs/mcp-go/server"
	_ "github.com/mattn/go-sqlite3"
	"github.com/rs/zerolog"

	"github.com/Edison-Watch/message-mcp/internal/browserlogin"
	"github.com/Edison-Watch/message-mcp/internal/networks"
	"github.com/Edison-Watch/message-mcp/internal/policy"
	"github.com/Edison-Watch/message-mcp/internal/remote"
	"github.com/Edison-Watch/message-mcp/internal/secure"
	"github.com/Edison-Watch/message-mcp/internal/tools"
)

// defaultMaxUsers caps how many users can have accounts on a hosted server:
// each one keeps up to one connection per network open.
const defaultMaxUsers = 100

// retention is how long messages and media are kept on disk.
const retention = 30 * 24 * time.Hour

var version = "0.2.0-m2"

func defaultDataDir() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "message-mcp")
	}
	return ".message-mcp"
}

func main() {
	dataDir := flag.String("data-dir", defaultDataDir(), "where account sessions, messages and logs are stored")
	only := flag.String("networks", "", "comma-separated network IDs to enable (default: all)")
	showVersion := flag.Bool("version", false, "print version and exit")
	httpAddr := flag.String("http", "", "serve MCP over HTTPS-fronted Streamable HTTP on this address (e.g. :8080) instead of stdio; see docs/REMOTE.md")
	flag.Parse()
	if *showVersion {
		fmt.Println("message-mcp", version)
		for _, d := range networks.All() {
			fmt.Printf("  %-10s %s\n", d.ID, d.Name)
		}
		return
	}
	if err := run(*dataDir, *only, *httpAddr); err != nil {
		fmt.Fprintln(os.Stderr, "message-mcp:", err)
		os.Exit(1)
	}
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

func run(dataDir, only, httpAddr string) error {
	// Delete sign-in browser profiles (live session cookies) that a killed
	// process left behind, before anything below can fail and return.
	browserlogin.SweepStale()
	// Remote mode: check the auth config before starting anything.
	var remoteCfg remote.Config
	if httpAddr != "" {
		var err error
		if remoteCfg, err = remote.ConfigFromEnv(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(dataDir, "message-mcp.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	// This unbuffered log belongs to the process. Connectors may still log
	// from background goroutines after StopWithTimeout returns. Let process
	// exit close the descriptor once those writers can no longer run.
	var logOut io.Writer = logFile
	if httpAddr != "" {
		// stdout is free in HTTP mode; hosting platforms collect it.
		logOut = zerolog.MultiLevelWriter(logFile, os.Stdout)
	}
	log := zerolog.New(logOut).With().Timestamp().Logger().Level(zerolog.DebugLevel)

	box, err := secure.Open(dataDir)
	if err != nil {
		return fmt.Errorf("encryption key: %w", err)
	}
	if box.KeySource == "file" {
		log.Warn().Msg("No OS keychain available; the data key is stored in data.key in the data directory")
	}

	enabled := map[string]bool{}
	for _, id := range strings.Split(only, ",") {
		if id = strings.TrimSpace(id); id != "" {
			enabled[id] = true
		}
	}
	opts := tenantOpts{box: box, gate: policy.DefaultConfig()}
	for _, def := range networks.All() {
		if len(enabled) == 0 || enabled[def.ID] {
			opts.defs = append(opts.defs, def)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if warn := browserlogin.Warning(); warn != "" {
		log.Warn().Msg(warn)
	}
	// Sign-in windows keep a temporary browser profile holding live session
	// cookies; close ours on exit. (Stale ones are swept at the top of run.)
	defer browserlogin.CloseAll(8 * time.Second)

	if httpAddr == "" {
		// stdio: one local user, whose data is the data directory itself.
		t, err := startTenant(ctx, dataDir, opts, log)
		if err != nil {
			return fmt.Errorf("%w (%s)", err, filepath.Join(dataDir, "message-mcp.log"))
		}
		defer t.stop()
		log.Info().Str("data_dir", dataDir).Msg("Serving MCP over stdio")
		return server.ServeStdio(t.server)
	}

	// Remote: every user gets their own instance under users/.
	var owner string
	if len(remoteCfg.Subjects) > 0 {
		owner = remoteCfg.Subjects[0]
	}
	lockDown(dataDir)
	if err := adoptSingleOwnerData(dataDir, owner, log); err != nil {
		return err
	}
	maxUsers := defaultMaxUsers
	if v := os.Getenv("MESSAGE_MCP_MAX_USERS"); v != "" {
		if maxUsers, err = strconv.Atoi(v); err != nil || maxUsers < 0 {
			return fmt.Errorf("MESSAGE_MCP_MAX_USERS must be a whole number (0 for no limit), not %q", v)
		}
	}
	auth, err := remote.NewAuthenticator(ctx, remoteCfg)
	if err != nil {
		return fmt.Errorf("auth (%s): %w", remoteCfg.Mode, err)
	}
	auth.OnRejectedSubject = func(sub string) {
		log.Warn().Str("subject", sub).Msg("Valid token from a subject not in MESSAGE_MCP_ALLOWED_SUBJECTS; add it there to give this user access")
	}
	forms := remote.NewForms(remoteCfg.PublicURL)
	opts.forms = forms
	users := newTenants(ctx, dataDir, opts, maxUsers, log)
	defer users.stopAll()
	users.resume(remoteCfg.Subjects)
	// Hosted only: log the address networks see our sign-ins come from.
	go remote.LogEgress(ctx, log, remote.EgressTraceURL, time.Hour)
	log.Info().Str("addr", httpAddr).Str("public_url", remoteCfg.PublicURL).Str("auth", remoteCfg.Mode).
		Str("issuer", remoteCfg.Issuer).Str("audience", remoteCfg.Audience).
		Int("allowlist", len(remoteCfg.Subjects)).Int("max_users", maxUsers).Msg("Serving MCP over Streamable HTTP")
	return remote.Serve(ctx, httpAddr, remote.Handler(users.mcpFor, auth, forms))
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
