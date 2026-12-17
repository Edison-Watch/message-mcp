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

	cancel  context.CancelFunc
	cleaned chan struct{}

	mu         sync.Mutex
	obs        observed
	reqs       map[string]*request
	order      []string
	pages      map[string]string        // page targetID -> sessionID
	attached   map[string]chan struct{} // targetID -> closed once watching it, pages and workers
	urls       map[string]string        // page targetID -> URL
	local      map[string]map[string]string
	extracting map[string]bool      // page sessionID -> ExtractJS running
	lastJS     map[string]time.Time // page sessionID -> last ExtractJS start
	noPages    int                  // consecutive polls that found no open page

	done   chan struct{}
	values map[string]string
	err    error
}

// live holds every running session so CloseAll can clean them up on exit.
var live = struct {
	sync.Mutex
	m map[*Session]struct{}
	// closed is set by CloseAll; a session that registers afterwards stops
	// itself, so a window still launching at exit is not left behind.
	closed bool
	// starting counts Start calls in progress, which CloseAll waits for.
	starting sync.WaitGroup
}{m: map[*Session]struct{}{}}

// CloseAll stops every running sign-in window and waits up to timeout in
// total for them to close their browsers and delete their temporary profiles,
// which hold live session cookies. The bound is overall, not per window, so
// exit never waits longer than timeout. Call it before the process exits.
func CloseAll(timeout time.Duration) {
	live.Lock()
	live.closed = true
	var all []*Session
	for s := range live.m {
		all = append(all, s)
	}
	live.Unlock()
	deadline := time.After(timeout)
	for _, s := range all {
		s.cancel()
	}
	// A Start in progress registers after the snapshot, sees closed, cancels
	// itself and cleans up before returning.
	started := make(chan struct{})
	go func() { live.starting.Wait(); close(started) }()
	select {
	case <-started:
	case <-deadline:
		return
	}
	for _, s := range all {
		select {
		case <-s.cleaned:
		case <-deadline:
			return
		}
	}
}

// profilePrefix names the temporary browser profiles, so SweepStale can find
// ones left behind by a process that was killed before it could clean up.
const profilePrefix = "message-mcp-login-"

// SweepStale deletes temporary browser profiles older than an hour. A login
// window lives at most 15 minutes, so these belong to no running login.
func SweepStale() {
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), profilePrefix+"*"))
	for _, d := range dirs {
		if info, err := os.Stat(d); err == nil && info.IsDir() && time.Since(info.ModTime()) > time.Hour {
			_ = os.RemoveAll(d)
		}
	}
}

