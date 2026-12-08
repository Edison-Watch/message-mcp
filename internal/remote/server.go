package remote

import (
	"context"
	"errors"
	"net/http"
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
	f.mu.Lock()
	h := f.routes[r.URL.Path]
	f.mu.Unlock()
	if h == nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "This login link is closed or never existed.", http.StatusNotFound)
		return
	}
	h.ServeHTTP(w, r)
}

// Handler builds the public router: /mcp (JWT-protected), resource metadata
// (oauth mode only), login forms and a health check.
func Handler(mcp *server.MCPServer, auth *Authenticator, forms *Forms) http.Handler {
	mux := http.NewServeMux()
	stream := server.NewStreamableHTTPServer(mcp, server.WithEndpointPath("/mcp"), server.WithHeartbeatInterval(25*time.Second))
	mux.Handle("/mcp", auth.Middleware(stream))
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
