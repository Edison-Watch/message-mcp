package tools

import (
	"context"
	"crypto/rand"
	"errors"
	"html/template"
	"mime"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"maunium.net/go/mautrix/bridgev2"
)

const cookieFormLifetime = 10 * time.Minute

var cookiePage = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><title>Link {{.Network}}</title>
<h1>Link {{.Network}}</h1>
<p>Sign in at {{.Params.URL}} in another tab. Use your browser's developer tools to copy the listed values into this local form.</p>
<form method="post" autocomplete="off">
{{range .Params.Fields}}<p><label>{{.ID}} <input type="password" name="{{.ID}}" {{if .Required}}required{{end}}></label>
{{range .Sources}}<small>{{.Type}} {{.Name}} {{.CookieDomain}}</small>{{end}}</p>{{end}}
<button type="submit">Link account</button></form></html>`))

type cookieForm struct {
	url  string
	step *bridgev2.LoginStep
	ctx  context.Context
}

// result creates one short-lived form per cookie step, including steps reached
// after Start. Repeated status polls return the same link.
func (ls *loginSession) result(exportDir string) (*mcp.CallToolResult, error) {
	ls.mu.Lock()
	step, err := ls.step, ls.err
	if err != nil || step == nil || step.Type != bridgev2.LoginStepTypeCookies {
		ls.mu.Unlock()
		return stepResult(ls.net.ID, step, err, exportDir)
	}
	defer ls.mu.Unlock()
	if ls.form == nil || ls.form.step != step {
		form, err := ls.openCookieForm(step)
		if err != nil {
			return errResult("could not open local login form; restart account linking")
		}
		ls.form = form
	}
	if ls.form.ctx.Err() != nil {
		return errResult("local login form expired; restart account linking")
	}
	desc := describeStep(ls.net.ID, step, nil)
	desc["login_url"] = ls.form.url
	return jsonResult(desc)
}

func (ls *loginSession) openCookieForm(step *bridgev2.LoginStep) (*cookieForm, error) {
	proc, ok := ls.proc.(bridgev2.LoginProcessCookies)
	if !ok || step.CookiesParams == nil {
		return nil, errors.New("connector has no cookie login")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithTimeout(ls.ctx, cookieFormLifetime)
	host := listener.Addr().String()
	path := "/" + rand.Text()
	form := &cookieForm{url: "http://" + host + path, step: step, ctx: ctx}
	var submitted atomic.Bool
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		if r.Host != host || r.URL.Path != path || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		if ctx.Err() != nil || submitted.Load() {
			http.Error(w, "This login link is closed.", http.StatusGone)
			return
		}
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_ = cookiePage.Execute(w, struct {
				Network string
				Params  *bridgev2.LoginCookiesParams
			}{ls.net.Name, step.CookiesParams})
		case http.MethodPost:
			if r.Header.Get("Origin") != "http://"+host {
				http.Error(w, "Invalid origin.", http.StatusForbidden)
				return
			}
			kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if kind != "application/x-www-form-urlencoded" {
				http.Error(w, "Expected form data.", http.StatusUnsupportedMediaType)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "Invalid form.", http.StatusBadRequest)
				return
			}
			values := make(map[string]string)
			for _, field := range step.CookiesParams.Fields {
				value := r.PostForm.Get(field.ID)
				if field.Required && value == "" {
					http.Error(w, "A required field is missing.", http.StatusBadRequest)
					return
				}
				if value != "" {
					values[field.ID] = value
				}
			}
			if !submitted.CompareAndSwap(false, true) || ctx.Err() != nil {
				http.Error(w, "This login link is closed.", http.StatusGone)
				return
			}
			defer stop()
			next, err := proc.SubmitCookies(ctx, values)
			if err != nil {
				// Upstream errors may contain the submitted headers.
				ls.set(nil, errors.New("cookie login failed; restart account linking"))
				http.Error(w, "Login failed. Restart account linking.", http.StatusBadRequest)
				return
			}
			ls.set(next, nil)
			ls.advance(ls.ctx)
			_, _ = w.Write([]byte("Submitted. Return to your MCP client to check login status."))
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "Unsupported method.", http.StatusMethodNotAllowed)
		}
	}
	srv := &http.Server{Handler: http.HandlerFunc(handler), ReadTimeout: 15 * time.Second,
		WriteTimeout: cookieFormLifetime, MaxHeaderBytes: 16 << 10}
	srv.SetKeepAlivesEnabled(false)
	context.AfterFunc(ctx, func() { _ = listener.Close() })
	go func() { _ = srv.Serve(listener) }()
	return form, nil
}
