package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Edison-Watch/message-mcp/internal/loginprefs"
	"github.com/mark3labs/mcp-go/mcp"
	"go.mau.fi/util/l10n"

	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/bridgev2/database"
)

const testPassword = "fictional-password"

// metaLikeLogin mimics the Messenger Lite flow: email + password (wrong once),
// then a choice of 2FA method, then a code.
type metaLikeLogin struct {
	bridgev2.LoginProcess
	t     *testing.T
	stage int
}

func credentialsStep(instructions string) *bridgev2.LoginStep {
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, StepID: "creds", Instructions: l10n.Unlocalized(instructions),
		UserInputParams: &bridgev2.LoginUserInputParams{Fields: []bridgev2.LoginInputDataField{
			{ID: "username", Name: l10n.Unlocalized("Email"), Type: bridgev2.LoginInputFieldTypeUsername},
			{ID: "password", Name: l10n.Unlocalized("Password"), Type: bridgev2.LoginInputFieldTypePassword},
		}}}
}

func (p *metaLikeLogin) SubmitUserInput(_ context.Context, v map[string]string) (*bridgev2.LoginStep, error) {
	switch p.stage {
	case 0:
		if v["password"] != testPassword {
			return credentialsStep("Wrong password, try again."), nil
		}
		p.stage = 1
		return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, StepID: "mfa_type",
			UserInputParams: &bridgev2.LoginUserInputParams{Fields: []bridgev2.LoginInputDataField{{
				ID: "mfatype", Name: l10n.Unlocalized("Method"), Type: bridgev2.LoginInputFieldTypeSelect,
				Options: bridgev2.UnlocalizedOptions("Text message", "Authenticator app"),
			}}}}, nil
	case 1:
		if v["mfatype"] != "Authenticator app" {
			p.t.Errorf("method %q", v["mfatype"])
		}
		p.stage = 2
		return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, StepID: "totp",
			UserInputParams: &bridgev2.LoginUserInputParams{Fields: []bridgev2.LoginInputDataField{
				{ID: "totp_code", Name: l10n.Unlocalized("Code"), Type: bridgev2.LoginInputFieldType2FACode},
			}}}, nil
	default:
		if v["totp_code"] != "123456" {
			return nil, errors.New("bad code")
		}
		return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete, CompleteParams: &bridgev2.LoginCompleteParams{
			UserLoginID: "42", UserLogin: &bridgev2.UserLogin{UserLogin: &database.UserLogin{RemoteName: "Test User"}}}}, nil
	}
}

func getPage(t *testing.T, link string) string {
	t.Helper()
	resp, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET page: %d", resp.StatusCode)
	}
	return string(body)
}

func rawStatus(t *testing.T, ls *loginSession) map[string]any {
	t.Helper()
	res, err := ls.result("")
	if err != nil {
		t.Fatal(err)
	}
	raw := res.Content[0].(mcp.TextContent).Text
	if strings.Contains(raw, testPassword) || strings.Contains(raw, "123456") {
		t.Fatal("a credential reached the agent")
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		t.Fatal(raw)
	}
	return d
}

