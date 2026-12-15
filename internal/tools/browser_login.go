package tools

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/browserlogin"
)

// browserLoginLifetime bounds one sign-in window. Signing in can involve email
// codes, SSO and 2FA, so it is longer than the manual form.
const browserLoginLifetime = 15 * time.Minute

// browserCapture is the sign-in window opened for one cookies step.
type browserCapture struct {
	step      *bridgev2.LoginStep
	sess      *browserlogin.Session // nil while the browser is starting
	err       error                 // set when the window failed; the manual form takes over
	submitted bool
}

// browserResult opens (once per step) a browser window on the step's URL and
// reports on it. ok is false when the window could not be used, in which case
// the caller falls back to the manual form. Caller holds ls.mu, so starting the
// browser (which can take seconds) happens in the background.
func (ls *loginSession) browserResult(step *bridgev2.LoginStep) (res *mcp.CallToolResult, ok bool, err error) {
	c := ls.capture
	if c == nil || c.step != step {
		c = &browserCapture{step: step}
		ls.capture = c
		go ls.launch(c)
	}
	if c.err != nil {
		return nil, false, nil
	}
	out := map[string]any{"network": ls.net.ID, "step": string(step.Type)}
	switch {
	case c.sess == nil && !step.CookiesParams.Hidden:
		out["status"] = "waiting_for_user"
		out["next"] = "Opening a browser window on " + ls.net.Name + "'s sign-in page. Call account_login_status in a few seconds."
	case c.submitted:
		out["status"] = "processing"
		out["next"] = "Signed in. Verifying the session; poll account_login_status."
	case step.CookiesParams.Hidden:
		out["status"] = "processing"
		out["next"] = "Running a background browser check; poll account_login_status."
	default:
		out["status"] = "waiting_for_user"
		out["browser_url"] = step.CookiesParams.URL
		if instr := fmt.Sprint(step.Instructions); instr != "" {
			out["instructions"] = instr
		}
		out["next"] = "A browser window has opened on " + ls.net.Name + "'s own sign-in page. Ask the user to sign in there " +
			"the way they normally do on that site. Do not ask for tokens or cookies. " +
			"The window closes by itself when sign-in is done. Then call account_login_status."
	}
	res, err = jsonResult(out)
	return res, true, err
}

// launch opens the browser without holding ls.mu, then waits for sign-in.
func (ls *loginSession) launch(c *browserCapture) {
	ctx, cancel := context.WithTimeout(ls.ctx, browserLoginLifetime)
	params := *c.step.CookiesParams
	if ls.net.BrowserExtractJS != "" {
		params.ExtractJS = ls.net.BrowserExtractJS
	}
	sess, err := browserlogin.Start(ctx, ls.browser, &params)
	ls.mu.Lock()
	c.sess, c.err = sess, err
	ls.mu.Unlock()
	if err != nil {
		cancel()
		return
	}
	ls.awaitCapture(c, cancel)
}

// awaitCapture submits the captured values once the user has signed in.
func (ls *loginSession) awaitCapture(c *browserCapture, cancel context.CancelFunc) {
	defer cancel()
	values, err := c.sess.Result()
	if err != nil {
		if errors.Is(err, context.Canceled) && ls.ctx.Err() != nil {
			return // login replaced or stopped
		}
		ls.mu.Lock()
		c.err = err
		ls.mu.Unlock()
		return
	}
	proc, ok := ls.proc.(bridgev2.LoginProcessCookies)
	if !ok {
		ls.mu.Lock()
		c.err = errors.New("connector has no cookie login")
		ls.mu.Unlock()
		return
	}
	ls.mu.Lock()
	c.submitted = true
	ls.mu.Unlock()
	_ = ls.transition(c.step, func() (*bridgev2.LoginStep, error) {
		verifyCtx, cancel := context.WithTimeout(ls.ctx, loginVerificationTimeout)
		defer cancel()
		next, err := proc.SubmitCookies(verifyCtx, values)
		if err != nil {
			// Connector errors may quote a submitted credential: remove them
			// before the reason goes to the log or the agent.
			reason := redactValues(err.Error(), values)
			zerolog.Ctx(ls.ctx).Warn().Str("reason", reason).Msg("Submitting the session captured from the sign-in window failed")
			return nil, fmt.Errorf("the network rejected the signed-in session (%s); restart account linking", reason)
		}
		return next, nil
	})
}

// formCanSatisfy reports whether a person could fill the manual form: fields
// that only a script in the provider's page can produce (e.g. a CAPTCHA token)
// cannot be typed in.
func formCanSatisfy(step *bridgev2.LoginStep) bool {
	p := step.CookiesParams
	if p == nil {
		return true
	}
	if p.JSRequired || p.Hidden {
		return false
	}
	for _, f := range p.Fields {
		if !f.Required {
			continue
		}
		typeable := len(f.Sources) == 0
		for _, s := range f.Sources {
			if s.Type != bridgev2.LoginCookieTypeSpecial {
				typeable = true
			}
		}
		if !typeable {
			return false
		}
	}
	return true
}

// tokenLike matches credential shapes that may appear in an error without
// being one of the submitted values, e.g. a refreshed Slack token.
var tokenLike = regexp.MustCompile(`xox[a-z]-[A-Za-z0-9%/+=._-]+`)

// redactValues removes every submitted credential, raw or URL-encoded, from
// msg, and caps its length.
func redactValues(msg string, values map[string]string) string {
	for _, v := range values {
		if len(v) < 6 {
			continue
		}
		for _, form := range []string{v, url.QueryEscape(v), url.PathEscape(v)} {
			msg = strings.ReplaceAll(msg, form, "[redacted]")
		}
	}
	msg = tokenLike.ReplaceAllString(msg, "[redacted]")
	if len(msg) > 300 {
		msg = msg[:300] + "..."
	}
	return msg
}
