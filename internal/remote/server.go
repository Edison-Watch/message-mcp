package remote

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/server"
)

// Forms is a tools.FormHost: credential forms mounted on the public router
// under /login/<one-time token>. The token in the path is the only key, so
// these pages are not behind OAuth (the browser opening them has no token).
type Forms struct {
	origin string
	mu     sync.Mutex
	routes map[string]http.Handler
}

func NewForms(publicURL string) *Forms {
	return &Forms{origin: publicURL, routes: map[string]http.Handler{}}
}

func (f *Forms) Origin() string { return f.origin }

func (f *Forms) Mount(path string, h http.Handler) func() {
	f.mu.Lock()
	f.routes[path] = h
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		delete(f.routes, path)
		f.mu.Unlock()
	}
}

func (f *Forms) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A page owns its path and the paths under it (/login/<token>/frame, ...).
	path := r.URL.Path
	if rest, ok := strings.CutPrefix(path, "/login/"); ok {
		if token, _, found := strings.Cut(rest, "/"); found {
			path = "/login/" + token
		}
	}
	f.mu.Lock()
	h := f.routes[path]
	f.mu.Unlock()
	if h == nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "This login link is closed or never existed.", http.StatusNotFound)
		return
	}
	h.ServeHTTP(w, r)
}

// ErrUserLimit is returned by an MCPFor when the server has no room for a new
// user; the caller gets a 503 that says so.
var ErrUserLimit = errors.New("this server has reached its user limit (MESSAGE_MCP_MAX_USERS)")

// MCPFor returns the MCP server that serves an authenticated subject. Each
// user gets their own server, so MCP sessions and data never cross users.
type MCPFor func(ctx context.Context, subject string) (*server.MCPServer, error)

// Handler builds the public router: /mcp (JWT-protected), resource metadata
// (oauth mode only), login forms and a health check.
func Handler(mcpFor MCPFor, auth *Authenticator, forms *Forms) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/mcp", auth.Middleware(perSubject(mcpFor)))
	if auth.Mode() == ModeOAuth {
		meta := auth.MetadataHandler()
		// RFC 9728: clients may query the root form or the path-suffixed form.
		mux.Handle("GET /.well-known/oauth-protected-resource", meta)
		mux.Handle("GET /.well-known/oauth-protected-resource/mcp", meta)
	}
	mux.Handle("/login/", forms)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	return mux
}

// perSubject sends each request to the Streamable HTTP transport of the
// caller's own MCP server, creating the transport on the caller's first call.
func perSubject(mcpFor MCPFor) http.Handler {
	var mu sync.Mutex
	streams := map[string]http.Handler{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sub := Subject(r.Context())
		mu.Lock()
		stream := streams[sub]
		mu.Unlock()
		if stream == nil {
			s, err := mcpFor(r.Context(), sub)
			if errors.Is(err, ErrUserLimit) {
				http.Error(w, err.Error(), http.StatusServiceUnavailable)
				return
			} else if err != nil {
				http.Error(w, "your message accounts could not be opened; try again shortly", http.StatusServiceUnavailable)
				return
			}
			mu.Lock()
			if stream = streams[sub]; stream == nil {
				stream = server.NewStreamableHTTPServer(s, server.WithEndpointPath("/mcp"), server.WithHeartbeatInterval(25*time.Second))
				streams[sub] = stream
			}
			mu.Unlock()
		}
		stream.ServeHTTP(w, r)
	})
}

// Serve runs the HTTP server until ctx is cancelled.
func Serve(ctx context.Context, addr string, h http.Handler) error {
	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 15 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