func TestSignInPageWalksEveryStep(t *testing.T) {
	host := newTestHost(t)
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger"}, formHost: host,
		proc: &metaLikeLogin{t: t}, step: credentialsStep(""), nonce: "first"}
	origin := host.srv.URL

	d := rawStatus(t, ls)
	link, _ := d["login_url"].(string)
	if !strings.HasPrefix(link, origin+"/login/") || d["status"] != "waiting_for_user" || d["fields"] != nil {
		t.Fatalf("credentials step should go to the sign-in page: %v", d)
	}
	page := getPage(t, link)
	for _, want := range []string{`autocomplete="username"`, `type="password"`, `autocomplete="current-password"`, `value="first"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("page lacks %s:\n%s", want, page)
		}
	}

	// A wrong password brings the page back with the network's message.
	postForm(t, link, origin, url.Values{"username": {"me@example.com"}, "password": {"nope"}}, http.StatusOK)
	if page = getPage(t, link); !strings.Contains(page, "Wrong password") {
		t.Fatal("retry message not shown")
	}
	// The old step's form is stale now: dropped, and the current step shown.
	postForm(t, link, origin, url.Values{"step": {"first"}, "username": {"me@example.com"}, "password": {testPassword}}, http.StatusOK)
	if d := rawStatus(t, ls); d["fields"] != nil {
		t.Fatal("a stale form moved the login on")
	}

	postForm(t, link, origin, url.Values{"username": {"me@example.com"}, "password": {testPassword}}, http.StatusOK)
	// A plain choice: same link, and the agent may see and answer it too.
	d = rawStatus(t, ls)
	if d["login_url"] != link || d["status"] != "needs_input" || d["fields"] == nil {
		t.Fatalf("choice step: %v", d)
	}
	if page = getPage(t, link); !strings.Contains(page, `<option value="Authenticator app">`) {
		t.Fatal("choice not rendered as a select")
	}
	postForm(t, link, origin, url.Values{"mfatype": {"Authenticator app"}}, http.StatusOK)

	if page = getPage(t, link); !strings.Contains(page, `autocomplete="one-time-code"`) || !strings.Contains(page, `inputmode="numeric"`) {
		t.Fatal("code field not rendered for one-time codes")
	}
	if rawStatus(t, ls)["login_url"] != link {
		t.Fatal("link changed between steps")
	}
	postForm(t, link, origin, url.Values{"totp_code": {"123456"}}, http.StatusOK)

	if page = getPage(t, link); !strings.Contains(page, "Linked as Test User") {
		t.Fatalf("no confirmation:\n%s", page)
	}
	if d = rawStatus(t, ls); d["status"] != "complete" || d["login_url"] != nil {
		t.Fatalf("final status: %v", d)
	}
}

type failingLogin struct {
	bridgev2.LoginProcess
	err error
}

func (p failingLogin) SubmitUserInput(context.Context, map[string]string) (*bridgev2.LoginStep, error) {
	return nil, p.err
}

func TestSignInErrorShowsNetworkReason(t *testing.T) {
	const reason = "Checkpoint required, please check the official website or app and then try again"
	cases := []struct {
		err  error
		want string
	}{
		{bridgev2.RespError{ErrCode: "FI.MAU.META_CHECKPOINT_ERROR", Err: reason}, reason},
		{bridgev2.RespError{Err: "rejected " + testPassword}, "Sign-in failed"},
		{errors.New("raw error with " + testPassword), "Sign-in failed"},
	}
	for _, c := range cases {
		host := newTestHost(t)
		ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger"}, formHost: host,
			proc: failingLogin{err: c.err}, step: credentialsStep("")}
		link := rawStatus(t, ls)["login_url"].(string)
		nonce := stepNonce.FindStringSubmatch(getPage(t, link))[1]
		form := url.Values{"step": {nonce}, "username": {"me@example.com"}, "password": {testPassword}}
		req, _ := http.NewRequest("POST", link, strings.NewReader(form.Encode()))
		req.Header.Set("Origin", host.srv.URL)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), c.want) || strings.Contains(string(body), testPassword) {
			t.Fatalf("%v: got %d %s", c.err, resp.StatusCode, body)
		}
		if d := rawStatus(t, ls); d["status"] != "failed" || d["error"] != c.want {
			t.Fatalf("agent status: %v", d)
		}
	}
}

// Messenger signs in with email and password by default, locally and remote,
// even though the connector lists its cookie flows first.
func TestMessengerDefaultsToPassword(t *testing.T) {
	n := &Net{ID: "messenger", PasswordFlow: "messenger-lite",
		Bridge: &bridgev2.Bridge{Network: flowsConnector{ids: []string{"facebook", "messenger", "messenger-lite", "messenger-lite-android"}}}}
	local := &Tools{browser: "/usr/bin/chrome"}
	remote := &Tools{}
	remote.SetRemote(nil)
	for _, tl := range []*Tools{local, remote} {
		if f := tl.defaultFlow(n); f != "messenger-lite" {
			t.Fatalf("default flow %q", f)
		}
	}
}

// codeLogin asks for an SMS code that never arrives; "try another way" goes
// back to the method choice, as Meta's code step does.
type codeLogin struct {
	bridgev2.LoginProcess
	cancels int
}

func smsStep() *bridgev2.LoginStep {
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, StepID: "sms",
		UserInputParams: &bridgev2.LoginUserInputParams{CanCancel: true, Fields: []bridgev2.LoginInputDataField{
			{ID: "otp_code", Name: l10n.Unlocalized("Code"), Type: bridgev2.LoginInputFieldType2FACode}}}}
}

func (p *codeLogin) SubmitUserInput(context.Context, map[string]string) (*bridgev2.LoginStep, error) {
	return nil, errors.New("unexpected submit")
}

func (p *codeLogin) CancelStep(context.Context) (*bridgev2.LoginStep, error) {
	p.cancels++
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, StepID: "mfa_type",
		UserInputParams: &bridgev2.LoginUserInputParams{Fields: []bridgev2.LoginInputDataField{{
			ID: "mfatype", Name: l10n.Unlocalized("Method"), Type: bridgev2.LoginInputFieldTypeSelect,
			Options: bridgev2.UnlocalizedOptions("Authenticator app"),
		}}}}, nil
}

func TestSignInPageTryAnotherWay(t *testing.T) {
	host := newTestHost(t)
	p := &codeLogin{}
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger"}, formHost: host, proc: p, step: smsStep()}
	link := rawStatus(t, ls)["login_url"].(string)
	if !strings.Contains(getPage(t, link), "Try another way") {
		t.Fatal("no way out of the code step")
	}
	// The code field is required, but going back must not need it.
	postForm(t, link, host.srv.URL, url.Values{"action": {"another"}}, http.StatusOK)
	page := getPage(t, link)
	if p.cancels != 1 || !strings.Contains(page, `<option value="Authenticator app">`) || strings.Contains(page, "Try another way") {
		t.Fatalf("did not go back to the method choice (cancels=%d)", p.cancels)
	}
	// Steps that do not offer it get no button, and a forged request is refused.
	postForm(t, link, host.srv.URL, url.Values{"action": {"another"}}, http.StatusConflict)
}

func methodChoice() *bridgev2.LoginStep {
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, StepID: "mfa_type",
		UserInputParams: &bridgev2.LoginUserInputParams{Fields: []bridgev2.LoginInputDataField{{
			ID: "mfatype", Name: l10n.Unlocalized("Method"), Type: bridgev2.LoginInputFieldTypeSelect,
			Options: bridgev2.UnlocalizedOptions("Text message", "WhatsApp", "Notification on another device"),
		}}}}
}

func TestApproveOnDeviceIsRecommended(t *testing.T) {
	host := newTestHost(t)
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger"}, formHost: host,
		proc: &codeLogin{}, step: smsStep()}
	link := rawStatus(t, ls)["login_url"].(string)
	ls.mu.Lock()
	ls.step = methodChoice()
	ls.mu.Unlock()
	page := getPage(t, link)
	first := strings.Index(page, "<option")
	if first < 0 || !strings.HasPrefix(page[first:], `<option value="Notification on another device">Notification on another device (recommended)</option>`) {
		t.Fatalf("approve-on-device not first and recommended:\n%s", page)
	}
	fields := rawStatus(t, ls)["fields"].([]any)
	f := fields[0].(map[string]any)
	if f["recommended"] != "Notification on another device" || len(f["options"].([]any)) != 3 {
		t.Fatalf("agent not told the options and the recommended one: %v", f)
	}
}

// approvalLogin waits for approval on another device until told to go back.
type approvalLogin struct {
	bridgev2.LoginProcess
	waits      chan context.Context
	cancelErr  error
	approveNow chan struct{}
}

func waitStep() *bridgev2.LoginStep {
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeDisplayAndWait, StepID: "afad_wait",
		Instructions:         l10n.Unlocalized("We sent a notification to your phone."),
		DisplayAndWaitParams: &bridgev2.LoginDisplayAndWaitParams{Type: bridgev2.LoginDisplayTypeNothing, CanCancel: true}}
}

func (p *approvalLogin) Wait(ctx context.Context) (*bridgev2.LoginStep, error) {
	p.waits <- ctx
	select {
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case <-p.approveNow:
		return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
	}
}

func (p *approvalLogin) CancelStep(context.Context) (*bridgev2.LoginStep, error) {
	if p.cancelErr != nil {
		return nil, p.cancelErr
	}
	return methodChoice(), nil
}

func startWaiting(t *testing.T, p *approvalLogin) (*loginSession, string, string) {
	t.Helper()
	host := newTestHost(t)
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger"}, formHost: host, proc: p,
		step: credentialsStep("")}
	link := rawStatus(t, ls)["login_url"].(string) // the page opens at the credentials step
	if err := ls.transition(ls.currentStep(), func() (*bridgev2.LoginStep, error) { return waitStep(), nil }); err != nil {
		t.Fatal(err)
	}
	<-p.waits
	return ls, link, host.srv.URL
}

func TestGoBackFromWaitingForApproval(t *testing.T) {
	p := &approvalLogin{waits: make(chan context.Context, 2), approveNow: make(chan struct{})}
	ls, link, origin := startWaiting(t, p)
	page := getPage(t, link)
	if !strings.Contains(page, "We sent a notification to your phone.") || !strings.Contains(page, "Try another way") || !strings.Contains(page, `http-equiv="refresh"`) {
		t.Fatalf("waiting page:\n%s", page)
	}
	postForm(t, link, origin, url.Values{"action": {"another"}}, http.StatusOK)
	if !strings.Contains(getPage(t, link), `<option value="Notification on another device">`) {
		t.Fatal("did not go back to the method choice")
	}
	if rawStatus(t, ls)["status"] != "needs_input" {
		t.Fatal("login did not move on")
	}
}

func TestRefusedGoBackKeepsWaiting(t *testing.T) {
	p := &approvalLogin{waits: make(chan context.Context, 2), approveNow: make(chan struct{}), cancelErr: errors.New("current login step cannot be cancelled")}
	ls, link, origin := startWaiting(t, p)
	postForm(t, link, origin, url.Values{"action": {"another"}}, http.StatusOK)
	page := getPage(t, link)
	if !strings.Contains(page, "doesn&#39;t offer another way") || !strings.Contains(page, "We sent a notification") {
		t.Fatalf("expected a notice on the same step:\n%s", page)
	}
	// Waiting resumed, and approving still completes the login.
	<-p.waits
	close(p.approveNow)
	deadline := time.Now().Add(5 * time.Second)
	for rawStatus(t, ls)["status"] != "complete" {
		if time.Now().After(deadline) {
			t.Fatalf("not complete: %v", rawStatus(t, ls))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func googleStep() *bridgev2.LoginStep {
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeCookies, StepID: "fi.mau.meta.messengerlite.google_oauth",
		Instructions: l10n.Unlocalized("Sign in with your Google account."),
		CookiesParams: &bridgev2.LoginCookiesParams{URL: "https://accounts.google.com/o/oauth2/auth?client_id=x",
			Fields: []bridgev2.LoginCookieField{{ID: "oauth_token", Required: true, Sources: []bridgev2.LoginCookieFieldSource{
				{Type: bridgev2.LoginCookieTypeRedirectURL, RequestURLRegex: `^fb://auth-platform-continue/`},
				{Type: bridgev2.LoginCookieTypeSpecial, Name: "oauth_token"},
			}}}}}
}

