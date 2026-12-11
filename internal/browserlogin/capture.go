package browserlogin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix/bridgev2"
)

// ErrClosed means the user closed the browser before signing in.
var ErrClosed = errors.New("the sign-in window was closed before sign-in finished")

const maxRequests = 400

// Session is one browser window collecting the values for one cookies step.
type Session struct {
	params *bridgev2.LoginCookiesParams
	cmd    *exec.Cmd
	dir    string
	cdp    *cdp
	exited chan struct{}

	mu          sync.Mutex
	obs         observed
	reqs        map[string]*request
	order       []string
	mainTarget  string
	mainSess    string
	sessions    map[string]string // targetID -> sessionID
	urls        map[string]string // targetID -> URL
	extracting  bool
	lastExtract time.Time

	done   chan struct{}
	values map[string]string
	err    error
}

// Start opens browserPath on the step's URL and collects its fields in the
// background until they are all present, ctx ends, or the user closes the window.
func Start(ctx context.Context, browserPath string, p *bridgev2.LoginCookiesParams) (*Session, error) {
	if p == nil || p.URL == "" {
		return nil, errors.New("login step has no URL")
	}
	dir, err := os.MkdirTemp("", "message-mcp-login-")
	if err != nil {
		return nil, err
	}
	args := []string{
		"--remote-debugging-port=0",
		"--user-data-dir=" + dir,
		"--no-first-run", "--no-default-browser-check", "--disable-sync",
		"--password-store=basic", "--use-mock-keychain",
		"--disable-features=Translate,OptimizationHints,MediaRouter",
		"--disable-background-networking", "--disable-component-update",
		"--window-size=1100,900", "--new-window",
	}
	if p.UserAgent != "" {
		args = append(args, "--user-agent="+p.UserAgent)
	}
	if p.Hidden {
		args = append(args, "--headless=new")
	}
	if os.Geteuid() == 0 {
		// Chromium refuses to start as root (containers) unless its sandbox is off.
		args = append(args, "--no-sandbox")
	}
	args = append(args, "about:blank")
	cmd := exec.Command(browserPath, args...)
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("could not open browser: %w", err)
	}
	s := &Session{params: p, cmd: cmd, dir: dir, exited: make(chan struct{}), done: make(chan struct{}),
		reqs: map[string]*request{}, sessions: map[string]string{}, urls: map[string]string{}}
	s.obs.Extracted = map[string]string{}
	go func() { _ = cmd.Wait(); close(s.exited) }()

	wsURL, err := s.devtoolsURL(ctx)
	if err == nil {
		s.cdp, err = dialCDP(ctx, wsURL, s.onEvent)
	}
	if err == nil {
		err = s.setup(ctx)
	}
	if err != nil {
		s.cleanup()
		return nil, fmt.Errorf("could not control browser: %w", err)
	}
	go s.run(ctx)
	return s, nil
}

// Done is closed when the session has a result.
func (s *Session) Done() <-chan struct{} { return s.done }

// Result returns the collected values, or why collection failed.
func (s *Session) Result() (map[string]string, error) {
	<-s.done
	return s.values, s.err
}

func (s *Session) devtoolsURL(ctx context.Context) (string, error) {
	file := filepath.Join(s.dir, "DevToolsActivePort")
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(file); err == nil {
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			if len(lines) == 2 {
				return "ws://127.0.0.1:" + strings.TrimSpace(lines[0]) + strings.TrimSpace(lines[1]), nil
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-s.exited:
			return "", errors.New("the browser exited at startup")
		case <-time.After(100 * time.Millisecond):
		}
	}
	return "", errors.New("browser did not start DevTools")
}

func (s *Session) setup(ctx context.Context) error {
	if err := s.cdp.call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		return err
	}
	var targets struct {
		TargetInfos []targetInfo `json:"targetInfos"`
	}
	if err := s.cdp.call(ctx, "", "Target.getTargets", nil, &targets); err != nil {
		return err
	}
	var main string
	for _, t := range targets.TargetInfos {
		if t.Type == "page" {
			main = t.TargetID
			break
		}
	}
	if main == "" {
		var created struct {
			TargetID string `json:"targetId"`
		}
		if err := s.cdp.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &created); err != nil {
			return err
		}
		main = created.TargetID
	}
	sess, err := s.attach(ctx, main)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.mainTarget, s.mainSess = main, sess
	s.mu.Unlock()
	if len(s.params.InitialCookies) > 0 {
		var cookies []map[string]any
		for _, c := range s.params.InitialCookies {
			path := c.Path
			if path == "" {
				path = "/"
			}
			cookies = append(cookies, map[string]any{"name": c.Name, "value": c.Value, "domain": c.Domain,
				"path": path, "secure": c.Secure, "httpOnly": c.HTTPOnly})
		}
		if err := s.cdp.call(ctx, "", "Storage.setCookies", map[string]any{"cookies": cookies}, nil); err != nil {
			return err
		}
	}
	return s.cdp.call(ctx, sess, "Page.navigate", map[string]any{"url": s.params.URL}, nil)
}

type targetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	URL      string `json:"url"`
}

func (s *Session) attach(ctx context.Context, targetID string) (string, error) {
	var res struct {
		SessionID string `json:"sessionId"`
	}
	if err := s.cdp.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, &res); err != nil {
		return "", err
	}
	s.mu.Lock()
	s.sessions[targetID] = res.SessionID
	s.mu.Unlock()
	if err := s.cdp.call(ctx, res.SessionID, "Network.enable", map[string]any{"maxPostDataSize": 256 << 10}, nil); err != nil {
		return "", err
	}
	return res.SessionID, s.cdp.call(ctx, res.SessionID, "Page.enable", nil, nil)
}

// onEvent runs on the CDP read loop: record data, never call back synchronously.
func (s *Session) onEvent(method, sessionID string, raw json.RawMessage) {
	switch method {
	case "Target.targetCreated", "Target.targetInfoChanged":
		var ev struct {
			TargetInfo targetInfo `json:"targetInfo"`
		}
		if json.Unmarshal(raw, &ev) != nil || ev.TargetInfo.Type != "page" {
			return
		}
		s.mu.Lock()
		s.urls[ev.TargetInfo.TargetID] = ev.TargetInfo.URL
		_, known := s.sessions[ev.TargetInfo.TargetID]
		s.mu.Unlock()
		if method == "Target.targetCreated" && !known {
			// Popups, e.g. "Sign in with Google", get the same capture.
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_, _ = s.attach(ctx, ev.TargetInfo.TargetID)
			}()
		}
	case "Target.targetDestroyed":
		var ev struct {
			TargetID string `json:"targetId"`
		}
		if json.Unmarshal(raw, &ev) == nil {
			s.mu.Lock()
			delete(s.urls, ev.TargetID)
			delete(s.sessions, ev.TargetID)
			s.mu.Unlock()
		}
	case "Network.requestWillBeSent":
		var ev struct {
			RequestID string `json:"requestId"`
			Request   struct {
				URL         string            `json:"url"`
				Headers     map[string]string `json:"headers"`
				PostData    string            `json:"postData"`
				HasPostData bool              `json:"hasPostData"`
			} `json:"request"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			return
		}
		s.mu.Lock()
		r := s.request(ev.RequestID)
		r.URL = ev.Request.URL
		mergeHeaders(r, ev.Request.Headers)
		if ev.Request.PostData != "" {
			r.Body = ev.Request.PostData
		}
		s.mu.Unlock()
		if ev.Request.HasPostData && ev.Request.PostData == "" {
			go s.fetchBody(sessionID, ev.RequestID)
		}
	case "Network.requestWillBeSentExtraInfo":
		// The headers actually sent, including Cookie and Authorization.
		var ev struct {
			RequestID string            `json:"requestId"`
			Headers   map[string]string `json:"headers"`
		}
		if json.Unmarshal(raw, &ev) == nil {
			s.mu.Lock()
			mergeHeaders(s.request(ev.RequestID), ev.Headers)
			s.mu.Unlock()
		}
	}
}

// request returns the record for id, creating it. Caller holds mu.
func (s *Session) request(id string) *request {
	if r := s.reqs[id]; r != nil {
		return r
	}
	r := &request{Headers: map[string]string{}}
	s.reqs[id] = r
	s.order = append(s.order, id)
	if len(s.order) > maxRequests {
		delete(s.reqs, s.order[0])
		s.order = s.order[1:]
	}
	return r
}

func mergeHeaders(r *request, h map[string]string) {
	for k, v := range h {
		k = strings.ToLower(k)
		r.Headers[k] = v
		if k == "content-type" {
			r.ContentType = v
		}
	}
}

func (s *Session) fetchBody(sessionID, requestID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var res struct {
		PostData string `json:"postData"`
	}
	if s.cdp.call(ctx, sessionID, "Network.getRequestPostData", map[string]any{"requestId": requestID}, &res) == nil {
		s.mu.Lock()
		if r := s.reqs[requestID]; r != nil {
			r.Body = res.PostData
		}
		s.mu.Unlock()
	}
}

func (s *Session) snapshot() observed {
	s.mu.Lock()
	defer s.mu.Unlock()
	obs := s.obs
	obs.Extracted = make(map[string]string, len(s.obs.Extracted))
	for k, v := range s.obs.Extracted {
		obs.Extracted[k] = v
	}
	obs.Requests = make([]request, 0, len(s.order))
	for _, id := range s.order {
		// Copy the header map too: onEvent keeps adding to the live one.
		r := *s.reqs[id]
		r.Headers = make(map[string]string, len(r.Headers))
		for k, v := range s.reqs[id].Headers {
			r.Headers[k] = v
		}
		obs.Requests = append(obs.Requests, r)
	}
	obs.URLs = nil
	for _, u := range s.urls {
		obs.URLs = append(obs.URLs, u)
	}
	return obs
}

func (s *Session) run(ctx context.Context) {
	defer s.cleanup()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.finish(nil, ctx.Err())
			return
		case <-s.exited:
			obs := s.snapshot()
			values, missing := resolve(s.params.Fields, &obs)
			if len(missing) == 0 {
				s.finish(values, nil)
			} else {
				s.finish(nil, ErrClosed)
			}
			return
		case <-tick.C:
		}
		s.poll(ctx)
		obs := s.snapshot()
		values, missing := resolve(s.params.Fields, &obs)
		if len(missing) == 0 && urlMatches(s.params.WaitForURLPattern, obs.URLs) {
			s.finish(values, nil)
			return
		}
	}
}

func (s *Session) poll(ctx context.Context) {
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var cookies struct {
		Cookies []cookie `json:"cookies"`
	}
	if s.cdp.call(callCtx, "", "Storage.getCookies", nil, &cookies) == nil {
		s.mu.Lock()
		s.obs.Cookies = cookies.Cookies
		s.mu.Unlock()
	}
	s.mu.Lock()
	main := s.mainSess
	needJS := s.params.ExtractJS != "" && !s.extracting && time.Since(s.lastExtract) > 2*time.Second
	if needJS {
		s.extracting, s.lastExtract = true, time.Now()
	}
	s.mu.Unlock()
	var local struct {
		Result struct {
			Value map[string]any `json:"value"`
		} `json:"result"`
	}
	if s.cdp.call(callCtx, main, "Runtime.evaluate", map[string]any{
		"expression":    `(()=>{try{return Object.fromEntries(Object.entries(localStorage))}catch(e){return {}}})()`,
		"returnByValue": true,
	}, &local) == nil {
		m := map[string]string{}
		for k, v := range local.Result.Value {
			m[k] = scalar(v)
		}
		s.mu.Lock()
		s.obs.Local = m
		s.mu.Unlock()
	}
	if needJS {
		go s.extract(ctx, main)
	}
}

// extract runs the connector's ExtractJS; it resolves once the page has the
// values, so it may run for a long time. A navigation aborts it; poll reruns it.
func (s *Session) extract(ctx context.Context, sessionID string) {
	defer func() {
		s.mu.Lock()
		s.extracting = false
		s.mu.Unlock()
	}()
	var res struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	err := s.cdp.call(ctx, sessionID, "Runtime.evaluate", map[string]any{
		"expression": s.params.ExtractJS, "awaitPromise": true, "returnByValue": true, "userGesture": true,
	}, &res)
	if err != nil || res.ExceptionDetails != nil {
		return
	}
	m, ok := res.Result.Value.(map[string]any)
	if !ok {
		return
	}
	s.mu.Lock()
	for k, v := range m {
		if str := scalar(v); str != "" {
			s.obs.Extracted[k] = str
		}
	}
	s.mu.Unlock()
}

func (s *Session) finish(values map[string]string, err error) {
	s.values, s.err = values, err
	close(s.done)
}

func (s *Session) cleanup() {
	if s.cdp != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.cdp.call(ctx, "", "Browser.close", nil, nil)
		cancel()
		s.cdp.close()
	}
	select {
	case <-s.exited:
	case <-time.After(5 * time.Second):
		_ = s.cmd.Process.Kill()
		<-s.exited
	}
	_ = os.RemoveAll(s.dir)
}
