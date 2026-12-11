package tools

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.mau.fi/util/l10n"
	"maunium.net/go/mautrix/bridgev2"
)

// lineLikeLogin mirrors the LINE connector's email flow (github.com/beeper/line):
// email + password, then a PIN shown in the step instructions with display
// type "nothing" that the user types into the LINE app, then completion.
type lineLikeLogin struct {
	bridgev2.LoginProcess
	confirmed chan struct{}
}

const lineTestPIN = "482913"

func (p *lineLikeLogin) SubmitUserInput(_ context.Context, values map[string]string) (*bridgev2.LoginStep, error) {
	if values["email"] != "user@example.com" || values["password"] != "test-cookie-value" {
		return nil, errors.New("unexpected credentials")
	}
	return &bridgev2.LoginStep{
		Type:                 bridgev2.LoginStepTypeDisplayAndWait,
		StepID:               "dev.highest.matrix.line.enter_pin",
		Instructions:         l10n.Unlocalized("Please open the LINE app on your mobile device and enter this PIN code: **" + lineTestPIN + "**"),
		DisplayAndWaitParams: &bridgev2.LoginDisplayAndWaitParams{Type: bridgev2.LoginDisplayTypeNothing},
	}, nil
}

func (p *lineLikeLogin) Wait(ctx context.Context) (*bridgev2.LoginStep, error) {
	select {
	case <-p.confirmed:
		return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *lineLikeLogin) Cancel() {}

func TestLineEmailLoginShowsPIN(t *testing.T) {
	p := &lineLikeLogin{confirmed: make(chan struct{})}
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "line", Name: "LINE"}, proc: p,
		step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, UserInputParams: &bridgev2.LoginUserInputParams{
			Fields: []bridgev2.LoginInputDataField{
				{Type: bridgev2.LoginInputFieldTypeUsername, ID: "email", Name: l10n.Unlocalized("Email")},
				{Type: bridgev2.LoginInputFieldTypePassword, ID: "password", Name: l10n.Unlocalized("Password")},
			}}}}
	if ls.submit(map[string]string{"email": "user@example.com", "password": "test-cookie-value"}) == nil {
		t.Fatal("password accepted through MCP")
	}
	d := formStatus(t, ls)
	link, ok := d["login_url"].(string)
	if !ok || d["status"] != "waiting_for_user" || d["fields"] != nil {
		t.Fatalf("expected local form: %v", d)
	}
	resp, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), `type="text" name="email"`) || !strings.Contains(string(body), `type="password" name="password"`) {
		t.Fatalf("email should be visible and password masked:\n%s", body)
	}
	u, _ := url.Parse(link)
	postForm(t, link, "http://"+u.Host, url.Values{"email": {"user@example.com"}, "password": {"test-cookie-value"}}, http.StatusOK)

	d = formStatus(t, ls)
	if d["status"] != "waiting_for_user" || d["display_type"] != "nothing" ||
		!strings.Contains(d["instructions"].(string), lineTestPIN) || !strings.Contains(d["next"].(string), "instructions") {
		t.Fatalf("PIN not surfaced to the agent: %v", d)
	}
	close(p.confirmed)
	deadline := time.Now().Add(5 * time.Second)
	for formStatus(t, ls)["status"] != "complete" {
		if time.Now().After(deadline) {
			t.Fatal("login did not complete after the PIN was confirmed")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
