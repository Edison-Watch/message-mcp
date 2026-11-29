package tools

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"maunium.net/go/mautrix/bridgev2"
)

// loginSession drives one bridgev2 login process across several tool calls.
// bridgev2 models every network's login as steps (user input, cookies,
// display-and-wait, complete); we expose the current step to the agent.
type loginSession struct {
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
// while the user types a pairing code on their phone). It runs on the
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
func describeStep(step *bridgev2.LoginStep, err error, waiting bool) map[string]any {
	out := map[string]any{}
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
	out["instructions"] = step.Instructions
	switch step.Type {
	case bridgev2.LoginStepTypeUserInput:
		out["status"] = "needs_input"
		var fields []map[string]any
		for _, f := range step.UserInputParams.Fields {
			fields = append(fields, map[string]any{"id": f.ID, "name": f.Name, "type": string(f.Type), "description": f.Description})
		}
		out["fields"] = fields
		out["next"] = "call account_login_submit with values keyed by field id"
	case bridgev2.LoginStepTypeCookies:
		out["status"] = "needs_cookies"
		out["next"] = "call account_login_submit with the cookie values"
	case bridgev2.LoginStepTypeDisplayAndWait:
		out["status"] = "waiting_for_user"
		p := step.DisplayAndWaitParams
		out["display_type"] = string(p.Type)
		out["display"] = p.Data
		if p.Type == bridgev2.LoginDisplayTypeCode {
			out["next"] = "show the code to the user; they enter it on their phone. Then call account_login_status."
		} else {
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
	}
	_ = waiting
	return out
}