func TestVerifyWithGooglePage(t *testing.T) {
	noCloudBrowser(t)
	host := newTestHost(t)
	var got []string
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger"}, formHost: host, step: googleStep(),
		proc: cookieTestLogin{submit: func(v map[string]string) (*bridgev2.LoginStep, error) {
			got = append(got, v["oauth_token"])
			return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
		}}}
	link := rawStatus(t, ls)["login_url"].(string)
	page := getPage(t, link)
	for _, want := range []string{`href="https://accounts.google.com/o/oauth2/auth?client_id=x"`, "Continue with Google", "https://www.facebook.com/oauth2/redirect/", "Ignore or cancel that prompt", `name="oauth_token"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("page lacks %s:\n%s", want, page)
		}
	}
	if strings.Contains(page, "developer tools to copy") || strings.Contains(page, "redirect_url") {
		t.Fatal("still shown as a cookie form")
	}
	// Bad pastes are explained and the login stays on the step.
	for _, bad := range []string{"hello", "https://example.com/?state=a&code=b", "fb://auth-platform-continue/?foo=1"} {
		postForm(t, link, host.srv.URL, url.Values{"oauth_token": {bad}}, http.StatusBadRequest)
	}
	if len(got) != 0 || rawStatus(t, ls)["status"] != "waiting_for_user" {
		t.Fatal("a bad paste reached the network or ended the login")
	}
	// A console line around the link is fine.
	postForm(t, link, host.srv.URL, url.Values{"oauth_token": {`Failed to launch 'fb://auth-platform-continue/?context_data=abc%3D&x=1' because the scheme does not have a registered handler.`}}, http.StatusOK)
	if len(got) != 1 || got[0] != "fb://auth-platform-continue/?context_data=abc%3D&x=1" {
		t.Fatalf("network got %q", got)
	}
}

// What a desktop browser really shows: the Facebook page Google returned to.
func TestVerifyWithGoogleFromLandedAddress(t *testing.T) {
	noCloudBrowser(t)
	const landed = "https://www.facebook.com/oauth2/redirect/?state=S&iss=https%3A%2F%2Faccounts.google.com&code=C&_rdr"
	var resolveErr error
	resolveOAuthReturn = func(_ context.Context, u *url.URL) (string, error) {
		if u.Query().Get("code") != "C" || u.Query().Get("state") != "S" {
			t.Errorf("resolver got %s", u)
		}
		return "fb://auth-platform-continue/?context_data=OK", resolveErr
	}
	t.Cleanup(func() { resolveOAuthReturn = fetchMetaOAuthReturn })

	host := newTestHost(t)
	var got []string
	ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger"}, formHost: host, step: googleStep(),
		proc: cookieTestLogin{submit: func(v map[string]string) (*bridgev2.LoginStep, error) {
			got = append(got, v["oauth_token"])
			return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
		}}}
	link := rawStatus(t, ls)["login_url"].(string)

	// Facebook does not hand back the link: explained, and the user can retry.
	resolveErr = errors.New("Facebook did not hand back the confirmation (302 m.facebook.com/oauth2/redirect/)")
	postForm(t, link, host.srv.URL, url.Values{"oauth_token": {landed}}, http.StatusOK)
	if page := getPage(t, link); !strings.Contains(page, "did not hand back the confirmation") || !strings.Contains(page, "Continue with Google") {
		t.Fatalf("expected the reason on the same step:\n%s", page)
	}
	if len(got) != 0 || rawStatus(t, ls)["status"] != "waiting_for_user" {
		t.Fatal("a failed lookup reached the network or ended the login")
	}

	resolveErr = nil
	postForm(t, link, host.srv.URL, url.Values{"oauth_token": {landed}}, http.StatusOK)
	if len(got) != 1 || got[0] != "fb://auth-platform-continue/?context_data=OK" || rawStatus(t, ls)["status"] != "complete" {
		t.Fatalf("network got %q", got)
	}
}

func TestFetchMetaOAuthReturn(t *testing.T) {
	var gotUA, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA, gotQuery = r.UserAgent(), r.URL.RawQuery
		switch r.URL.Query().Get("code") {
		case "redirect":
			http.Redirect(w, r, "/next", http.StatusFound)
		case "script":
			_, _ = io.WriteString(w, `<script>window.location.href = "fb:\/\/auth-platform-continue\/?context_data=abc\u0026x=1";</script>`)
		default:
			_, _ = io.WriteString(w, "<html>log in to Facebook</html>")
		}
	}))
	t.Cleanup(srv.Close)
	metaOAuthBase = srv.URL
	t.Cleanup(func() { metaOAuthBase = "https://m.facebook.com" })

	landed := func(code string) *url.URL {
		u, _ := url.Parse("https://www.facebook.com/oauth2/redirect/?state=S&code=" + code + "&_rdr")
		return u
	}
	link, err := fetchMetaOAuthReturn(t.Context(), landed("script"))
	if err != nil || link != "fb://auth-platform-continue/?context_data=abc&x=1" {
		t.Fatalf("got %q, %v", link, err)
	}
	if !strings.Contains(gotUA, "Mobile") || strings.Contains(gotQuery, "_rdr") {
		t.Fatalf("not asked as a phone: UA %q query %q", gotUA, gotQuery)
	}
	_, err = fetchMetaOAuthReturn(t.Context(), landed("nothing"))
	if err == nil || !strings.Contains(err.Error(), "200 ") || strings.Contains(err.Error(), "code=") {
		t.Fatalf("want a reason without the code, got %v", err)
	}

	// A network error names the cause, not the address with the code.
	closed := httptest.NewServer(http.NotFoundHandler())
	metaOAuthBase = closed.URL
	closed.Close()
	_, err = fetchMetaOAuthReturn(t.Context(), landed("SECRETCODE"))
	if err == nil || strings.Contains(err.Error(), "SECRETCODE") || !strings.Contains(err.Error(), "could not reach Facebook") {
		t.Fatalf("want the cause without the code, got %v", err)
	}
}

func TestSignInErrorEchoes(t *testing.T) {
	for _, c := range []struct {
		msg, v string
		want   bool
	}{
		{"Code 123 is wrong", "123", true},
		{"123 is wrong", "123", true},
		{"wrong code (42)", "42", true},
		{"Try again in 10 minutes", "1", false},
		{"Enter the 6-digit code", "6", true},
		{"Wrong password hunter2", "hunter2", true},
		{"Wrong password", "", false},
		{"Wrong password", "  ", false},
		{"Account a1b2 locked", "a1", false},
	} {
		if got := echoes(c.msg, c.v); got != c.want {
			t.Errorf("echoes(%q, %q) = %v", c.msg, c.v, got)
		}
	}
}

func TestGooglePasteParsing(t *testing.T) {
	f := googleStep().CookiesParams.Fields[0]
	for in, want := range map[string]string{
		"fb://auth-platform-continue/?context_data=Q":                         "fb://auth-platform-continue/?context_data=Q",
		"  fb://auth-platform-continue/?context_data=Q\n":                     "fb://auth-platform-continue/?context_data=Q",
		`"fb://auth-platform-continue/?context_data=Q".`:                      "fb://auth-platform-continue/?context_data=Q",
		"https://m.facebook.com/oauth2/redirect/?error=access_denied&state=s": "https://m.facebook.com/oauth2/redirect/?error=access_denied&state=s",
		"https://m.facebook.com/oauth2/redirect/#error=access_denied":         "https://m.facebook.com/oauth2/redirect/#error=access_denied",
	} {
		if got, landed, err := redirectFromPaste(f, in); err != nil || got != want || landed != nil {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	_, landed, err := redirectFromPaste(f, " https://www.facebook.com/oauth2/redirect/?state=S&code=C&_rdr ")
	if err != nil || landed == nil || landed.Query().Get("code") != "C" {
		t.Fatalf("landed address not recognized: %v %v", landed, err)
	}
}

// googleJumpLogin goes from the password straight to "Verify with Google",
// as Meta does for some accounts.
type googleJumpLogin struct {
	bridgev2.LoginProcess
	cancelErr error
	cancels   int
}

func (p *googleJumpLogin) SubmitUserInput(_ context.Context, v map[string]string) (*bridgev2.LoginStep, error) {
	if v["password"] != "" {
		return googleStep(), nil
	}
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
}

func (p *googleJumpLogin) SubmitCookies(context.Context, map[string]string) (*bridgev2.LoginStep, error) {
	return &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeComplete}, nil
}

func (p *googleJumpLogin) CancelStep(context.Context) (*bridgev2.LoginStep, error) {
	p.cancels++
	if p.cancelErr != nil {
		return nil, p.cancelErr
	}
	return methodChoice(), nil
}

func TestGoogleJumpLeadsToMethodList(t *testing.T) {
	noCloudBrowser(t)
	for _, insists := range []bool{false, true} {
		p := &googleJumpLogin{}
		if insists {
			p.cancelErr = errors.New("current login step cannot be cancelled")
		}
		host := newTestHost(t)
		ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger"}, formHost: host, proc: p, step: credentialsStep("")}
		link := rawStatus(t, ls)["login_url"].(string)
		postForm(t, link, host.srv.URL, url.Values{"username": {"me@example.com"}, "password": {testPassword}}, http.StatusOK)
		page := getPage(t, link)
		if p.cancels != 1 {
			t.Fatalf("insists=%v: tried to leave the Google step %d times", insists, p.cancels)
		}
		if !insists && !strings.Contains(page, `<option value="Notification on another device">Notification on another device (recommended)</option>`) {
			t.Fatalf("expected the method list with approval preselected:\n%s", page)
		}
		if insists && (!strings.Contains(page, "Continue with Google") || !strings.Contains(page, "asks this account to confirm") ||
			strings.Contains(page, `class="err"`) || strings.Contains(page, "Try another way")) {
			t.Fatalf("expected the Google step, without an error or a button Facebook already refused:\n%s", page)
		}
	}
}

// The page shows the network's logo with SealGate's mark in its corner, or
// SealGate's mark alone for a network without one, and follows the user's
// light or dark color scheme.
func TestPageLogo(t *testing.T) {
	render := func(id string) string {
		rec := httptest.NewRecorder()
		renderPage(rec, http.StatusOK, pageView{Network: "Net", NetworkID: id})
		return rec.Body.String()
	}
	fb := render("messenger")
	for _, want := range []string{`aria-label="Facebook"`, `<img class="badge" alt="" src="data:image/png;base64,`, "prefers-color-scheme:dark", "color-scheme:light dark"} {
		if !strings.Contains(fb, want) {
			t.Errorf("Messenger page lacks %q", want)
		}
	}
	other := render("telegram")
	if strings.Contains(other, "<svg") || strings.Contains(other, `class="badge"`) {
		t.Error("a network without a logo got one")
	}
	if !strings.Contains(other, `<div class="logo"><img alt="" src="data:image/png;base64,`) {
		t.Error("a network without a logo lacks SealGate's mark")
	}
}