// Start opens browserPath on the step's URL and collects its fields in the
// background until they are all present, ctx ends, or the user closes the window.
func Start(ctx context.Context, browserPath string, p *bridgev2.LoginCookiesParams) (*Session, error) {
	if p == nil || p.URL == "" {
		return nil, errors.New("login step has no URL")
	}
	live.Lock()
	if live.closed {
		live.Unlock()
		return nil, errors.New("shutting down")
	}
	live.starting.Add(1)
	live.Unlock()
	defer live.starting.Done()
	// Smoke tests confine only throwaway profiles to their cleanup directory.
	dir, err := os.MkdirTemp(os.Getenv("MESSAGE_MCP_BROWSER_TMPDIR"), profilePrefix)
	if err != nil {
		return nil, err
	}
	args := []string{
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
	if usePipe {
		args = append(args, "--remote-debugging-pipe")
	} else {
		args = append(args, "--remote-debugging-port=0")
	}
	args = append(args, "about:blank")
	cmd := exec.Command(browserPath, args...)
	cmd.Env = browserEnv()
	var pipe transport
	closeChild := func() {}
	if usePipe {
		if pipe, closeChild, err = attachPipes(cmd); err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	err = cmd.Start()
	// Drop our copies of the browser's pipe ends at once: if the browser
	// exits, reads must see EOF and writes must fail instead of blocking.
	closeChild()
	if err != nil {
		if pipe != nil {
			pipe.close()
		}
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("could not open browser: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Session{params: p, cmd: cmd, dir: dir, exited: make(chan struct{}), done: make(chan struct{}),
		cancel: cancel, cleaned: make(chan struct{}),
		reqs: map[string]*request{}, pages: map[string]string{}, attached: map[string]chan struct{}{},
		urls: map[string]string{}, local: map[string]map[string]string{},
		extracting: map[string]bool{}, lastJS: map[string]time.Time{}}
	s.obs.Extracted = map[string]string{}
	go func() { _ = cmd.Wait(); close(s.exited) }()
	live.Lock()
	live.m[s] = struct{}{}
	if live.closed {
		// CloseAll ran while the browser was launching.
		cancel()
	}
	live.Unlock()

	if pipe != nil {
		s.cdp = newCDP(pipe, s.onEvent)
	} else {
		var wsURL string
		wsURL, err = s.devtoolsURL(ctx)
		if err == nil {
			s.cdp, err = dialCDP(ctx, wsURL, s.onEvent)
		}
	}
	if err == nil {
		err = s.setup(ctx)
	}
	if err != nil {
		cancel()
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
	sess, err := s.attach(ctx, main, "page")
	if err != nil {
		return err
	}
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

// capturedTypes are the targets whose network traffic is watched. Sites such
// as Slack make their API calls from workers, not from the page itself.
var capturedTypes = map[string]bool{"page": true, "iframe": true, "worker": true, "shared_worker": true, "service_worker": true}

// attach starts watching a target the browser already runs.
func (s *Session) attach(ctx context.Context, targetID, kind string) (string, error) {
	s.mu.Lock()
	if ready, ok := s.attached[targetID]; ok {
		// Another caller is attaching it (setup and targetCreated race for
		// the first tab): wait for that one.
		s.mu.Unlock()
		select {
		case <-ready:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if sess := s.pages[targetID]; sess != "" || kind != "page" {
			return sess, nil
		}
		return "", errors.New("could not attach to the browser tab")
	}
	ready := make(chan struct{})
	s.attached[targetID] = ready
	s.mu.Unlock()
	defer close(ready)
	var res struct {
		SessionID string `json:"sessionId"`
	}
	if err := s.cdp.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, &res); err != nil {
		return "", err
	}
	return res.SessionID, s.watch(ctx, targetID, res.SessionID, kind, false)
}

// watch enables capture on an attached target. Pages also auto-attach their
// dedicated workers and cross-site frames, which arrive as attachedToTarget.
func (s *Session) watch(ctx context.Context, targetID, sessionID, kind string, waiting bool) error {
	if kind == "page" {
		s.mu.Lock()
		s.pages[targetID] = sessionID
		s.mu.Unlock()
	}
	err := s.cdp.call(ctx, sessionID, "Network.enable", map[string]any{"maxPostDataSize": 256 << 10}, nil)
	if err == nil && (kind == "page" || kind == "iframe") {
		err = s.cdp.call(ctx, sessionID, "Target.setAutoAttach",
			// Paused until watch has enabled Network, so a new worker or
			// frame cannot send a request before capture starts.
			map[string]any{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}, nil)
	}
	if err == nil && kind == "page" {
		err = s.cdp.call(ctx, sessionID, "Page.enable", nil, nil)
	}
	if waiting {
		_ = s.cdp.call(ctx, sessionID, "Runtime.runIfWaitingForDebugger", nil, nil)
	}
	return err
}

// onEvent runs on the CDP read loop: record data, never call back synchronously.
func (s *Session) onEvent(method, sessionID string, raw json.RawMessage) {
	switch method {
	case "Target.targetCreated", "Target.targetInfoChanged":
		var ev struct {
			TargetInfo targetInfo `json:"targetInfo"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			return
		}
		ti := ev.TargetInfo
		if ti.Type == "page" {
			s.mu.Lock()
			s.urls[ti.TargetID] = ti.URL
			s.mu.Unlock()
		}
		if method == "Target.targetCreated" && (ti.Type == "page" || ti.Type == "shared_worker" || ti.Type == "service_worker") {
			// New tabs and popups (e.g. "Sign in with Google", or the tab a
			// sign-in link opens) get the same capture, and so do workers.
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_, _ = s.attach(ctx, ti.TargetID, ti.Type)
			}()
		}
	case "Target.attachedToTarget":
		// Auto-attached from a page: a dedicated worker or a cross-site frame.
		var ev struct {
			SessionID          string     `json:"sessionId"`
			TargetInfo         targetInfo `json:"targetInfo"`
			WaitingForDebugger bool       `json:"waitingForDebugger"`
		}
		if json.Unmarshal(raw, &ev) != nil || sessionID == "" {
			return
		}
		if !capturedTypes[ev.TargetInfo.Type] || ev.TargetInfo.Type == "page" {
			// Not watched, but it starts paused: let it run.
			if ev.WaitingForDebugger {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = s.cdp.call(ctx, ev.SessionID, "Runtime.runIfWaitingForDebugger", nil, nil)
				}()
			}
			return
		}
		ready := make(chan struct{})
		close(ready)
		s.mu.Lock()
		s.attached[ev.TargetInfo.TargetID] = ready
		s.mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = s.watch(ctx, ev.TargetInfo.TargetID, ev.SessionID, ev.TargetInfo.Type, ev.WaitingForDebugger)
		}()
	case "Target.targetDestroyed":
		var ev struct {
			TargetID string `json:"targetId"`
		}
		if json.Unmarshal(raw, &ev) == nil {
			s.mu.Lock()
			if sess, ok := s.pages[ev.TargetID]; ok {
				delete(s.local, sess)
				delete(s.extracting, sess)
				delete(s.lastJS, sess)
			}
			delete(s.urls, ev.TargetID)
			delete(s.pages, ev.TargetID)
			delete(s.attached, ev.TargetID)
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
		r := s.request(sessionID + "/" + ev.RequestID)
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
			mergeHeaders(s.request(sessionID+"/"+ev.RequestID), ev.Headers)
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
		if r := s.reqs[sessionID+"/"+requestID]; r != nil {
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
	closed := func() {
		obs := s.snapshot()
		values, missing := resolve(s.params.Fields, &obs)
		if len(missing) == 0 {
			s.finish(values, nil)
		} else {
			s.finish(nil, ErrClosed)
		}
	}
	for {
		select {
		case <-ctx.Done():
			s.finish(nil, ctx.Err())
			return
		case <-s.exited:
			closed()
			return
		case <-tick.C:
		}
		if !s.poll(ctx) {
			// On macOS the browser keeps running after its last window
			// closes, so no open page means the user closed the window.
			closed()
			return
		}
		obs := s.snapshot()
		values, missing := resolve(s.params.Fields, &obs)
		if len(missing) == 0 && urlMatches(s.params.WaitForURLPattern, obs.URLs) {
			s.finish(values, nil)
			return
		}
	}
}

// poll reads cookies, and localStorage from every open page, and starts the
// connector's ExtractJS in each page that is not already running it: the
// sign-in can end in a different tab from the one it started in. It reports
// false once the browser has had no open page for two polls in a row.
func (s *Session) poll(ctx context.Context) bool {
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var targets struct {
		TargetInfos []targetInfo `json:"targetInfos"`
	}
	if s.cdp.call(callCtx, "", "Target.getTargets", nil, &targets) == nil {
		open := 0
		for _, t := range targets.TargetInfos {
			if t.Type == "page" {
				open++
			}
		}
		s.mu.Lock()
		if open == 0 {
			s.noPages++
		} else {
			s.noPages = 0
		}
		gone := s.noPages >= 2
		s.mu.Unlock()
		if gone {
			return false
		}
	}
	var cookies struct {
		Cookies []cookie `json:"cookies"`
	}
	if s.cdp.call(callCtx, "", "Storage.getCookies", nil, &cookies) == nil {
		s.mu.Lock()
		s.obs.Cookies = cookies.Cookies
		s.mu.Unlock()
	}
	s.mu.Lock()
	var pages, runJS []string
	for _, sess := range s.pages {
		pages = append(pages, sess)
		if s.params.ExtractJS != "" && !s.extracting[sess] && time.Since(s.lastJS[sess]) > 2*time.Second {
			s.extracting[sess], s.lastJS[sess] = true, time.Now()
			runJS = append(runJS, sess)
		}
	}
	s.mu.Unlock()
	for _, sess := range runJS {
		go s.extract(ctx, sess)
	}
	for _, sess := range pages {
		var local struct {
			Result struct {
				Value map[string]any `json:"value"`
			} `json:"result"`
		}
		if s.cdp.call(callCtx, sess, "Runtime.evaluate", map[string]any{
			"expression":    `(()=>{try{return Object.fromEntries(Object.entries(localStorage))}catch(e){return {}}})()`,
			"returnByValue": true,
		}, &local) != nil {
			continue
		}
		m := map[string]string{}
		for k, v := range local.Result.Value {
			m[k] = scalar(v)
		}
		s.mu.Lock()
		if _, open := s.extracting[sess]; open || s.params.ExtractJS == "" {
			s.local[sess] = m
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	s.obs.Local = map[string]string{}
	for _, m := range s.local {
		for k, v := range m {
			s.obs.Local[k] = v
		}
	}
	s.mu.Unlock()
	return true
}

// extract runs the connector's ExtractJS; it resolves once the page has the
// values, so it may run for a long time. A navigation aborts it; poll reruns it.
func (s *Session) extract(ctx context.Context, sessionID string) {
	defer func() {
		s.mu.Lock()
		if _, open := s.extracting[sessionID]; open {
			s.extracting[sessionID] = false
		}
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
	s.cancel()
	_ = os.RemoveAll(s.dir)
	live.Lock()
	delete(live.m, s)
	live.Unlock()
	close(s.cleaned)
}
