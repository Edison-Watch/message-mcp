package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	qrcode "github.com/skip2/go-qrcode"

	"maunium.net/go/mautrix/bridgev2"
)

// loginSession drives one bridgev2 login process across several tool calls.
// bridgev2 models every network's login as steps (user input, cookies,
// display-and-wait, complete); we expose the current step to the agent.
type loginSession struct {
	net     *Net
	mu      sync.Mutex
	proc    bridgev2.LoginProcess
	step    *bridgev2.LoginStep
	err     error
	waiting bool
	started time.Time
}

func (ls *loginSession) snapshot() (*bridgev2.LoginStep, error, bool) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.step, ls.err, ls.waiting
}

func (ls *loginSession) set(step *bridgev2.LoginStep, err error) {
	ls.mu.Lock()
	ls.step, ls.err = step, err
	ls.mu.Unlock()
}

// advance keeps calling Wait while the step is display-and-wait (for example
// while the user scans a QR code or types a pairing code). It runs on the
// bridge's background context, not the tool call's.
func (ls *loginSession) advance(ctx context.Context) {
	ls.mu.Lock()
	if ls.waiting {
		ls.mu.Unlock()
		return
	}
	ls.waiting = true
	ls.mu.Unlock()
	go func() {
		defer func() {
			ls.mu.Lock()
			ls.waiting = false
			ls.mu.Unlock()
		}()
		for {
			step, _, _ := ls.snapshot()
			if step == nil || step.Type != bridgev2.LoginStepTypeDisplayAndWait {
				return
			}
			waiter, ok := ls.proc.(bridgev2.LoginProcessDisplayAndWait)
			if !ok {
				ls.set(step, errors.New("login process cannot wait"))
				return
			}
			next, err := waiter.Wait(ctx)
			ls.set(next, err)
			if err != nil {
				return
			}
		}
	}()
}

func (ls *loginSession) submit(ctx, bg context.Context, values map[string]string) error {
	step, _, _ := ls.snapshot()
	if step == nil {
		return errors.New("no login in progress")
	}
	var next *bridgev2.LoginStep
	var err error
	switch step.Type {
	case bridgev2.LoginStepTypeUserInput:
		p, ok := ls.proc.(bridgev2.LoginProcessUserInput)
		if !ok {
			return errors.New("login process does not accept user input")
		}
		next, err = p.SubmitUserInput(ctx, values)
	case bridgev2.LoginStepTypeCookies:
		p, ok := ls.proc.(bridgev2.LoginProcessCookies)
		if !ok {
			return errors.New("login process does not accept cookies")
		}
		next, err = p.SubmitCookies(ctx, values)
	default:
		return fmt.Errorf("current step %q does not take input; call account_login_status", step.Type)
	}
	ls.set(next, err)
	if err == nil {
		ls.advance(bg)
	}
	return err
}

// describeStep turns a login step into something an agent can act on.
func describeStep(netID string, step *bridgev2.LoginStep, err error) map[string]any {
	out := map[string]any{"network": netID}
	if err != nil {
		out["status"] = "failed"
		out["error"] = err.Error()
		return out
	}
	if step == nil {
		out["status"] = "not_started"
		return out
	}
	out["step"] = string(step.Type)
	if instr := fmt.Sprint(step.Instructions); instr != "" {
		out["instructions"] = instr
	}
	switch step.Type {
	case bridgev2.LoginStepTypeUserInput:
		out["status"] = "needs_input"
		var fields []map[string]any
		for _, f := range step.UserInputParams.Fields {
			fields = append(fields, map[string]any{"id": f.ID, "name": fmt.Sprint(f.Name), "type": string(f.Type), "description": fmt.Sprint(f.Description)})
		}
		out["fields"] = fields
		out["next"] = "ask the user for these values, then call account_login_submit with values keyed by field id"
	case bridgev2.LoginStepTypeCookies:
		out["status"] = "needs_cookies"
		p := step.CookiesParams
		out["site"] = p.URL
		var fields []map[string]any
		for _, f := range p.Fields {
			var where []string
			for _, src := range f.Sources {
				w := string(src.Type) + " " + src.Name
				if src.CookieDomain != "" {
					w += " (domain " + src.CookieDomain + ")"
				}
				where = append(where, w)
			}
			fields = append(fields, map[string]any{"id": f.ID, "required": f.Required, "find_in": where})
		}
		out["fields"] = fields
		out["next"] = "ask the user to log in to the site in their browser, open developer tools (Application/Storage > Cookies), " +
			"copy each listed value, then call account_login_submit with values keyed by field id. Treat these values as passwords."
	case bridgev2.LoginStepTypeDisplayAndWait:
		out["status"] = "waiting_for_user"
		p := step.DisplayAndWaitParams
		out["display_type"] = string(p.Type)
		switch p.Type {
		case bridgev2.LoginDisplayTypeQR:
			out["qr_data"] = p.Data
			out["next"] = "show the QR image to the user to scan with the app on their phone, then call account_login_status"
		case bridgev2.LoginDisplayTypeCode:
			out["code"] = p.Data
			out["next"] = "show the code to the user to enter in the app on their phone, then call account_login_status"
		default:
			out["display"] = p.Data
			out["next"] = "show this to the user, then call account_login_status"
		}
	case bridgev2.LoginStepTypeComplete:
		out["status"] = "complete"
		if step.CompleteParams != nil {
			out["login_id"] = string(step.CompleteParams.UserLoginID)
			if ul := step.CompleteParams.UserLogin; ul != nil {
				out["account"] = ul.RemoteName
			}
		}
	default:
		out["status"] = "unsupported_step"
		out["next"] = "this login step (" + string(step.Type) + ") needs a browser; try another flow"
	}
	return out
}

// stepResult renders a step as JSON, plus a scannable PNG for QR steps
// (also saved to exportDir, since not every client shows images).
func stepResult(netID string, step *bridgev2.LoginStep, err error, exportDir string) (*mcp.CallToolResult, error) {
	desc := describeStep(netID, step, err)
	var img []byte
	if err == nil && step != nil && step.Type == bridgev2.LoginStepTypeDisplayAndWait &&
		step.DisplayAndWaitParams.Type == bridgev2.LoginDisplayTypeQR && step.DisplayAndWaitParams.Data != "" {
		if png, qerr := qrcode.Encode(step.DisplayAndWaitParams.Data, qrcode.Medium, 512); qerr == nil {
			img = png
			if os.MkdirAll(exportDir, 0o700) == nil {
				path := filepath.Join(exportDir, netID+"-login-qr.png")
				if os.WriteFile(path, png, 0o600) == nil {
					desc["qr_image_path"] = path
				}
			}
		}
	}
	text, jerr := json.MarshalIndent(desc, "", "  ")
	if jerr != nil {
		return nil, jerr
	}
	if img == nil {
		return mcp.NewToolResultText(string(text)), nil
	}
	return mcp.NewToolResultImage(string(text), base64.StdEncoding.EncodeToString(img), "image/png"), nil
}