// A network's page can drop an instruction the page already gives (keeping
// the error in front of it), relabel a field and name the account.
func TestPageWording(t *testing.T) {
	const hidden = "Enter your Facebook credentials. The Messenger network will only work with Facebook accounts."
	view := func(instructions string) pageView {
		ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger", Prefs: loginprefs.Prefs{
			AccountName: "Facebook", HiddenInstructions: []string{hidden}, FieldLabels: map[string]string{"username": "Phone number or email address"}}},
			step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, Instructions: l10n.Unlocalized(instructions), UserInputParams: &bridgev2.LoginUserInputParams{
				Fields: []bridgev2.LoginInputDataField{{ID: "username", Name: l10n.Unlocalized("Username or email address"), Type: bridgev2.LoginInputFieldTypeUsername},
					{ID: "password", Name: l10n.Unlocalized("Password"), Type: bridgev2.LoginInputFieldTypePassword}}}}}
		return ls.view()
	}
	v := view(hidden)
	if v.Message != "" || v.Error != "" {
		t.Errorf("message %q, error %q; want neither", v.Message, v.Error)
	}
	if v.Fields[0].Label != "Phone number or email address" || v.Fields[1].Label != "Password" {
		t.Errorf("labels %q, %q", v.Fields[0].Label, v.Fields[1].Label)
	}
	if v := view("The password you entered is incorrect. " + hidden); v.Message != "" || v.Error != "The password you entered is incorrect." {
		t.Errorf("message %q, error %q; want only the error", v.Message, v.Error)
	}
	if v := view("Wrong password.. " + hidden); v.Error != "Wrong password." {
		t.Errorf("error %q; want one full stop", v.Error)
	}
	if v := view("Enter the code."); v.Message != "Enter the code." || v.Error != "" {
		t.Errorf("an instruction without a hidden sentence changed: %q, %q", v.Message, v.Error)
	}
	rec := httptest.NewRecorder()
	v.Account = "Facebook"
	renderPage(rec, http.StatusOK, v)
	if !strings.Contains(rec.Body.String(), "Your agent never sees your Facebook credentials.") {
		t.Error("the page doesn't name the account")
	}
}

