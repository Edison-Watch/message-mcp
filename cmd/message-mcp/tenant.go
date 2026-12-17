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
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/server"
	"github.com/rs/zerolog"

	"github.com/Edison-Watch/message-mcp/internal/app"
	"github.com/Edison-Watch/message-mcp/internal/networks"
	"github.com/Edison-Watch/message-mcp/internal/policy"
	"github.com/Edison-Watch/message-mcp/internal/remote"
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
	nets   []*tools.Net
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

	proxy, err := tools.NewProxyRoute(dir)
	if err != nil {
		return nil, fmt.Errorf("proxy: %w", err)
	}
	if proxy.NeedsCountry() {
		// Never the URL: it holds the proxy's password.
		log.Info().Str("country", proxy.Country()).Str("proxy_session", proxy.Session()).Msg("User's proxy")
	}

	var nets []*tools.Net
	for _, def := range o.defs {
		n, err := app.StartNetwork(ctx, def, dir, o.box, proxy, log)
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
	t.SetProxyRoute(proxy)
	if o.forms != nil {
		t.SetRemote(o.forms) // before Register: tool descriptions differ in remote mode
	}
	t.Register(s)
	log.Info().Int("networks", len(nets)).Msg("Accounts opened")
	return &tenant{server: s, nets: nets, stop: stop}, nil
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
	ctx      context.Context
	root     string
	opts     tenantOpts
	log      zerolog.Logger
	maxUsers int // users with a data directory; 0 means no limit

	mu    sync.Mutex
	bySub map[string]*tenantEntry
}

type tenantEntry struct {
	ready chan struct{}
	t     *tenant
	err   error
}

func newTenants(ctx context.Context, root string, o tenantOpts, maxUsers int, log zerolog.Logger) *tenants {
	return &tenants{ctx: ctx, root: root, opts: o, maxUsers: maxUsers, log: log, bySub: map[string]*tenantEntry{}}
}

// subjectFile, in each user's directory, holds the subject the directory
// belongs to, so the server can reopen every user after a restart.
const subjectFile = "subject"

// claimDir creates a new user's directory, unless the user limit is reached.
// Called with ts.mu held, so two new users cannot both take the last place.
func (ts *tenants) claimDir(subject string) error {
	dir := userDir(ts.root, subject)
	if _, err := os.Stat(dir); err == nil {
		return writeSubject(dir, subject) // also backfills directories from before the file existed
	}
	if ts.maxUsers > 0 {
		if entries, _ := os.ReadDir(filepath.Dir(dir)); len(entries) >= ts.maxUsers {
			return remote.ErrUserLimit
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeSubject(dir, subject)
}

func writeSubject(dir, subject string) error {
	return os.WriteFile(filepath.Join(dir, subjectFile), []byte(subject), 0o600)
}

// get returns the subject's instance, starting it if needed. Concurrent
// first calls wait for one start; a failed start is retried on the next call.
func (ts *tenants) get(ctx context.Context, subject string) (*tenant, error) {
	ts.mu.Lock()
	e := ts.bySub[subject]
	if e == nil {
		if err := ts.claimDir(subject); err != nil {
			ts.mu.Unlock()
			if !errors.Is(err, remote.ErrUserLimit) {
				ts.log.Err(err).Msg("Could not create a user's data directory")
			} else {
				ts.log.Warn().Str("subject", subject).Int("max_users", ts.maxUsers).Msg("Refused a new user: the user limit is reached")
			}
			return nil, err
		}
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

// resume reopens, in the background, every user who has a data directory,
// so their accounts receive messages before their next call. With an
// allowlist, only listed users are reopened.
func (ts *tenants) resume(allowed []string) {
	dirs, _ := filepath.Glob(filepath.Join(ts.root, "users", "*", subjectFile))
	for _, f := range dirs {
		raw, err := os.ReadFile(f)
		sub := string(raw)
		if err != nil || sub == "" || userDir(ts.root, sub) != filepath.Dir(f) {
			continue
		}
		if len(allowed) > 0 && !slices.Contains(allowed, sub) {
			continue
		}
		go func() { _, _ = ts.get(ts.ctx, sub) }()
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
// subject was the single owner. Later runs find nothing left to move. With
// such data and no owner to give it to, it refuses rather than guess.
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
		if owner == "" {
			return fmt.Errorf("found data from a single-owner server (%s) in %s: set MESSAGE_MCP_ALLOWED_SUBJECTS to the previous owner's user ID for one start so it moves to them, then remove it", e.Name(), root)
		}
		if err := os.MkdirAll(dest, 0o700); err != nil {
			return err
		}
		to := filepath.Join(dest, e.Name())
		if _, err := os.Lstat(to); err == nil {
			// Starting anyway would hide the old data from its owner.
			return fmt.Errorf("cannot move %s to the owner's directory %s: it already has one; move or remove one of them by hand", e.Name(), dest)
		}
		if err := os.Rename(filepath.Join(root, e.Name()), to); err != nil {
			return fmt.Errorf("move %s to the owner's directory: %w", e.Name(), err)
		}
		moved = append(moved, e.Name())
	}
	if len(moved) > 0 {
		if err := writeSubject(dest, owner); err != nil {
			return err
		}
		log.Info().Str("subject", owner).Str("data_dir", dest).Strs("moved", moved).Msg("Moved single-owner data to the first allowed subject")
	}
	return nil
}
