package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/server"
	"github.com/rs/zerolog"

	"github.com/Edison-Watch/message-mcp/internal/app"
	"github.com/Edison-Watch/message-mcp/internal/networks"
	"github.com/Edison-Watch/message-mcp/internal/policy"
	"github.com/Edison-Watch/message-mcp/internal/secure"
	"github.com/Edison-Watch/message-mcp/internal/tools"
)

// tenantOpts is what every user's instance shares.
type tenantOpts struct {
	defs  []networks.Def
	box   *secure.Box
	gate  policy.Config
	forms tools.FormHost // nil for stdio
}

// tenant is one user's complete set of networks, policy gate and MCP server,
// in its own data directory. Users share nothing but the process.
type tenant struct {
	server *server.MCPServer
	stop   func()
}

// startTenant starts one user's networks in dir. ctx bounds the tenant's
// lifetime, so it must be the process context, not a request's.
func startTenant(ctx context.Context, dir string, o tenantOpts, log zerolog.Logger) (_ *tenant, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	migrateLegacyDB(dir)
	ctx, cancel := context.WithCancel(ctx)
	var stops []func()
	stop := func() {
		cancel()
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
	}
	defer func() {
		if err != nil {
			stop()
		}
	}()

	var nets []*tools.Net
	for _, def := range o.defs {
		n, err := app.StartNetwork(ctx, def, dir, o.box, log)
		if err != nil {
			log.Err(err).Str("network", def.ID).Msg("Network failed to start; continuing without it")
			continue
		}
		stops = append(stops, func() { n.Bridge.StopWithTimeout(5 * time.Second) })
		nets = append(nets, n)
		log.Debug().Str("network", def.ID).Msg("Network started")
	}
	if len(nets) == 0 {
		return nil, errors.New("no network could start; see the log")
	}

	policyDB, err := sql.Open("sqlite3", "file:"+filepath.Join(dir, "policy.db")+"?_txlock=immediate&_journal_mode=WAL")
	if err != nil {
		return nil, err
	}
	stops = append(stops, func() { _ = policyDB.Close() })
	gate, err := policy.New(ctx, policyDB, o.gate)
	if err != nil {
		return nil, fmt.Errorf("policy: %w", err)
	}
	lockDown(dir)

	exportDir := filepath.Join(dir, "exports")
	go retentionLoop(ctx, nets, exportDir, log)

	s := server.NewMCPServer("message-mcp", version, server.WithToolCapabilities(false))
	t := tools.New(nets, gate, exportDir)
	if o.forms != nil {
		t.SetRemote(o.forms) // before Register: tool descriptions differ in remote mode
	}
	t.Register(s)
	log.Info().Int("networks", len(nets)).Msg("Accounts opened")
	return &tenant{server: s, stop: stop}, nil
}

// userDir is a user's data directory. The subject is hashed so any string is
// a safe directory name.
func userDir(root, subject string) string {
	sum := sha256.Sum256([]byte(subject))
	return filepath.Join(root, "users", hex.EncodeToString(sum[:16]))
}

// tenants starts each user's instance on their first call and keeps it
// running (so it keeps receiving messages) until the process stops.
type tenants struct {
	ctx  context.Context
	root string
	opts tenantOpts
	log  zerolog.Logger

	mu    sync.Mutex
	bySub map[string]*tenantEntry
}

type tenantEntry struct {
	ready chan struct{}
	t     *tenant
	err   error
}

func newTenants(ctx context.Context, root string, o tenantOpts, log zerolog.Logger) *tenants {
	return &tenants{ctx: ctx, root: root, opts: o, log: log, bySub: map[string]*tenantEntry{}}
}

// get returns the subject's instance, starting it if needed. Concurrent
// first calls wait for one start; a failed start is retried on the next call.
func (ts *tenants) get(ctx context.Context, subject string) (*tenant, error) {
	ts.mu.Lock()
	e := ts.bySub[subject]
	if e == nil {
		e = &tenantEntry{ready: make(chan struct{})}
		ts.bySub[subject] = e
		go ts.start(subject, e)
	}
	ts.mu.Unlock()
	select {
	case <-e.ready:
		return e.t, e.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (ts *tenants) start(subject string, e *tenantEntry) {
	dir := userDir(ts.root, subject)
	log := ts.log.With().Str("user", filepath.Base(dir)).Logger()
	log.Info().Str("subject", subject).Str("data_dir", dir).Msg("Opening user's accounts")
	e.t, e.err = startTenant(ts.ctx, dir, ts.opts, log)
	if e.err != nil {
		log.Err(e.err).Msg("Could not open user's accounts")
		ts.mu.Lock()
		delete(ts.bySub, subject)
		ts.mu.Unlock()
	}
	close(e.ready)
}

// mcpFor adapts get to remote.MCPFor.
func (ts *tenants) mcpFor(ctx context.Context, subject string) (*server.MCPServer, error) {
	t, err := ts.get(ctx, subject)
	if err != nil {
		return nil, err
	}
	return t.server, nil
}

// resume reopens, in the background, every allowed user who already has a
// data directory, so their accounts receive messages before their next call.
func (ts *tenants) resume(subjects []string) {
	for _, sub := range subjects {
		if _, err := os.Stat(userDir(ts.root, sub)); err == nil {
			go func() { _, _ = ts.get(ts.ctx, sub) }()
		}
	}
}

// stopAll stops every started instance.
func (ts *tenants) stopAll() {
	ts.mu.Lock()
	entries := make([]*tenantEntry, 0, len(ts.bySub))
	for _, e := range ts.bySub {
		entries = append(entries, e)
	}
	ts.mu.Unlock()
	for _, e := range entries {
		<-e.ready
		if e.t != nil {
			e.t.stop()
		}
	}
}

// adoptSingleOwnerData moves data from before multi-user support (stored
// directly in the root) into the first allowed subject's directory: that
// subject was the single owner. Later runs find nothing left to move.
func adoptSingleOwnerData(root, owner string, log zerolog.Logger) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	// lost+found: volume roots (Railway's included) often have one.
	keep := map[string]bool{"users": true, "message-mcp.log": true, "data.key": true, "lost+found": true}
	dest := userDir(root, owner)
	var moved []string
	for _, e := range entries {
		if keep[e.Name()] || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if err := os.MkdirAll(dest, 0o700); err != nil {
			return err
		}
		to := filepath.Join(dest, e.Name())
		if _, err := os.Lstat(to); err == nil {
			log.Warn().Str("file", e.Name()).Msg("Not moving single-owner file: the owner's directory already has one")
			continue
		}
		if err := os.Rename(filepath.Join(root, e.Name()), to); err != nil {
			return fmt.Errorf("move %s to the owner's directory: %w", e.Name(), err)
		}
		moved = append(moved, e.Name())
	}
	if len(moved) > 0 {
		log.Info().Str("subject", owner).Str("data_dir", dest).Strs("moved", moved).Msg("Moved single-owner data to the first allowed subject")
	}
	return nil
}
