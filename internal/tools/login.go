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

	"github.com/mark3labs/mcp-go/mcp"
	qrcode "github.com/skip2/go-qrcode"

	"maunium.net/go/mautrix/bridgev2"
)

// loginSession drives one bridgev2 login process across several tool calls.
// bridgev2 models every network's login as steps (user input, cookies,
// display-and-wait, complete); we expose the current step to the agent.
type loginSession struct {
	net  *Net
	mu   sync.Mutex
	proc bridgev2.LoginProcess
	step *bridgev2.LoginStep
	err  error
	// op serializes all calls to the connector, including Cancel.
	op     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	form   *cookieForm
	// formHost, when set, serves credential forms on the public URL (remote mode).
	formHost FormHost
	// browser, when set, opens sign-in windows for cookies steps (local mode).
	browser string
	capture *browserCapture
}

func (ls *loginSession) currentStep() *bridgev2.LoginStep {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	return ls.step
}

func (ls *loginSession) stop() {
	ls.cancel()
	ls.op.Lock()
	defer ls.op.Unlock()
	ls.proc.Cancel()
}

// transition publishes a connector result before another caller can act on it.
// Status reads use mu separately, so waiting for the network never blocks polling.
func (ls *loginSession) transition(expected *bridgev2.LoginStep, call func() (*bridgev2.LoginStep, error)) error {
	ls.op.Lock()
	defer ls.op.Unlock()
	if err := ls.ctx.Err(); err != nil {
		return err
	}
	if ls.currentStep() != expected {
		return errors.New("login step changed; check account_login_status")
	}
	next, err := call()
	ls.mu.Lock()
	ls.step, ls.err, ls.form = next, err, nil
	ls.mu.Unlock()
	if err == nil && next != nil && next.Type == bridgev2.LoginStepTypeDisplayAndWait {
		go ls.transition(next, func() (*bridgev2.LoginStep, error) {
			waiter, ok := ls.proc.(bridgev2.LoginProcessDisplayAndWait)
			if !ok {
				return nil, errors.New("login process cannot wait")
			}
			return waiter.Wait(ls.ctx)
		})
	}
	return err
}

func (ls *loginSession) submit(values map[string]string) error {
	step := ls.currentStep()
	if step == nil {
		return errors.New("no login in progress")
	}
	if needsLocalForm(step) {
		return errors.New("enter credentials in the local login form; call account_login_status for the link")
	}
	if step.Type != bridgev2.LoginStepTypeUserInput {
		return fmt.Errorf("current step %q does not take input; call account_login_status", step.Type)
	}
	return ls.transition(step, func() (*bridgev2.LoginStep, error) {
		p, ok := ls.proc.(bridgev2.LoginProcessUserInput)
		if !ok {
			return nil, errors.New("login process does not accept user input")
		}
		return p.SubmitUserInput(ls.ctx, values)
	})
}

func needsLocalForm(step *bridgev2.LoginStep) bool {
	if step.Type == bridgev2.LoginStepTypeCookies {
		return true
	}
	if step.Type == bridgev2.LoginStepTypeUserInput && step.UserInputParams != nil {
		for _, field := range step.UserInputParams.Fields {
			switch field.Type {
			case bridgev2.LoginInputFieldTypePassword, bridgev2.LoginInputFieldType2FACode, bridgev2.LoginInputFieldTypeToken:
				return true
			}
		}
	}
	return false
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
	if needsLocalForm(step) {
		out["status"] = "waiting_for_user"
		out["next"] = "Show the local login link to the user. They must enter values directly in their browser. Then call account_login_status."
		return out
	}
	if instr := fmt.Sprint(step.Instructions); instr != "" {
		out["instructions"] = instr
	}
	switch step.Type {
	case bridgev2.LoginStepTypeUserInput:
		out["status"] = "needs_input"
		var fields []map[string]any
		hasOptions := false
		for _, f := range step.UserInputParams.Fields {
			field := map[string]any{"id": f.ID, "name": fmt.Sprint(f.Name), "type": string(f.Type), "description": fmt.Sprint(f.Description)}
			if len(f.Options) > 0 {
				// A select field accepts only these exact values.
				var opts []map[string]string
				for _, o := range f.Options {
					opts = append(opts, map[string]string{"value": o.Value, "label": fmt.Sprint(o.Label)})
				}
				field["options"] = opts
				hasOptions = true
			}
			fields = append(fields, field)
		}
		out["fields"] = fields
		out["next"] = "ask the user for these values, then call account_login_submit with values keyed by field id"
		if hasOptions {
			out["next"] = "ask the user for these values (for a field with options, let them pick one and submit its value exactly), then call account_login_submit with values keyed by field id"
		}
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
