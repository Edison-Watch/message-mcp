package tools

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	qrcode "github.com/skip2/go-qrcode"
	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/browserlogin"
)

// renderPage writes the sign-in page. It sets the brand, so every page has
// it, whichever path built the view.
func renderPage(w http.ResponseWriter, code int, v pageView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	v.Brand, v.Badge, v.Logo = Brand, sealGateBadge, networkLogos[v.NetworkID]
	if v.Account == "" {
		v.Account = v.Network
	}
	_ = loginPageTpl.Execute(w, v)
}

// Brand is the product name the sign-in page shows the user.
const Brand = "SealGate Messages"

const (
	// loginPageLifetime bounds how long one sign-in link stays usable.
	loginPageLifetime = 15 * time.Minute
	// loginVerificationTimeout bounds one submission's check with the network.
	loginVerificationTimeout = 2 * time.Minute
	// loginPageGrace keeps the page up after the login ends, to show the result.
	loginPageGrace = 2 * time.Minute
)

// The sign-in page. One link per login: it renders whatever step the login is
// on (credentials, a 2FA code, a choice, "approve on your phone") and moves to
// the next step on submit, so the user never goes back to the agent mid-login.
var loginPageTpl = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
{{if .Refresh}}<meta http-equiv="refresh" content="3">{{end}}
<title>Connect {{.Network}} · {{.Brand}}</title>
<style>
:root{color-scheme:light dark;--bg:#f3f4f6;--card:#fff;--text:#111827;--muted:#6b7280;--line:#d1d5db;--field:#fff;--soft:#f3f4f6;
--btn:#111827;--btn-text:#fff;--alt:#e5e7eb;--err-bg:#fdecea;--err:#8a1c12;--ok-bg:#e7f6ec;--ok:#14532d;--note-bg:#fef3c7;--note:#78350f;--shadow:#0002}
@media (prefers-color-scheme:dark){:root{--bg:#0b0d12;--card:#161a22;--text:#e5e7eb;--muted:#9ca3af;--line:#374151;--field:#0f131a;--soft:#0f131a;
--btn:#e5e7eb;--btn-text:#111827;--alt:#273042;--err-bg:#3b1512;--err:#fca5a5;--ok-bg:#0f2a1a;--ok:#86efac;--note-bg:#3a2a08;--note:#fcd34d;--shadow:#0008}}
body{font:16px/1.45 system-ui,-apple-system,"Segoe UI",sans-serif;background:var(--bg);color:var(--text);margin:0;padding:24px}
main{max-width:400px;margin:8vh auto;background:var(--card);border-radius:12px;padding:28px;box-shadow:0 1px 3px var(--shadow)}
.logo{position:relative;width:56px;height:56px;margin:0 auto 12px}
.logo svg,.logo>img{display:block;width:56px;height:56px;margin:0}
.logo>img{border-radius:12px}
.logo .badge{position:absolute;right:-7px;bottom:-7px;width:28px;height:28px;border-radius:7px;border:2px solid var(--card);background:#000;margin:0}
.brand{font-size:15px;font-weight:600;color:var(--muted);margin:0 0 4px;text-align:center}
h1{font-size:20px;margin:0 0 20px;text-align:center}
p{margin:0 0 16px;white-space:pre-line}
label{display:block;font-weight:600;margin:0 0 6px}
input,select{display:block;width:100%;box-sizing:border-box;font:inherit;padding:10px 12px;border:1px solid var(--line);border-radius:8px;margin:0 0 4px;background:var(--field);color:var(--text)}
small{display:block;color:var(--muted);margin:0 0 14px}
.field{margin:0 0 14px}
button{width:100%;font:inherit;font-weight:600;padding:11px;border:0;border-radius:8px;background:var(--btn);color:var(--btn-text);cursor:pointer;margin-top:6px}
.alt{background:var(--alt);color:var(--text)}
a.btn{display:block;text-align:center;text-decoration:none;font-weight:600;padding:11px;border-radius:8px;background:var(--card);color:var(--text);border:1px solid var(--line);margin:0 0 16px}
ol{margin:0 0 16px;padding-left:20px}li{margin:0 0 8px}
code{font:13px ui-monospace,monospace;background:var(--soft);padding:1px 4px;border-radius:4px;word-break:break-all}
.err{background:var(--err-bg);color:var(--err);border-radius:8px;padding:10px 12px}
.ok{background:var(--ok-bg);color:var(--ok);border-radius:8px;padding:10px 12px}
.code{font:600 28px ui-monospace,monospace;letter-spacing:4px;text-align:center}
.muted{color:var(--muted);font-size:14px}
.note{background:var(--note-bg);color:var(--note);border-radius:8px;padding:10px 12px;font-size:15px}
img,audio{display:block;max-width:100%;margin:0 auto 14px}
.screen{position:relative;margin:0 -12px 12px}
.addr{font:14px system-ui,-apple-system,sans-serif;color:var(--text);background:var(--soft);border:1px solid var(--line);border-bottom:0;border-radius:8px 8px 0 0;padding:6px 10px;margin:0 -12px;min-height:18px}
.addr+.screen img{border-radius:0 0 8px 8px}
.screen img{width:100%;height:auto;aspect-ratio:{{.ScreenW}}/{{.ScreenH}};border:1px solid var(--line);border-radius:8px;cursor:pointer;touch-action:pan-x;background:#fff;margin:0}
.screen img.typing{outline:2px solid var(--text)}
.screen textarea{position:absolute;left:0;bottom:0;width:1px;height:1px;opacity:0;border:0;padding:0;resize:none}
</style></head><body><main>
<div class="logo">{{if .Logo}}{{.Logo}}<img class="badge" alt="" src="{{.Badge}}">{{else}}<img alt="" src="{{.Badge}}">{{end}}</div>
<p class="brand">{{.Brand}}</p>
<h1>Connect your {{.Network}} account</h1>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
{{if .Done}}<p class="ok">{{.Message}}</p>
{{else if .Failed}}<p>Ask your agent to start signing in again.</p>
{{else}}
{{if .Message}}<p>{{.Message}}</p>{{end}}
{{if .Note}}<p class="note">{{.Note}}</p>{{end}}
{{if .Screen}}{{if .AddressBar}}<div class="addr" id="address"></div>{{end}}<div class="screen"><img id="screen" alt="{{.ScreenAlt}}" src="data:,"><textarea id="kbd" autocapitalize="off" autocomplete="off" spellcheck="false" aria-label="Type into the browser"></textarea></div>
<script src="{{.Script}}"></script>{{end}}
{{if .StartBrowser}}<form method="post"><input type="hidden" name="step" value="{{.Nonce}}"><input type="hidden" name="action" value="browser">
<button type="submit">{{.StartBrowser}}</button></form>{{end}}
{{if .Link}}<a class="btn" href="{{.Link}}" target="_blank" rel="noopener noreferrer">{{.LinkText}}</a>{{end}}
{{if .Steps}}<ol>{{range .Steps}}<li>{{.}}</li>{{end}}</ol>{{end}}
{{range .Attachments}}{{if eq .Kind "audio"}}<audio controls src="{{.Src}}"></audio>{{else}}<img alt="{{.Name}}" src="{{.Src}}">{{end}}{{end}}
{{if .QR}}<img alt="QR code" src="{{.QR}}" width="256" height="256">{{end}}
{{if .Code}}<p class="code">{{.Code}}</p>{{end}}
{{if .Fields}}<form method="post" autocomplete="on">
<input type="hidden" name="step" value="{{.Nonce}}">
{{range .Fields}}<div class="field"><label for="f-{{.ID}}">{{.Label}}</label>
{{if .Options}}<select id="f-{{.ID}}" name="{{.ID}}">{{range .Options}}<option value="{{.Value}}">{{.Label}}</option>{{end}}</select>
{{else}}<input id="f-{{.ID}}" name="{{.ID}}" type="{{.Type}}"{{if .Autocomplete}} autocomplete="{{.Autocomplete}}"{{end}}{{if .InputMode}} inputmode="{{.InputMode}}"{{end}}{{if .Value}} value="{{.Value}}"{{end}}{{if .Placeholder}} placeholder="{{.Placeholder}}"{{end}} autocapitalize="off" spellcheck="false"{{if .Required}} required{{end}}>{{end}}
{{if .Hint}}<small>{{.Hint}}</small>{{end}}</div>
{{end}}<button type="submit">{{.Button}}</button></form>
{{end}}
{{if .CanGoBack}}<form method="post"><input type="hidden" name="step" value="{{.Nonce}}"><input type="hidden" name="action" value="another">
<button type="submit" class="alt">{{.GoBackLabel}}</button></form>{{end}}
{{if .Refresh}}<p class="muted">This page updates by itself.</p>{{end}}
{{end}}
<p class="muted">Your agent never sees your {{.Account}} credentials.</p>
</main></body></html>`))

// FormHost mounts credential forms on a public router (remote mode).
type FormHost interface {
	// Origin is the public scheme://host the forms are served from.
	Origin() string
	// Mount serves h at path until the returned function is called.
	Mount(path string, h http.Handler) (unmount func())
}

// loginPage is the one sign-in link of a login session.
type loginPage struct {
	url       string
	ctx       context.Context
	close     context.CancelFunc
	closeOnce sync.Once
}

// closeSoon takes the page down a little after the login has ended.
func (p *loginPage) closeSoon() {
	p.closeOnce.Do(func() { time.AfterFunc(loginPageGrace, p.close) })
}

// result reports the login to the agent. Once a step needs the user's
// credentials, it opens the sign-in page; from then on every status carries
// the same link, and the user finishes all remaining steps there.
func (ls *loginSession) result(exportDir string) (*mcp.CallToolResult, error) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	step, err := ls.step, ls.err
	// Only isolated windows support automatic capture. Regular tabs use the
	// local form and are never connected to the capture machinery.
	var browserErr error
	if err == nil && step != nil && step.Type == bridgev2.LoginStepTypeCookies && step.CookiesParams != nil && ls.ctx.Err() == nil {
		if ls.browser != "" && ls.net.BrowserFlow != "" {
			res, ok, err := ls.browserResult(step)
			if ok || err != nil {
				return res, err
			}
			browserErr = ls.capture.err
		}
		if formBlocked(ls.net, step) {
			next := "This login requires a provider webview. Choose another login flow."
			if ls.net.BrowserFlow != "" {
				next = "This step must run in a browser on the user's computer. Run message-mcp locally (npx @edison-watch/message-mcp) with Chrome, Edge or Brave installed, or restart account_login_start with another flow."
			}
			if browserErr != nil {
				next = "The sign-in window failed (" + browserErr.Error() + "). Restart account_login_start to try again."
			}
			return jsonResult(map[string]string{"network": ls.net.ID, "status": "unsupported_step", "next": next})
		}
	}
	if ls.page == nil {
		if err != nil || step == nil || !needsLocalForm(step) {
			return stepResult(ls.net.ID, step, err, exportDir, nil)
		}
		if ls.ctx.Err() != nil {
			return errResult("login was canceled; restart account linking")
		}
		page, perr := ls.openPage()
		if perr != nil {
			return errResult("could not open the sign-in page; restart account linking")
		}
		ls.page = page
		// Launch once, after the form is ready. Status polling reuses both.
		if ls.tabBrowser != "" && ls.formHost == nil {
			target := page.url
			if ls.inboxURL != "" {
				target = ls.inboxURL
			}
			go func() {
				err := browserlogin.OpenTab(page.ctx, ls.tabBrowser, target)
				ls.mu.Lock()
				ls.tabOpenErr = err
				ls.mu.Unlock()
			}()
		}
	}
	if ls.verifying {
		return jsonResult(map[string]string{"network": ls.net.ID, "status": "processing", "next": "The network is checking what the user entered. Poll account_login_status."})
	}
	if err != nil || step == nil || step.Type == bridgev2.LoginStepTypeComplete {
		return stepResult(ls.net.ID, step, err, exportDir, nil)
	}
	if ls.page.ctx.Err() != nil {
		return errResult("the sign-in page expired; restart account linking")
	}
	extra := map[string]any{"login_url": ls.page.url}
	if browserErr != nil {
		extra["note"] = "The sign-in window did not finish (" + browserErr.Error() + "), so the sign-in page is the fallback. Restarting account_login_start opens a new window."
	}
	if ls.inboxURL != "" && step.Type == bridgev2.LoginStepTypeCookies {
		extra["browser_url"] = ls.inboxURL
		extra["next"] = "The regular browser tab does not automatically link the account. Give the user login_url to finish linking locally. Never ask for credentials in chat. Poll account_login_status."
		if ls.tabOpenErr != nil {
			extra["note"] = "Could not launch the browser. Open browser_url in your signed-in browser."
		}
	} else if ls.tabBrowser != "" && ls.inboxURL == "" && step.Type != bridgev2.LoginStepTypeDisplayAndWait {
		extra["next"] = "Finish sign-in in the regular browser tab. If it doesn't open, give the user login_url. Keep passwords and codes out of chat. Poll account_login_status."
		if ls.tabOpenErr != nil {
			extra["note"] = "Could not open the browser. Use login_url to finish signing in."
		}
	} else if !needsLocalForm(step) && step.Type == bridgev2.LoginStepTypeUserInput {
		extra["next"] = "The user can answer this on the sign-in page (login_url), or you can ask them and call account_login_submit. Then poll account_login_status."
	} else if step.Type != bridgev2.LoginStepTypeDisplayAndWait {
		extra["next"] = "Give the user login_url (the same link as before, if they already have it). They finish every step there. Poll account_login_status until it is complete."
	}
	return stepResult(ls.net.ID, step, nil, exportDir, extra)
}

// submitter returns how the connector takes values for this step, and which are required.
func (ls *loginSession) submitter(step *bridgev2.LoginStep) (func(context.Context, map[string]string) (*bridgev2.LoginStep, error), map[string]bool, error) {
	required := make(map[string]bool)
	switch step.Type {
	case bridgev2.LoginStepTypeCookies:
		proc, ok := ls.proc.(bridgev2.LoginProcessCookies)
		if !ok || step.CookiesParams == nil || step.CookiesParams.JSRequired {
			return nil, nil, errors.New("connector has no cookie login")
		}
		for _, f := range step.CookiesParams.Fields {
			required[f.ID] = f.Required
		}
		return proc.SubmitCookies, required, nil
	case bridgev2.LoginStepTypeUserInput:
		proc, ok := ls.proc.(bridgev2.LoginProcessUserInput)
		if !ok || step.UserInputParams == nil {
			return nil, nil, errors.New("connector has no user input login")
		}
		for _, f := range step.UserInputParams.Fields {
			required[f.ID] = !f.Optional
		}
		return proc.SubmitUserInput, required, nil
	}
	return nil, nil, errors.New("step takes no input")
}

// safeLoginError keeps the network's user-facing reason (wrong password,
// checkpoint, rate limit, ...) and drops everything else: raw connector
// errors may echo a submitted credential.
func safeLoginError(err error, values map[string]string) error {
	msg := "Sign-in failed"
	var re bridgev2.RespError
	if errors.As(err, &re) && re.Err != "" {
		msg = re.Err
		for _, v := range values {
			if echoes(msg, v) {
				msg = "Sign-in failed"
				break
			}
		}
	}
	return errors.New(msg)
}

// digitsOnly matches a field pattern that accepts only digits, such as
// ^[0-9]{6}$ or \d+.
var digitsOnly = regexp.MustCompile(`^\^?(\[0-9\]|\\d)(\{\d+(,\d*)?\}|[+*])?\$?$`)

// echoes says whether msg quotes v. A short value (a PIN, a code) counts only
// as a whole word, so "1" does not match "Try again in 10 minutes".
func echoes(msg, v string) bool {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return false
	case len(v) >= 4:
		return strings.Contains(msg, v)
	}
	return regexp.MustCompile(`(^|[^\pL\pN])` + regexp.QuoteMeta(v) + `($|[^\pL\pN])`).MatchString(msg)
}

func (ls *loginSession) openPage() (*loginPage, error) {
	ctx, cancel := context.WithTimeout(ls.ctx, loginPageLifetime)
	// Locally the page gets its own loopback listener; in remote mode it is
	// mounted on the server's public HTTPS router (see FormHost).
	var listener net.Listener
	var host, origin, path string
	if ls.formHost != nil {
		path = "/login/" + rand.Text()
		origin = ls.formHost.Origin()
	} else {
		var err error
		if listener, err = net.Listen("tcp4", "127.0.0.1:0"); err != nil {
			cancel()
			return nil, err
		}
		host = listener.Addr().String()
		path = "/" + rand.Text()
		origin = "http://" + host
	}
	page := &loginPage{url: origin + path, ctx: ctx, close: cancel}

	render := renderPage
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", pageCSP)
		if listener != nil && r.Host != host {
			http.NotFound(w, r)
			return
		}
		if page.ctx.Err() != nil {
			http.Error(w, "This sign-in link is closed. Ask your agent to start again.", http.StatusGone)
			return
		}
		if sub, ok := strings.CutPrefix(r.URL.Path, path); ok && strings.HasPrefix(sub, "/") {
			ls.mu.Lock()
			b := ls.cloud
			ls.mu.Unlock()
			serveBrowser(w, r, b, origin, sub)
			return
		}
		if r.URL.Path != path || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			ls.mu.Lock()
			v := ls.view()
			ls.mu.Unlock()
			if v.Done || v.Failed {
				page.closeSoon()
			}
			if v.Screen {
				v.Script = path + "/viewer.js"
				w.Header().Set("Content-Security-Policy", viewerCSP)
			}
			render(w, http.StatusOK, v)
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
			ls.mu.Lock()
			step, nonce := ls.step, ls.nonce
			if ls.err != nil || step == nil || step.Type == bridgev2.LoginStepTypeComplete {
				ls.mu.Unlock()
				http.Error(w, "This sign-in has ended.", http.StatusGone)
				return
			}
			// The nonce ties a submission to the step it was rendered for, so a
			// stale tab or a double click cannot feed one step's values to the
			// next. Such a submission is dropped and the browser shown the page
			// as it is now ("Checking…", or the next step): an error here would
			// replace the response to the first click, which the user needs.
			if ls.verifying || r.PostForm.Get("step") != nonce {
				ls.mu.Unlock()
				http.Redirect(w, r, path, http.StatusSeeOther)
				return
			}
			if r.PostForm.Get("action") == "browser" {
				f, isProvider := redirectField(step)
				var err error
				switch {
				case isProvider && cloudBrowserAvailable():
					err = ls.startBrowser(page.ctx, step, f)
				case ls.siteStep(step):
					err = ls.startSiteBrowser(page.ctx, step)
				default:
					ls.mu.Unlock()
					http.Error(w, "This step has no browser.", http.StatusConflict)
					return
				}
				if err != nil {
					ls.logError("Could not start the browser on the server", err)
					ls.notice = "Could not start the browser on the server. Try again in a moment."
				}
				ls.mu.Unlock()
				http.Redirect(w, r, path, http.StatusSeeOther)
				return
			}
			if r.PostForm.Get("action") == "another" {
				if !ls.canTryAnotherWay(step) {
					ls.mu.Unlock()
					http.Error(w, "This step has no other way.", http.StatusConflict)
					return
				}
				ls.verifying, ls.notice = true, ""
				ls.stopBrowser()
				ls.mu.Unlock()
				err := ls.tryAnotherWay(step)
				ls.mu.Lock()
				ls.verifying = false
				ls.mu.Unlock()
				if err != nil && !errors.Is(err, errStepChanged) {
					ls.logFailure("The sign-in was canceled", err, nil)
					page.closeSoon()
					render(w, http.StatusBadRequest, pageView{Network: ls.net.Name, NetworkID: ls.net.ID, Account: ls.net.AccountName, Failed: true, Error: "This sign-in was canceled."})
					return
				}
				http.Redirect(w, r, path, http.StatusSeeOther)
				return
			}
			submit, required, err := ls.submitter(step)
			if err != nil {
				ls.mu.Unlock()
				http.Error(w, "This step takes no input here.", http.StatusConflict)
				return
			}
			values := make(map[string]string)
			for id, isRequired := range required {
				value := r.PostForm.Get(id)
				if isRequired && value == "" {
					ls.mu.Unlock()
					http.Error(w, "A required field is missing.", http.StatusBadRequest)
					return
				}
				if value != "" {
					values[id] = value
				}
			}
			var landed *url.URL
			if f, ok := redirectField(step); ok {
				link, back, perr := redirectFromPaste(f, values[f.ID])
				if perr != nil {
					// A bad paste is the user's to fix; the login stays on this step.
					v := ls.view()
					v.Error = perr.Error()
					ls.mu.Unlock()
					render(w, http.StatusBadRequest, v)
					return
				}
				values[f.ID], landed = link, back
			}
			ls.verifying, ls.notice = true, ""
			ls.stopBrowser()
			ls.mu.Unlock()
			err = ls.runSubmit(step, submit, values, landed)
			ls.mu.Lock()
			v := ls.view()
			ls.mu.Unlock()
			if err != nil {
				if !v.Failed { // the login was canceled or moved on under us
					v = pageView{Network: ls.net.Name, NetworkID: ls.net.ID, Account: ls.net.AccountName, Failed: true, Error: "This sign-in was canceled."}
				}
				page.closeSoon()
				render(w, http.StatusBadRequest, v)
				return
			}
			http.Redirect(w, r, path, http.StatusSeeOther)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "Unsupported method.", http.StatusMethodNotAllowed)
		}
	}
	if ls.formHost != nil {
		unmount := ls.formHost.Mount(path, http.HandlerFunc(handler))
		context.AfterFunc(ctx, unmount)
		return page, nil
	}
	srv := &http.Server{Handler: http.HandlerFunc(handler), ReadTimeout: 15 * time.Second,
		WriteTimeout: loginPageLifetime, MaxHeaderBytes: 16 << 10}
	srv.SetKeepAlivesEnabled(false)
	context.AfterFunc(ctx, func() { _ = listener.Close() })
	go func() { _ = srv.Serve(listener) }()
	return page, nil
}

const (
	pageCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; media-src data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
	// The cloud browser viewer runs a script and fetches frames from the page's own server.
	viewerCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src data: blob:; script-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
)

// runSubmit sends a step's values to the network. The caller has set
// ls.verifying; runSubmit clears it. landed, if set, is the Facebook address
// Google returned to, which must first be turned into the fb:// link.
func (ls *loginSession) runSubmit(step *bridgev2.LoginStep, submit func(context.Context, map[string]string) (*bridgev2.LoginStep, error), values map[string]string, landed *url.URL) error {
	var cause error // the network's own error, for the log
	err := ls.transition(step, func() (*bridgev2.LoginStep, error) {
		verifyCtx, cancel := context.WithTimeout(ls.ctx, loginVerificationTimeout)
		defer cancel()
		if landed != nil {
			f, _ := redirectField(step)
			link, err := resolveOAuthReturn(verifyCtx, landed)
			if err != nil {
				// Not the network's verdict: stay on this step so the user can retry.
				ls.logError("Could not follow the return from the sign-in provider", err)
				ls.mu.Lock()
				ls.notice = err.Error()
				ls.mu.Unlock()
				return step, nil
			}
			values[f.ID] = link
		}
		next, err := submit(verifyCtx, values)
		if err != nil {
			cause = err
			return nil, safeLoginError(err, values)
		}
		return next, nil
	})
	if err == nil {
		ls.leaveProviderStep()
	}
	// The page shows safeLoginError's short text; the log gets the cause,
	// with what the user typed scrubbed out.
	if err != nil && cause != nil {
		ls.logFailure("The sign-in failed", cause, values)
	} else {
		ls.logFailure("The sign-in failed", err, values)
	}
	ls.mu.Lock()
	ls.verifying = false
	ls.mu.Unlock()
	return err
}

// startBrowser opens the provider in a cloud browser for a provider step.
// When the provider sends the browser back, the step is submitted from here.
// Caller holds ls.mu.
func (ls *loginSession) startBrowser(ctx context.Context, step *bridgev2.LoginStep, f bridgev2.LoginCookieField) error {
	ls.stopBrowser()
	ls.notice = ""
	returned := make(chan string, 1)
	b, err := startCloudBrowser(ctx, browserOptions{
		start:         step.CookiesParams.URL,
		allow:         providerPageAllowed,
		allowResource: providerResourceAllowed,
		catch:         providerError,
		watch:         providerWatched,
		link:          fbContinueLink,
		onResult:      func(result string) { returned <- result },
	})
	if err != nil {
		return err
	}
	ls.cloud = b
	go func() {
		select {
		case result := <-returned:
			ls.browserReturned(b, step, f, result)
		case <-b.ctx.Done():
		}
	}()
	return nil
}

// browserReturned finishes a provider step with what the cloud browser
// came back with: the app link, or the provider's error address.
func (ls *loginSession) browserReturned(b *cloudBrowser, step *bridgev2.LoginStep, f bridgev2.LoginCookieField, result string) {
	ls.mu.Lock()
	if ls.cloud != b || ls.step != step || ls.err != nil || ls.verifying {
		ls.mu.Unlock()
		return
	}
	submit, _, err := ls.submitter(step)
	if err != nil {
		ls.stopBrowser()
		ls.mu.Unlock()
		return
	}
	ls.verifying, ls.notice = true, ""
	// The viewer sees the browser end and reloads into "Checking with ...".
	ls.stopBrowser()
	ls.mu.Unlock()
	_ = ls.runSubmit(step, submit, map[string]string{f.ID: result}, nil)
}

// The cloud browser may open Google sign-in pages and stops at Facebook's
// return address. Variables so tests can use a local server.
var (
	providerPageAllowed     = googleSignInPage
	providerResourceAllowed = providerResource
	providerError           = metaOAuthError
	providerWatched         = isFacebookPage
)

// stopBrowser ends the cloud browser, if one runs. Caller holds ls.mu.
func (ls *loginSession) stopBrowser() {
	if ls.cloud != nil {
		ls.cloud.stop()
		ls.cloud = nil
	}
}

type pageView struct {
	Network     string
	Message     string
	Error       string
	Nonce       string
	Fields      []fieldView
	Button      string
	Attachments []attachmentView
	QR          template.URL
	Code        string
	Refresh     bool
	CanGoBack   bool // the network offers "try another way" on this step
	GoBackLabel string
	Link        string // a provider page the user opens in a new tab
	LinkText    string
	Steps       []string
	// The cloud browser: StartBrowser labels the button that opens it, and
	// Screen shows it.
	StartBrowser     string
	Screen           bool
	AddressBar       bool          // show the site the browser is on above the screen
	Note             string        // the network's PageNote
	NetworkID        string        // picks the logo
	Account          string        // what the user's credentials are for; render defaults it to Network
	Brand            string        // the product name; render sets it
	Logo             template.HTML // the network's logo; render sets it
	Badge            template.URL  // SealGate's mark; render sets it
	ScreenAlt        string
	ScreenW, ScreenH int
	Script           string
	Done             bool
	Failed           bool
}

type fieldView struct {
	ID, Label, Hint, Type, Autocomplete, InputMode, Value, Placeholder string
	Required                                                           bool
	Options                                                            []optionView
}

type optionView struct{ Value, Label string }

type attachmentView struct {
	Kind, Name string
	Src        template.URL
}

// view renders the session's current state for the sign-in page. Caller holds ls.mu.
func (ls *loginSession) view() pageView {
	v := pageView{Network: ls.net.Name, NetworkID: ls.net.ID, Account: ls.net.AccountName, Nonce: ls.nonce, Button: "Continue", GoBackLabel: "Try another way", Error: ls.notice,
		ScreenW: browserWidth, ScreenH: browserHeight, Note: ls.net.PageNote}
	step := ls.step
	if ls.err == nil && !ls.verifying {
		v.CanGoBack = ls.canTryAnotherWay(step)
	}
	if field, ok := redirectField(step); ok && ls.err == nil && !ls.verifying {
		return ls.redirectView(v, step, field)
	}
	if ls.siteStep(step) && ls.err == nil && !ls.verifying {
		return ls.siteView(v, step)
	}
	switch {
	case ls.err != nil:
		v.Failed, v.Error = true, ls.err.Error()
	case ls.verifying:
		v.Message, v.Refresh = "Checking with "+ls.account()+"…", true
	case step == nil:
		v.Message, v.Refresh = "Starting…", true
	case step.Type == bridgev2.LoginStepTypeComplete:
		v.Done, v.Message = true, "Your account is linked. You can close this tab and go back to your agent."
		if step.CompleteParams != nil && step.CompleteParams.UserLogin != nil && step.CompleteParams.UserLogin.RemoteName != "" {
			v.Message = "Linked as " + step.CompleteParams.UserLogin.RemoteName + ". You can close this tab and go back to your agent."
		}
	case step.Type == bridgev2.LoginStepTypeCookies && step.CookiesParams != nil && !step.CookiesParams.JSRequired:
		v.Message = fmt.Sprintf("Sign in at %s in another tab. Use your browser's developer tools to copy the values below from its cookies.", step.CookiesParams.URL)
		v.Button = "Link account"
		for _, f := range step.CookiesParams.Fields {
			var hints []string
			for _, s := range f.Sources {
				hints = append(hints, strings.TrimSpace(fmt.Sprintf("%s %s %s", s.Type, s.Name, s.CookieDomain)))
			}
			v.Fields = append(v.Fields, fieldView{ID: f.ID, Label: f.ID, Type: "password", Autocomplete: "off",
				Required: f.Required, Hint: strings.Join(hints, "; ")})
		}
	case step.Type == bridgev2.LoginStepTypeUserInput && step.UserInputParams != nil:
		v.Message = fmt.Sprint(step.Instructions)
		if rest, hid := hideInstructions(v.Message, ls.net.HiddenInstructions); hid {
			v.Message = ""
			if rest != "" && v.Error == "" {
				v.Error = rest
			}
		}
		for _, a := range step.UserInputParams.Attachments {
			if av, ok := attachmentFor(a); ok {
				v.Attachments = append(v.Attachments, av)
			}
		}
		for _, f := range step.UserInputParams.Fields {
			fv := fieldFor(f)
			if label := ls.net.FieldLabels[f.ID]; label != "" {
				fv.Label = label
			}
			if hint := ls.net.FieldHints[f.ID]; hint != "" {
				fv.Hint = hint
			}
			if slices.Contains(ls.net.NoteHiddenFor, f.ID) {
				v.Note = ""
			}
			v.Fields = append(v.Fields, fv)
			if f.Type == bridgev2.LoginInputFieldType2FACode {
				v.GoBackLabel = "Didn't get a code? Try another way"
			}
		}
	case step.Type == bridgev2.LoginStepTypeDisplayAndWait && step.DisplayAndWaitParams != nil:
		v.Message, v.Refresh = fmt.Sprint(step.Instructions), true
		p := step.DisplayAndWaitParams
		switch p.Type {
		case bridgev2.LoginDisplayTypeQR:
			if png, err := qrcode.Encode(p.Data, qrcode.Medium, 256); err == nil {
				v.QR = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(png))
			}
		case bridgev2.LoginDisplayTypeCode:
			v.Code = p.Data
		}
		if v.Message == "" {
			v.Message = "Waiting for you to confirm in the " + ls.net.Name + " app…"
		}
	default:
		v.Failed, v.Error = true, "This sign-in step can't be completed here. Ask your agent to try another sign-in method."
	}
	return v
}

// account names what the user signs in with: the network's AccountName, or
// its name.
func (ls *loginSession) account() string {
	if ls.net.AccountName != "" {
		return ls.net.AccountName
	}
	return ls.net.Name
}

// hideInstructions removes the hidden sentences from a step's instructions.
// hid says whether any was there; rest is what is left, trimmed.
func hideInstructions(instructions string, hidden []string) (rest string, hid bool) {
	rest = instructions
	for _, h := range hidden {
		if h != "" && strings.Contains(rest, h) {
			rest, hid = strings.Replace(rest, h, "", 1), true
		}
	}
	rest = strings.TrimSpace(rest)
	if strings.HasSuffix(rest, "..") { // "{error}. " after an error that ended in a full stop
		rest = rest[:len(rest)-1]
	}
	return rest, hid
}

func fieldFor(f bridgev2.LoginInputDataField) fieldView {
	fv := fieldView{ID: f.ID, Label: fmt.Sprint(f.Name), Hint: fmt.Sprint(f.Description),
		Placeholder: fmt.Sprint(f.Placeholder), Required: !f.Optional, Type: inputType(f.Type)}
	if fv.Label == "" {
		fv.Label = f.ID
	}
	secret := false
	switch f.Type {
	case bridgev2.LoginInputFieldTypeUsername:
		fv.Autocomplete = "username"
	case bridgev2.LoginInputFieldTypeEmail:
		fv.Type, fv.Autocomplete = "email", "username"
	case bridgev2.LoginInputFieldTypePhoneNumber:
		fv.Type, fv.Autocomplete = "tel", "tel"
	case bridgev2.LoginInputFieldTypePassword:
		fv.Type, fv.Autocomplete, secret = "password", "current-password", true
	case bridgev2.LoginInputFieldTypeToken:
		fv.Type, fv.Autocomplete, secret = "password", "off", true
	case bridgev2.LoginInputFieldType2FACode:
		// A one-time code shows as typed, so the user can check it.
		fv.Type, fv.Autocomplete, fv.InputMode, secret = "text", "one-time-code", "numeric", true
	case bridgev2.LoginInputFieldTypeCaptchaCode:
		fv.Type, fv.Autocomplete = "text", "off"
	case bridgev2.LoginInputFieldTypeURL:
		fv.Type = "url"
	default:
		// No declared type: masked (inputType), and never prefilled.
		secret = fv.Type == "password"
	}
	if f.Type == bridgev2.LoginInputFieldTypePassword && f.MaxLength > 0 && f.MaxLength <= 8 {
		// A short PIN (Messenger's secure storage PIN), not the account
		// password: the browser must not fill in a saved password here.
		// Password managers ignore "off" on password inputs, but not
		// "new-password".
		fv.Autocomplete = "new-password"
		if digitsOnly.MatchString(f.Pattern) {
			fv.InputMode = "numeric"
		}
	}
	if !secret {
		fv.Value = f.DefaultValue
	}
	rec := recommendedOption(f)
	for _, o := range f.Options {
		label := fmt.Sprint(o.Label)
		if label == "" {
			label = o.Value
		}
		ov := optionView{Value: o.Value, Label: label}
		if o.Value == rec {
			// First in the list is what the browser preselects.
			ov.Label += " (recommended)"
			fv.Options = append([]optionView{ov}, fv.Options...)
			continue
		}
		fv.Options = append(fv.Options, ov)
	}
	return fv
}

// recommendedChoices are the verification methods we steer users to, in order.
// Approving on a device that is already signed in needs no code to arrive,
// which is the step that most often fails (SMS and WhatsApp codes from Meta).
var recommendedChoices = []string{"another device"}

// recommendedOption returns the value of the option to preselect, or "".
func recommendedOption(f bridgev2.LoginInputDataField) string {
	for _, want := range recommendedChoices {
		for _, o := range f.Options {
			if strings.Contains(strings.ToLower(o.Value+" "+fmt.Sprint(o.Label)), want) {
				return o.Value
			}
		}
	}
	return ""
}

// leaveProviderStep steers away from a provider-window step the first time
// the network jumps to one (Meta goes straight to "Verify with Google" for
// some accounts): it takes "try another way" once, so the user gets the list
// of methods with approving on another device preselected. If the network
// insists, the provider step stays and says so.
func (ls *loginSession) leaveProviderStep() {
	ls.mu.Lock()
	step := ls.step
	_, isProvider := redirectField(step)
	if ls.err != nil || !isProvider || ls.skippedProvider || !ls.canTryAnotherWay(step) {
		ls.mu.Unlock()
		return
	}
	ls.skippedProvider = true
	ls.mu.Unlock()
	if err := ls.tryAnotherWay(step); err != nil {
		return
	}
	ls.mu.Lock()
	if ls.step == step && ls.notice != "" {
		// Refused: asking again would only be refused again.
		ls.notice, ls.providerRequired = "", true
	}
	ls.mu.Unlock()
}

// redirectField finds the field of a step that is finished in a provider
// window rather than with cookies: the provider sends the browser to a link
// (for Meta's "Verify with Google", fb://auth-platform-continue/...) that an
// app's webview would catch. A plain browser cannot open it, so the user
// pastes it into the page. The field's RequestURLRegex says what it looks like.
func redirectField(step *bridgev2.LoginStep) (bridgev2.LoginCookieField, bool) {
	if step == nil || step.Type != bridgev2.LoginStepTypeCookies || step.CookiesParams == nil || len(step.CookiesParams.Fields) != 1 {
		return bridgev2.LoginCookieField{}, false
	}
	f := step.CookiesParams.Fields[0]
	for _, src := range f.Sources {
		if src.Type == bridgev2.LoginCookieTypeRedirectURL && src.RequestURLRegex != "" {
			return f, true
		}
	}
	return bridgev2.LoginCookieField{}, false
}

func redirectPattern(f bridgev2.LoginCookieField) string {
	for _, src := range f.Sources {
		if src.Type == bridgev2.LoginCookieTypeRedirectURL && src.RequestURLRegex != "" {
			return src.RequestURLRegex
		}
	}
	return ""
}

// redirectPrefix is the literal start of the link, for instructions ("fb://auth-platform-continue/").
func redirectPrefix(f bridgev2.LoginCookieField) string {
	re, err := regexp.Compile(strings.TrimPrefix(redirectPattern(f), "^"))
	if err != nil {
		return ""
	}
	prefix, _ := re.LiteralPrefix()
	return prefix
}

// redirectView renders a provider-window step: open the provider, then paste
// the address the browser ended up on (or the app link, if it shows one).
func (ls *loginSession) redirectView(v pageView, step *bridgev2.LoginStep, f bridgev2.LoginCookieField) pageView {
	provider := "the sign-in provider"
	if strings.Contains(strings.ToLower(step.StepID), "google") || strings.Contains(step.CookiesParams.URL, "accounts.google.com") {
		provider = "Google"
	}
	v.Message = ls.account() + " wants you to confirm it's you with " + provider + "."
	if ls.providerRequired {
		v.Message = ls.account() + " asks this account to confirm it's you with " + provider + "."
		v.CanGoBack = false
	}
	if instr := fmt.Sprint(step.Instructions); strings.Contains(instr, ". ") {
		// The network's retry message, e.g. "Google verification failed. Sign in with ...".
		v.Error = strings.TrimSpace(strings.SplitN(instr, ". ", 2)[0]) + "."
	}
	if ls.notice != "" {
		v.Error = ls.notice
	}
	if cloudBrowserAvailable() {
		// The app-webview step runs in a browser on the server, shown here.
		if ls.cloud != nil && ls.cloud.alive() {
			v.Message = "Sign in to " + provider + " in the window below. Click it to type; pasting works too."
			v.Screen, v.ScreenAlt = true, provider+" sign-in"
			return v
		}
		v.StartBrowser = "Continue with " + provider
		return v
	}
	if u, err := url.Parse(step.CookiesParams.URL); err == nil && u.Scheme == "https" {
		v.Link, v.LinkText = u.String(), "Continue with "+provider
	}
	v.Steps = []string{
		"Click \"Continue with " + provider + "\" and choose your account.",
		"Your browser may then ask to open an app. Ignore or cancel that prompt; it can't work in a browser.",
		"Copy the full address of the Facebook page you're on (it starts with https://www.facebook.com/oauth2/redirect/) and paste it below right away. The code in it only works for a few minutes.",
	}
	v.Fields = []fieldView{{ID: f.ID, Label: "Address of the page you ended up on", Type: "text", Autocomplete: "off", Required: true,
		Placeholder: "https://www.facebook.com/oauth2/redirect/?…"}}
	return v
}

// redirectFromPaste finds the provider link in what the user pasted: the bare
// link, an address bar, or a console line around it. For Meta it may instead
// return the Facebook address the browser landed on (landed), which the server
// must still resolve with resolveOAuthReturn.
func redirectFromPaste(f bridgev2.LoginCookieField, pasted string) (link string, landed *url.URL, err error) {
	prefix := redirectPrefix(f)
	re, err := regexp.Compile(strings.TrimPrefix(redirectPattern(f), "^"))
	if err != nil {
		return "", nil, errors.New("This step can't be completed here. Try another way.")
	}
	if loc := re.FindStringIndex(pasted); loc != nil {
		link := pasted[loc[0]:]
		if end := strings.IndexAny(link, " \t\r\n'\"<>`"); end >= 0 {
			link = link[:end]
		}
		link = strings.TrimRight(link, ".,;)")
		u, err := url.Parse(link)
		if err != nil {
			return "", nil, errors.New("That link looks cut off. Copy it again, all of it.")
		}
		// Meta's link carries the result in context_data; without it the
		// network would end the whole login.
		if strings.HasPrefix(link, "fb://") && u.Query().Get("context_data") == "" {
			return "", nil, errors.New("That link looks cut off. Copy it again, all of it.")
		}
		return link, nil, nil
	}
	// The provider's own error page (e.g. the user pressed Cancel at Google):
	// the network handles it and asks again.
	if u, err := url.Parse(strings.TrimSpace(pasted)); err == nil && u.Scheme == "https" {
		if frag, _ := url.ParseQuery(u.Fragment); u.Query().Get("error") != "" || frag.Get("error") != "" {
			return strings.TrimSpace(pasted), nil, nil
		}
		if isMetaOAuthReturn(u) {
			return "", u, nil
		}
		return "", nil, errors.New("That address isn't the Facebook page Google sent you back to. Copy the address after choosing your Google account; see step 2.")
	}
	return "", nil, errors.New("No link starting with " + prefix + " found in what you pasted. Paste the address of the Facebook page Google sent you back to; see step 2.")
}

var attachmentKinds = map[string]string{
	"image/png": "img", "image/jpeg": "img", "image/gif": "img", "image/webp": "img",
	"audio/ogg": "audio", "audio/mpeg": "audio", "audio/mp4": "audio", "audio/wav": "audio", "audio/webm": "audio",
}

// attachmentFor inlines a step attachment (e.g. a captcha) as a data URL.
// Only known media types are accepted, since the type ends up in the URL.
func attachmentFor(a *bridgev2.LoginUserInputAttachment) (attachmentView, bool) {
	if a == nil || len(a.Content) == 0 {
		return attachmentView{}, false
	}
	kind, ok := attachmentKinds[a.Info.MimeType]
	if !ok {
		return attachmentView{}, false
	}
	src := "data:" + a.Info.MimeType + ";base64," + base64.StdEncoding.EncodeToString(a.Content)
	return attachmentView{Kind: kind, Name: a.FileName, Src: template.URL(src)}, true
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

// formBlocked reports whether the sign-in page cannot finish step. Networks
// with browser sign-in refuse any step a person cannot type (formCanSatisfy);
// the others refuse only JSRequired steps.
func formBlocked(n *Net, step *bridgev2.LoginStep) bool {
	if n.BrowserFlow != "" {
		return !formCanSatisfy(step)
	}
	return step.CookiesParams != nil && step.CookiesParams.JSRequired
}
