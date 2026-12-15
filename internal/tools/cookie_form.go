package tools

import (
	"context"
	"crypto/rand"
	"errors"
	"html/template"
	"mime"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"maunium.net/go/mautrix/bridgev2"
)

const cookieFormLifetime = 10 * time.Minute
const loginVerificationTimeout = 2 * time.Minute

var cookiePage = template.Must(template.New("login").Funcs(template.FuncMap{"inputType": inputType}).Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><title>Link {{.Network}}</title>
<h1>Link {{.Network}}</h1>
{{if .CookiesParams}}<p>Sign in at {{.CookiesParams.URL}} in another tab. Use your browser's developer tools to copy the listed values into this form. They go only to this message-mcp server.</p>{{else}}<p>{{.Instructions}}</p>{{end}}
<form method="post" autocomplete="off">
{{if .CookiesParams}}{{range .CookiesParams.Fields}}<p><label>{{.ID}} <input type="password" name="{{.ID}}" {{if .Required}}required{{end}}></label>
{{range .Sources}}<small>{{.Type}} {{.Name}} {{.CookieDomain}}</small>{{end}}</p>{{end}}
{{else}}{{range .UserInputParams.Fields}}<p><label>{{.Name}}
{{if .Options}}<select name="{{.ID}}">{{range .Options}}<option value="{{.Value}}">{{.Label}}</option>{{end}}</select>
{{else}}<input type="{{inputType .Type}}" name="{{.ID}}" {{if not .Optional}}required{{end}}>{{end}}</label> {{.Description}}</p>{{end}}{{end}}
<button type="submit">Link account</button></form></html>`))

// FormHost mounts credential forms on a public router (remote mode).
type FormHost interface {
	// Origin is the public scheme://host the forms are served from.
	Origin() string
	// Mount serves h at path until the returned function is called.
	Mount(path string, h http.Handler) (unmount func())
}

type cookieForm struct {
	url       string
	step      *bridgev2.LoginStep
	ctx       context.Context
	submitted atomic.Bool
}

// result creates one short-lived form per credential step, including steps reached
// after Start. Repeated status polls return the same link.
func (ls *loginSession) result(exportDir string) (*mcp.CallToolResult, error) {
	ls.mu.Lock()
	step, err := ls.step, ls.err
	if err != nil || step == nil || !needsLocalForm(step) {
		ls.mu.Unlock()
		return stepResult(ls.net.ID, step, err, exportDir)
	}
	defer ls.mu.Unlock()
	if ls.ctx.Err() != nil {
		return errResult("login was canceled; restart account linking")
	}
	if ls.net.BrowserFlow == "" {
		// Networks without browser sign-in keep the pasted-cookie form.
		if step.CookiesParams != nil && step.CookiesParams.JSRequired {
			next := "This login requires a provider webview. Choose another login flow."
			if ls.net.ID == "twitter" {
				next = "This X login requires a provider webview. Restart account_login_start with network=twitter and flow=cookies."
			}
			return jsonResult(map[string]string{"network": ls.net.ID, "status": "unsupported_step", "next": next})
		}
	}
	var browserErr error
	if step.Type == bridgev2.LoginStepTypeCookies && step.CookiesParams != nil && ls.browser != "" && ls.net.BrowserFlow != "" {
		res, ok, err := ls.browserResult(step)
		if ok || err != nil {
			return res, err
		}
		browserErr = ls.capture.err
	}
	if ls.net.BrowserFlow != "" && !formCanSatisfy(step) {
		next := "This step must run in a browser on the user's computer. Run message-mcp locally (npx @edison-watch/message-mcp) with Chrome, Edge or Brave installed, or restart account_login_start with another flow."
		if browserErr != nil {
			next = "The sign-in window failed (" + browserErr.Error() + "). Restart account_login_start to try again."
		}
		return jsonResult(map[string]string{"network": ls.net.ID, "status": "unsupported_step", "next": next})
	}
	if ls.form == nil || ls.form.step != step {
		form, err := ls.openCookieForm(step)
		if err != nil {
			return errResult("could not open local login form; restart account linking")
		}
		ls.form = form
	}
	if ls.form.submitted.Load() {
		return jsonResult(map[string]string{"network": ls.net.ID, "status": "processing", "next": "Poll account_login_status."})
	}
	if ls.form.ctx.Err() != nil {
		return errResult("local login form expired; restart account linking")
	}
	desc := describeStep(ls.net.ID, step, nil)
	desc["login_url"] = ls.form.url
	if browserErr != nil {
		desc["note"] = "The sign-in window did not finish (" + browserErr.Error() + "), so this manual form is the fallback. Restarting account_login_start opens a new window."
	}
	return jsonResult(desc)
}

func (ls *loginSession) openCookieForm(step *bridgev2.LoginStep) (*cookieForm, error) {
	var submit func(context.Context, map[string]string) (*bridgev2.LoginStep, error)
	required := make(map[string]bool)
	if step.Type == bridgev2.LoginStepTypeCookies {
		proc, ok := ls.proc.(bridgev2.LoginProcessCookies)
		if !ok || step.CookiesParams == nil {
			return nil, errors.New("connector has no cookie login")
		}
		submit = proc.SubmitCookies
		for _, f := range step.CookiesParams.Fields {
			required[f.ID] = f.Required
		}
	} else {
		proc, ok := ls.proc.(bridgev2.LoginProcessUserInput)
		if !ok {
			return nil, errors.New("connector has no user input login")
		}
		submit = proc.SubmitUserInput
		for _, f := range step.UserInputParams.Fields {
			required[f.ID] = !f.Optional
		}
	}
	ctx, stop := context.WithTimeout(ls.ctx, cookieFormLifetime)
	// Locally the form gets its own loopback listener; in remote mode it is
	// mounted on the server's public HTTPS router (see FormHost).
	var listener net.Listener
	var host, origin, path, link string
	if ls.formHost != nil {
		path = "/login/" + rand.Text()
		origin = ls.formHost.Origin()
		link = origin + path
	} else {
		var err error
		if listener, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
			stop()
			return nil, err
		}
		host = listener.Addr().String()
		path = "/" + rand.Text()
		origin = "http://" + host
		link = origin + path
	}
	form := &cookieForm{url: link, step: step, ctx: ctx}
	// unmount is set once the form is on the public router. Calling it right
	// after a submit makes the link single-use without waiting for AfterFunc.
	var unmount atomic.Pointer[func()]

	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		if (listener != nil && r.Host != host) || r.URL.Path != path || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		if ctx.Err() != nil || form.submitted.Load() {
			http.Error(w, "This login link is closed.", http.StatusGone)
			return
		}
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_ = cookiePage.Execute(w, struct {
				Network string
				*bridgev2.LoginStep
			}{ls.net.Name, step})
		case http.MethodPost:
			if r.Header.Get("Origin") != origin {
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
			for id, isRequired := range required {
				value := r.PostForm.Get(id)
				if isRequired && value == "" {
					http.Error(w, "A required field is missing.", http.StatusBadRequest)
					return
				}
				if value != "" {
					values[id] = value
				}
			}
			if ctx.Err() != nil || !form.submitted.CompareAndSwap(false, true) {
				http.Error(w, "This login link is closed.", http.StatusGone)
				return
			}
			stop() // Close admission. Verification has its own budget.
			if u := unmount.Load(); u != nil {
				(*u)()
			}
			err := ls.transition(step, func() (*bridgev2.LoginStep, error) {
				verifyCtx, cancel := context.WithTimeout(ls.ctx, loginVerificationTimeout)
				defer cancel()
				next, err := submit(verifyCtx, values)
				if err != nil {
					// Connector errors may include a submitted credential.
					return nil, errors.New("credential verification failed; restart account linking")
				}
				return next, nil
			})
			if err != nil {
				http.Error(w, "Login failed. Restart account linking.", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte("Submitted. Return to your MCP client to check login status."))
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "Unsupported method.", http.StatusMethodNotAllowed)
		}
	}
	if ls.formHost != nil {
		u := sync.OnceFunc(ls.formHost.Mount(path, http.HandlerFunc(handler)))
		unmount.Store(&u)
		context.AfterFunc(ctx, u)
		return form, nil
	}
	srv := &http.Server{Handler: http.HandlerFunc(handler), ReadTimeout: 15 * time.Second,
		WriteTimeout: cookieFormLifetime, MaxHeaderBytes: 16 << 10}
	srv.SetKeepAlivesEnabled(false)
	context.AfterFunc(ctx, func() { _ = listener.Close() })
	go func() { _ = srv.Serve(listener) }()
	return form, nil
}

// inputType masks everything except plain identifiers such as an email
// address, so the user can check what they typed next to a password.
func inputType(t bridgev2.LoginInputFieldType) string {
	switch t {
	case bridgev2.LoginInputFieldTypeUsername:
		return "text"
	case bridgev2.LoginInputFieldTypePhoneNumber:
		return "tel"
	case bridgev2.LoginInputFieldTypeEmail:
		return "email"
	}
	return "password"
}