// Messenger's PIN step: what went wrong shows as an error, without the
// instructions repeated after it; the field always says the PIN can be left
// empty; and the "Was this you?" note is gone.
func TestPINStep(t *testing.T) {
	const instr = "Enter your Messenger secure storage PIN to restore encrypted chat history. Leave it empty to continue without restoring history."
	const hint = "You can leave it empty to continue without it."
	view := func(instructions string) pageView {
		ls := &loginSession{ctx: t.Context(), net: &Net{ID: "messenger", Name: "Facebook Messenger", Prefs: loginprefs.Prefs{
			PageNote: "Select Yes, it was me.", HiddenInstructions: []string{instr}, FieldHints: map[string]string{"pin": hint}, NoteHiddenFor: []string{"pin"}}},
			step: &bridgev2.LoginStep{Type: bridgev2.LoginStepTypeUserInput, Instructions: l10n.Unlocalized(instructions), UserInputParams: &bridgev2.LoginUserInputParams{
				Fields: []bridgev2.LoginInputDataField{{ID: "pin", Name: l10n.Unlocalized("Secure storage PIN"), Type: bridgev2.LoginInputFieldTypePassword, Optional: true}}}}}
		return ls.view()
	}
	for instructions, wantErr := range map[string]string{
		instr: "",
		"Couldn't verify your PIN. Messenger reports 4 attempts remaining.\n\n" + instr: "Couldn't verify your PIN. Messenger reports 4 attempts remaining.",
	} {
		v := view(instructions)
		if v.Error != wantErr || v.Message != "" || v.Note != "" || v.Fields[0].Hint != hint {
			t.Errorf("%q: error %q, message %q, note %q, hint %q", instructions, v.Error, v.Message, v.Note, v.Fields[0].Hint)
		}
	}
}
