package tools

import (
	"context"
	"crypto/rand"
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
	net *Net
	mu  sync.Mutex
	// told is set once the caller knows the network's tools are listed.
	told bool
	proc bridgev2.LoginProcess
	step *bridgev2.LoginStep
	err  error
	// op serializes all calls to the connector, including Cancel.
	op     sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	// nonce changes with every step; the sign-in page posts it back.
	nonce string
	// verifying is set while the sign-in page's submission is being checked.
	verifying bool
	// page is the sign-in link, opened at the first step that needs credentials.
	page *loginPage
	// notice is shown on the sign-in page until the step changes, e.g. when
	// the network refuses "try another way".
	notice string
	// stopWait and waitDone belong to the Wait of the current display step:
	// stopWait(ErrLoginStepCancelled) ends it so the user can go back.
	stopWait context.CancelCauseFunc
	waitDone chan struct{}
	// skippedProvider is set once we have tried to leave a provider-window
	// step (e.g. "Verify with Google") for the list of methods.
	skippedProvider bool
	// cloud is the cloud browser of a provider step, while one runs.
	cloud *cloudBrowser
	// providerRequired is set when the network refused to leave a provider step.
	providerRequired bool
	// formHost, when set, serves the sign-in page on the public URL (remote mode).
	formHost FormHost
	// browser, when set, opens sign-in windows for cookies steps (local mode).
	browser string
	capture *browserCapture
	// A regular tab is never attached to or closed by the server. By
	// default open the loopback form, or the inbox if explicitly requested.
	tabBrowser string
	inboxURL   string
	tabOpenErr error
	// onComplete, when set, runs once the account is linked.
	onComplete func()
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

var errStepChanged = errors.New("login step changed; check login_status")

// transition publishes a connector result before another caller can act on it.
// Status reads use mu separately, so waiting for the network never blocks polling.
func (ls *loginSession) transition(expected *bridgev2.LoginStep, call func() (*bridgev2.LoginStep, error)) error {
	ls.op.Lock()
	defer ls.op.Unlock()
	if err := ls.ctx.Err(); err != nil {
		return err
	}
	if ls.currentStep() != expected {
		return errStepChanged
	}
	next, err := call()
	if errors.Is(err, bridgev2.ErrLoginStepCancelled) {
		// The user is going back from a display step; tryAnotherWay takes over.
		return err
	}
	ls.mu.Lock()
	if next != expected {
		ls.notice = ""
	}
	ls.step, ls.err, ls.nonce = next, err, rand.Text()
	ls.mu.Unlock()
	if err == nil && next != nil && next.Type == bridgev2.LoginStepTypeComplete && ls.onComplete != nil {
		ls.onComplete()
	}
	if err == nil && next != nil && next.Type == bridgev2.LoginStepTypeDisplayAndWait {
		waitCtx, stopWait := context.WithCancelCause(ls.ctx)
		done := make(chan struct{})
		ls.mu.Lock()
		ls.stopWait, ls.waitDone = stopWait, done
		ls.mu.Unlock()
		go func() {
			defer close(done)
			defer stopWait(nil)
			err := ls.transition(next, func() (*bridgev2.LoginStep, error) {
				waiter, ok := ls.proc.(bridgev2.LoginProcessDisplayAndWait)
				if !ok {
					return nil, errors.New("login process cannot wait")
				}
				st, err := waiter.Wait(waitCtx)
				if errors.Is(context.Cause(waitCtx), bridgev2.ErrLoginStepCancelled) {
					return nil, bridgev2.ErrLoginStepCancelled
				}
				return st, err
			})
			if !errors.Is(err, bridgev2.ErrLoginStepCancelled) {
				ls.logFailure("The sign-in failed while waiting", err, nil)
			}
		}()
	}
	return err
}

// canTryAnotherWay reports whether the network lets the user go back from
// this step, e.g. from a code that never arrives to the list of methods.
func (ls *loginSession) canTryAnotherWay(step *bridgev2.LoginStep) bool {
	if _, ok := ls.proc.(bridgev2.LoginProcessStepCancel); !ok || step == nil {
		return false
	}
	switch step.Type {
	case bridgev2.LoginStepTypeUserInput:
		return step.UserInputParams != nil && step.UserInputParams.CanCancel
	case bridgev2.LoginStepTypeDisplayAndWait:
		return step.DisplayAndWaitParams != nil && step.DisplayAndWaitParams.CanCancel
	case bridgev2.LoginStepTypeCookies:
		// Steps finished in a provider window (e.g. "Verify with Google") carry
		// no CanCancel flag; the network says itself whether it can go back.
		_, ok := redirectField(step)
		return ok
	}
	return false
}

// tryAnotherWay goes back from the current step. If the network refuses, the
// login stays on the step (a display step resumes waiting) and notice says so.
func (ls *loginSession) tryAnotherWay(step *bridgev2.LoginStep) error {
	canceler, ok := ls.proc.(bridgev2.LoginProcessStepCancel)
	if !ok {
		return errors.New("login process cannot go back")
	}
	if step.Type == bridgev2.LoginStepTypeDisplayAndWait {
		ls.mu.Lock()
		stop, done := ls.stopWait, ls.waitDone
		ls.mu.Unlock()
		if stop != nil {
			stop(bridgev2.ErrLoginStepCancelled)
			select {
			case <-done:
			case <-ls.ctx.Done():
				return ls.ctx.Err()
			}
		}
	}
	return ls.transition(step, func() (*bridgev2.LoginStep, error) {
		ctx, cancel := context.WithTimeout(ls.ctx, loginVerificationTimeout)
		defer cancel()
		next, err := canceler.CancelStep(ctx)
		if err != nil {
			ls.logError("Could not go back to the sign-in methods", err)
			ls.mu.Lock()
			ls.notice = ls.net.Name + " doesn't offer another way at this point."
			ls.mu.Unlock()
			return step, nil
		}
		return next, nil
	})
}

func (ls *loginSession) submit(values map[string]string) error {
	step := ls.currentStep()
	if step == nil {
		return errors.New("no login in progress")
	}
	if needsLocalForm(step) {
		return errors.New("the user enters these on the sign-in page; call login_status for the link")
	}
	if step.Type != bridgev2.LoginStepTypeUserInput {
		return fmt.Errorf("current step %q does not take input; call login_status", step.Type)
	}
	err := ls.transition(step, func() (*bridgev2.LoginStep, error) {
		p, ok := ls.proc.(bridgev2.LoginProcessUserInput)
		if !ok {
			return nil, errors.New("login process does not accept user input")
		}
		return p.SubmitUserInput(ls.ctx, values)
	})
	ls.logFailure("The sign-in failed", err, values)
	return err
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
		out["next"] = "Tell the user why, then start again with login_start if they want to retry."
		return out
	}
	if step == nil {
		out["status"] = "not_started"
		return out
	}
	out["step"] = string(step.Type)
	if needsLocalForm(step) {
		out["status"] = "waiting_for_user"
		out["next"] = "Give the user login_url. They sign in on that page in their browser; you never see what they enter. Then poll login_status."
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
			if rec := recommendedOption(f); rec != "" {
				field["recommended"] = rec
			}
			fields = append(fields, field)
		}
		out["fields"] = fields
		out["next"] = "ask the user for these values, then call login_submit with values keyed by field id"
		if hasOptions {
			out["next"] = "ask the user for these values (for a field with options, let them pick one and submit its value exactly), then call login_submit with values keyed by field id"
		}
	case bridgev2.LoginStepTypeDisplayAndWait:
		out["status"] = "waiting_for_user"
		p := step.DisplayAndWaitParams
		out["display_type"] = string(p.Type)
		switch p.Type {
		case bridgev2.LoginDisplayTypeQR:
			out["qr_data"] = p.Data
			out["next"] = "show the QR image to the user to scan with the app on their phone, then call login_status"
		case bridgev2.LoginDisplayTypeCode:
			out["code"] = p.Data
			out["next"] = "show the code to the user to enter in the app on their phone, then call login_status"
		default:
			out["display"] = p.Data
			out["next"] = "show this to the user, then call login_status"
		}
	case bridgev2.LoginStepTypeComplete:
		out["status"] = "complete"
		out["next"] = fmt.Sprintf("Linked. Use %[1]s_chats, %[1]s_read, %[1]s_send and %[1]s_react. If you don't see them, refresh your tool list.", netID)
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
// extra entries are added to, or override, the description.
func stepResult(netID string, step *bridgev2.LoginStep, err error, exportDir string, extra map[string]any) (*mcp.CallToolResult, error) {
	desc := describeStep(netID, step, err)
	for k, v := range extra {
		desc[k] = v
	}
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
