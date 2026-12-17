package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/rs/zerolog"

	"github.com/Edison-Watch/message-mcp/internal/browserlogin"
)

// A cloud browser finishes a provider step that only an app's webview can
// finish. Meta's "Verify with Google" ends in a redirect to fb://..., which a
// normal browser cannot open; the user's own browser even uses up Google's
// code on the way. So the server runs Chrome, streams it to the sign-in page,
// and forwards the user's clicks and keys. When Google sends the browser back
// to Facebook, the server stops that request and finishes the step itself.

const (
	browserWidth  = 412
	browserHeight = 760
	// browserLifetime bounds one cloud browser.
	browserLifetime = 10 * time.Minute
	// framePollWait is how long a frame request waits for a new frame.
	framePollWait = 25 * time.Second
)

//go:embed viewer.js
var viewerJS []byte

// chromePath finds the Chrome to run, or "" if there is none. MESSAGE_MCP_CHROME
// names a binary, or "off" to turn the cloud browser off.
var chromePath = sync.OnceValue(func() string {
	switch env := os.Getenv("MESSAGE_MCP_CHROME"); env {
	case "off":
		return ""
	case "":
	default:
		if p, err := exec.LookPath(env); err == nil {
			return p
		}
		return ""
	}
	// Same discovery as the sign-in windows (Chrome, Edge, Brave, Chromium).
	return browserlogin.FindInstalled()
})

// cloudBrowserAvailable reports whether this server can run a cloud browser.
// A variable so tests can turn it off.
var cloudBrowserAvailable = func() bool { return chromePath() != "" && chromeUserOK() }

type browserOptions struct {
	start string
	// proxy is the user's proxy URL (ProxyRoute.URL); "" reads
	// MESSAGE_MCP_PROXY as it is.
	proxy string
	// allow says which pages the browser may open, and allowResource what
	// else they may load (scripts, images, XHR...; nil: the same as allow).
	// Every request is checked before it leaves, and everything else is
	// blocked, so the browser cannot be steered to the server's own network.
	allow         func(*url.URL) bool
	allowResource func(*url.URL) bool
	// catch says which page address is itself the result (the provider's
	// error return). That request is stopped and onResult gets the address.
	catch func(*url.URL) bool
	// The result is usually an app link (fb://...) that the page sends the
	// browser to, which Chrome cannot open. It is caught as the page asks to
	// navigate there, and looked for in the responses of the pages watch
	// picks (Location header and body) and in the console.
	watch    func(*url.URL) bool
	link     *regexp.Regexp
	onResult func(string)
}

type cloudBrowser struct {
	ctx    context.Context
	cancel context.CancelFunc
	proxy  *browserProxy // nil without MESSAGE_MCP_PROXY

	mu      sync.Mutex
	frame   []byte // the latest screen, JPEG
	seq     int
	address string  // scheme://host of the page shown, for the viewer's address bar
	w, h    float64 // the viewport in CSS pixels, from the frame metadata
	changed chan struct{}
	inputMu sync.Mutex // one input at a time, in the order received
}

func startCloudBrowser(parent context.Context, opts browserOptions) (*cloudBrowser, error) {
	proxy, err := browserProxyFor(opts.proxy)
	if err != nil {
		// Never go around a proxy the operator set.
		return nil, err
	}
	lifeCtx, lifeCancel := context.WithTimeout(parent, browserLifetime)
	ctx, stop, err := launchChrome(lifeCtx, proxy)
	if err != nil {
		lifeCancel()
		return nil, err
	}
	cancel := func() { stop(); lifeCancel() }
	b := &cloudBrowser{ctx: ctx, cancel: cancel, changed: make(chan struct{}), proxy: proxy}

	// Subscribe before the first page loads, so no request or frame is missed.
	paused := chromedp.Events(ctx, fetch.RequestPaused)
	frames := chromedp.Events(ctx, page.ScreencastFrame)
	navigations := chromedp.Events(ctx, page.FrameRequestedNavigation)
	loaded := chromedp.Events(ctx, page.FrameNavigated)
	auths := chromedp.Events(ctx, fetch.AuthRequired)
	console := chromedp.Console(ctx)
	if err := b.setup(); err != nil {
		cancel()
		return nil, err
	}
	allowed := func(kind network.ResourceType, u *url.URL) bool {
		if kind == network.ResourceTypeDocument || opts.allowResource == nil {
			return opts.allow(u)
		}
		return opts.allowResource(u)
	}
	var once sync.Once
	report := func(result string) {
		if opts.onResult != nil {
			once.Do(func() { go opts.onResult(result) })
		}
	}
	catch := func(u *url.URL) bool { return opts.catch != nil && opts.catch(u) }
	watch := func(u *url.URL) bool { return opts.watch != nil && opts.watch(u) }
	// find reports the app link in text, if it is there and complete.
	find := func(text string) bool {
		if opts.link == nil {
			return false
		}
		for _, m := range opts.link.FindAllString(text, -1) {
			link := strings.TrimRight(jsEscapes.Replace(m), `\.,;)`)
			if u, err := url.Parse(link); err == nil && u.Query().Get("context_data") != "" {
				report(link)
				return true
			}
		}
		return false
	}
	go func() {
		for ev, err := range paused {
			if err != nil {
				return
			}
			u, perr := url.Parse(ev.Request.URL + ev.Request.URLFragment)
			if ev.ResponseStatusCode != 0 || ev.ResponseErrorReason != "" {
				b.inspectResponse(ev, u, perr == nil && watch(u), find)
				continue
			}
			switch {
			case perr == nil && ev.ResourceType == network.ResourceTypeDocument && catch(u):
				_, _ = chromedp.Call(ctx, fetch.FailRequest, fetch.FailRequestParams{RequestID: ev.RequestID, ErrorReason: network.ErrorReasonAborted})
				report(u.String())
			case perr == nil && allowed(ev.ResourceType, u):
				_, _ = chromedp.Call(ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: ev.RequestID})
			default:
				_, _ = chromedp.Call(ctx, fetch.FailRequest, fetch.FailRequestParams{RequestID: ev.RequestID, ErrorReason: network.ErrorReasonBlockedByClient})
			}
		}
	}()
	go func() {
		// Every navigation the page asks for, also to a scheme Chrome cannot open.
		for ev, err := range navigations {
			if err != nil {
				return
			}
			find(ev.URL)
		}
	}()
	go func() {
		// The proxy asks for its password, once per request: asked again, the
		// password was wrong, and answering again would loop. A site's own
		// password prompt is refused.
		answered := map[fetch.RequestID]bool{}
		for ev, err := range auths {
			if err != nil {
				return
			}
			answer := &fetch.AuthChallengeResponse{Response: fetch.AuthChallengeResponseResponseCancelAuth}
			if ev.AuthChallenge != nil && ev.AuthChallenge.Source == fetch.AuthChallengeSourceProxy && proxy != nil && proxy.user != "" && !answered[ev.RequestID] {
				answered[ev.RequestID] = true
				answer = &fetch.AuthChallengeResponse{Response: fetch.AuthChallengeResponseResponseProvideCredentials, Username: proxy.user, Password: proxy.pass}
			}
			_, _ = chromedp.Call(ctx, fetch.ContinueWithAuth, fetch.ContinueWithAuthParams{RequestID: ev.RequestID, AuthChallengeResponse: answer})
		}
	}()
	go func() {
		// The top page's site, shown above the screen like an address bar.
		for ev, err := range loaded {
			if err != nil {
				return
			}
			if ev.Frame == nil || ev.Frame.ParentID != "" {
				continue
			}
			if u, err := url.Parse(ev.Frame.URL); err == nil && u.Host != "" {
				b.mu.Lock()
				b.address = u.Scheme + "://" + u.Host
				b.mu.Unlock()
			}
		}
	}()
	go func() {
		for msg, err := range console {
			if err != nil {
				return
			}
			find(msg.Text)
		}
	}()
	go func() {
		for ev, err := range frames {
			if err != nil {
				break
			}
			b.mu.Lock()
			if b.changed == nil {
				// Stopped: a frame that arrives after shutdown is dropped.
				b.mu.Unlock()
				break
			}
			b.frame, b.seq = ev.Data, b.seq+1
			if ev.Metadata != nil && ev.Metadata.DeviceWidth > 0 {
				b.w, b.h = ev.Metadata.DeviceWidth, ev.Metadata.DeviceHeight
			}
			close(b.changed)
			b.changed = make(chan struct{})
			b.mu.Unlock()
			_, _ = chromedp.Call(ctx, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: ev.SessionID})
		}
	}()
	go func() {
		<-ctx.Done()
		b.mu.Lock()
		close(b.changed)
		b.changed = nil
		b.mu.Unlock()
		cancel()
	}()
	if _, err := chromedp.Call(ctx, page.Navigate, page.NavigateParams{URL: opts.start}); err != nil {
		cancel()
		return nil, err
	}
	return b, nil
}

// launchChrome starts a headless Chrome with one tab, and returns the tab's
// context and the func that stops the browser.
//
// A server that runs as root (the Docker image does, to write its volume)
// does not run Chrome as root: Chrome runs as an unprivileged user, with only
// the environment it needs and with its sandbox when the host allows one. So
// a page that broke out of Chrome's renderer could not read the server's data
// (its directory is 0700) or its secrets (its environment).
func launchChrome(parent context.Context, proxy *browserProxy) (context.Context, context.CancelFunc, error) {
	path := chromePath()
	if path == "" {
		return nil, nil, errors.New("no Chrome on this server")
	}
	base := []chromedp.ExecAllocatorOption{
		chromedp.ExecPath(path),
		chromedp.NoFirstRun,
		chromedp.NoDefaultBrowserCheck,
		chromedp.Headless,
		chromedp.WindowSize(browserWidth, browserHeight),
		// Not "enable-automation": Google refuses sign-in in a browser that says it is automated.
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
		chromedp.Flag("disable-dev-shm-usage", true),
		chromedp.Flag("disable-extensions", true),
		chromedp.Flag("disable-sync", true),
		chromedp.Flag("password-store", "basic"),
		chromedp.Flag("use-mock-keychain", true),
		chromedp.Flag("lang", "en-US"),
	}
	if proxy != nil {
		// Every request through the proxy; "<-loopback>" stops Chrome's
		// default of going around it for this machine's own addresses.
		base = append(base, chromedp.ProxyServer(proxy.server), chromedp.Flag("proxy-bypass-list", "<-loopback>"))
	}
	run, err := chromeRunAs()
	if err != nil {
		return nil, nil, err
	}
	try := func(extra ...chromedp.ExecAllocatorOption) (context.Context, context.CancelFunc, error) {
		allocCtx, allocCancel := chromedp.NewExecAllocator(parent, append(append(base, run.opts...), extra...)...)
		ctx, tabCancel := chromedp.NewContext(allocCtx)
		cancel := func() { tabCancel(); allocCancel() }
		// Starts the browser and its first tab.
		if err := chromedp.Do(ctx); err != nil {
			cancel()
			return nil, nil, err
		}
		return ctx, cancel, nil
	}
	var ctx context.Context
	var cancel context.CancelFunc
	switch {
	case run.dir == "":
		// Not root: Chrome's defaults, sandbox included.
		ctx, cancel, err = try()
	default:
		if !noChromeSandbox.Load() {
			// chromedp turns the sandbox off for root; Chrome is not root here.
			ctx, cancel, err = try(chromedp.Flag("no-sandbox", false))
			if err != nil && parent.Err() == nil && sandboxFailure(err) {
				// Most container hosts forbid the namespaces Chrome's sandbox
				// needs. Chrome then still runs as the unprivileged user.
				noChromeSandbox.Store(true)
				zerolog.Ctx(parent).Warn().Err(err).Msg("Chrome's sandbox is unavailable on this host; running Chrome as an unprivileged user without it")
			}
		}
		if noChromeSandbox.Load() && ctx == nil {
			ctx, cancel, err = try(chromedp.NoSandbox)
		}
	}
	if err != nil {
		run.cleanup()
		return nil, nil, err
	}
	return ctx, func() { cancel(); run.cleanup() }, nil
}

// ProxyEnv names the proxy for Meta's traffic (networks.Def.Proxied, and this
// browser, which only ever signs in to Meta), e.g. http://user:pass@host:8080.
const ProxyEnv = "MESSAGE_MCP_PROXY"

// browserProxy is how Chrome uses the proxy: the server for --proxy-server,
// and the user and password the proxy asks for, if any.
type browserProxy struct{ server, user, pass string }

// browserProxyFor reads the user's proxy URL, or ProxyEnv when that is "".
func browserProxyFor(raw string) (*browserProxy, error) {
	if raw == noCountryProxy {
		return nil, errNoCountry
	}
	if raw != "" {
		return parseBrowserProxy(raw)
	}
	return proxyFromEnv()
}

// errNoCountry: the browser would go around the proxy the operator set.
var errNoCountry = errors.New("no country is saved for this user; restart account_login_start with the user's country")

// proxyFromEnv reads ProxyEnv. Errors never repeat the URL, which may hold a
// password.
func proxyFromEnv() (*browserProxy, error) {
	raw := os.Getenv(ProxyEnv)
	if raw == "" {
		return nil, nil
	}
	if strings.Contains(raw, countryPlaceholder) {
		// Only a user's ProxyRoute knows which country to fill in.
		return nil, errNoCountry
	}
	return parseBrowserProxy(strings.ReplaceAll(raw, sessionPlaceholder, "shared0000"))
}

// parseBrowserProxy splits a proxy URL into what Chrome takes.
func parseBrowserProxy(raw string) (*browserProxy, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New(ProxyEnv + " is not a proxy URL")
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
	case "socks5", "socks5h", "socks4":
		if u.User != nil {
			return nil, errors.New("Chrome cannot use a SOCKS proxy with a password; set " + ProxyEnv + " to the provider's HTTP proxy address")
		}
		if scheme == "socks5h" {
			scheme = "socks5"
		}
	default:
		return nil, errors.New(ProxyEnv + " must be an http, https or socks5 URL")
	}
	p := &browserProxy{server: scheme + "://" + u.Host}
	if u.User != nil {
		p.user = u.User.Username()
		p.pass, _ = u.User.Password()
	}
	return p, nil
}

// noChromeSandbox is set once Chrome's sandbox failed to start on this host,
// so later browsers do not try it again.
var noChromeSandbox atomic.Bool

// sandboxFailure says whether Chrome failed to start for want of its sandbox
// ("No usable sandbox!", the namespaces it could not create, or a check in
// its Linux sandbox code, sandbox/linux/..., that the host refused), as
// Chrome printed it into the error. Any other failure is not a reason to
// drop it.
func sandboxFailure(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no usable sandbox") || strings.Contains(msg, "sandbox_linux") ||
		strings.Contains(msg, "sandbox/linux/") || strings.Contains(msg, "zygote") || strings.Contains(msg, "namespace")
}

// chromeRun is how Chrome runs: extra allocator options, and the profile
// directory that cleanup removes ("" when Chrome runs as this process's user
// and chromedp manages its profile).
type chromeRun struct {
	opts []chromedp.ExecAllocatorOption
	dir  string
}

func (r chromeRun) cleanup() {
	if r.dir != "" {
		_ = os.RemoveAll(r.dir)
	}
}

func (b *cloudBrowser) setup() error {
	ua, err := chromedp.Run(b.ctx, chromedp.Evaluate[string]("navigator.userAgent"))
	if err != nil {
		return err
	}
	// The headless browser says so in its user agent; sites treat that as a bot.
	ua = strings.Replace(ua, "HeadlessChrome", "Chrome", 1)
	if _, err := chromedp.Call(b.ctx, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{UserAgent: ua, AcceptLanguage: "en-US,en"}); err != nil {
		return err
	}
	if _, err := chromedp.Call(b.ctx, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{Width: browserWidth, Height: browserHeight, DeviceScaleFactor: 1}); err != nil {
		return err
	}
	if _, err := chromedp.Call(b.ctx, fetch.Enable, fetch.EnableParams{HandleAuthRequests: new(b.proxy != nil), Patterns: []*fetch.RequestPattern{
		// Every request, of every kind, waits for the allowlist before it leaves.
		{URLPattern: "*", RequestStage: fetch.RequestStageRequest},
		{URLPattern: "*", ResourceType: network.ResourceTypeDocument, RequestStage: fetch.RequestStageResponse},
		{URLPattern: "*", ResourceType: network.ResourceTypeXHR, RequestStage: fetch.RequestStageResponse},
		{URLPattern: "*", ResourceType: network.ResourceTypeFetch, RequestStage: fetch.RequestStageResponse},
	}}); err != nil {
		return err
	}
	_, err = chromedp.Call(b.ctx, page.StartScreencast, page.StartScreencastParams{
		Format: page.StartScreencastFormatJpeg, Quality: new(int64(70)),
		MaxWidth: browserWidth, MaxHeight: browserHeight, EveryNthFrame: 1,
	})
	return err
}

// inspectResponse looks for the result in a response the browser is about to
// load, then lets it through.
func (b *cloudBrowser) inspectResponse(ev fetch.EventRequestPaused, u *url.URL, watched bool, find func(string) bool) {
	if ev.ResponseErrorReason != "" {
		_, _ = chromedp.Call(b.ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: ev.RequestID})
		return
	}
	if watched {
		textual := false
		for _, h := range ev.ResponseHeaders {
			switch strings.ToLower(h.Name) {
			case "location":
				find(h.Value)
			case "content-type":
				ct := strings.ToLower(h.Value)
				textual = strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "javascript")
			}
		}
		if textual && ev.ResponseStatusCode < 300 {
			if body, err := chromedp.Call(b.ctx, fetch.GetResponseBody, fetch.GetResponseBodyParams{RequestID: ev.RequestID}); err == nil {
				find(string(body.Body))
			}
		}
	}
	_, _ = chromedp.Call(b.ctx, fetch.ContinueResponse, fetch.ContinueResponseParams{RequestID: ev.RequestID})
}

// session returns the address of the page the browser shows and every cookie
// it holds, for a sign-in on the network's own site.
func (b *cloudBrowser) session() (string, []browserlogin.Cookie, error) {
	info, err := chromedp.Call(b.ctx, target.GetTargetInfo, target.GetTargetInfoParams{})
	if err != nil {
		return "", nil, err
	}
	if info.TargetInfo == nil {
		return "", nil, errors.New("no page")
	}
	all, err := chromedp.Call(b.ctx, storage.GetCookies, storage.GetCookiesParams{})
	if err != nil {
		return "", nil, err
	}
	cookies := make([]browserlogin.Cookie, 0, len(all.Cookies))
	for _, c := range all.Cookies {
		cookies = append(cookies, browserlogin.Cookie{Name: c.Name, Value: c.Value, Domain: c.Domain})
	}
	return info.TargetInfo.URL, cookies, nil
}

func (b *cloudBrowser) stop() { b.cancel() }

// pageAddress is the scheme://host of the page the browser shows.
func (b *cloudBrowser) pageAddress() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.address
}

func (b *cloudBrowser) alive() bool { return b.ctx.Err() == nil }

// nextFrame returns the first frame newer than after, waiting up to framePollWait.
// ok is false once the browser is gone.
func (b *cloudBrowser) nextFrame(ctx context.Context, after int) (frame []byte, seq int, ok bool) {
	timer := time.NewTimer(framePollWait)
	defer timer.Stop()
	for {
		b.mu.Lock()
		frame, seq, changed := b.frame, b.seq, b.changed
		b.mu.Unlock()
		if changed == nil {
			return nil, seq, false
		}
		if seq > after && frame != nil {
			return frame, seq, true
		}
		select {
		case <-changed:
		case <-timer.C:
			return nil, seq, true
		case <-ctx.Done():
			return nil, seq, true
		}
	}
}

// browserInput is one event from the viewer. X and Y are fractions of the screen.
type browserInput struct {
	Type string  `json:"t"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	DX   float64 `json:"dx"`
	DY   float64 `json:"dy"`
	Text string  `json:"text"`
	Key  string  `json:"key"`
}

type keyDef struct {
	code string
	vk   int64
	text string
}

// browserKeys are the keys the viewer forwards as key presses; everything
// else arrives as text.
var browserKeys = map[string]keyDef{
	"Enter": {"Enter", 13, "\r"}, "Backspace": {"Backspace", 8, ""}, "Tab": {"Tab", 9, ""},
	"Delete": {"Delete", 46, ""}, "Escape": {"Escape", 27, ""}, "Home": {"Home", 36, ""}, "End": {"End", 35, ""},
	"ArrowLeft": {"ArrowLeft", 37, ""}, "ArrowUp": {"ArrowUp", 38, ""}, "ArrowRight": {"ArrowRight", 39, ""}, "ArrowDown": {"ArrowDown", 40, ""},
}

func (b *cloudBrowser) input(in browserInput) error {
	b.inputMu.Lock()
	defer b.inputMu.Unlock()
	b.mu.Lock()
	w, h := b.w, b.h
	b.mu.Unlock()
	if w == 0 {
		w, h = browserWidth, browserHeight
	}
	x, y := clamp01(in.X)*w, clamp01(in.Y)*h
	mouse := func(typ input.DispatchMouseEventType, button input.MouseButton, clicks int64) error {
		_, err := chromedp.Call(b.ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: typ, X: x, Y: y, Button: button, ClickCount: clicks})
		return err
	}
	switch in.Type {
	case "click":
		if err := mouse(input.DispatchMouseEventTypeMouseMoved, input.MouseButtonNone, 0); err != nil {
			return err
		}
		if err := mouse(input.DispatchMouseEventTypeMousePressed, input.MouseButtonLeft, 1); err != nil {
			return err
		}
		return mouse(input.DispatchMouseEventTypeMouseReleased, input.MouseButtonLeft, 1)
	case "wheel":
		_, err := chromedp.Call(b.ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{
			Type: input.DispatchMouseEventTypeMouseWheel, X: x, Y: y, DeltaX: clampDelta(in.DX), DeltaY: clampDelta(in.DY)})
		return err
	case "text":
		if in.Text == "" || len(in.Text) > 4096 {
			return errors.New("bad text")
		}
		_, err := chromedp.Call(b.ctx, input.InsertText, input.InsertTextParams{Text: in.Text})
		return err
	case "key":
		k, ok := browserKeys[in.Key]
		if !ok {
			return errors.New("unknown key")
		}
		down := input.DispatchKeyEventTypeRawKeyDown
		if k.text != "" {
			down = input.DispatchKeyEventTypeKeyDown
		}
		if _, err := chromedp.Call(b.ctx, input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: down, Key: in.Key, Code: k.code,
			WindowsVirtualKeyCode: k.vk, NativeVirtualKeyCode: k.vk, Text: k.text, UnmodifiedText: k.text}); err != nil {
			return err
		}
		_, err := chromedp.Call(b.ctx, input.DispatchKeyEvent, input.DispatchKeyEventParams{Type: input.DispatchKeyEventTypeKeyUp, Key: in.Key, Code: k.code,
			WindowsVirtualKeyCode: k.vk, NativeVirtualKeyCode: k.vk})
		return err
	}
	return errors.New("unknown input")
}

func clamp01(v float64) float64 { return min(max(v, 0), 1) }

func clampDelta(v float64) float64 { return min(max(v, -2000), 2000) }

// serveBrowser answers the viewer's requests: /viewer.js, /frame and /input
// under the sign-in page's path. b is nil when no browser is running.
func serveBrowser(w http.ResponseWriter, r *http.Request, b *cloudBrowser, origin, sub string) {
	switch {
	case sub == "/viewer.js" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write(viewerJS)
	case sub == "/frame" && r.Method == http.MethodGet:
		if b == nil {
			// Gone: the viewer reloads the page, which shows what happened.
			w.WriteHeader(http.StatusGone)
			return
		}
		after, _ := strconv.Atoi(r.URL.Query().Get("after"))
		frame, seq, ok := b.nextFrame(r.Context(), after)
		switch {
		case !ok:
			w.WriteHeader(http.StatusGone)
		case frame == nil:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("X-Frame", strconv.Itoa(seq))
			w.Header().Set("X-Address", b.pageAddress())
			_, _ = w.Write(frame)
		}
	case sub == "/input" && r.Method == http.MethodPost:
		if r.Header.Get("Origin") != origin {
			http.Error(w, "Invalid origin.", http.StatusForbidden)
			return
		}
		if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
			http.Error(w, "Expected JSON.", http.StatusUnsupportedMediaType)
			return
		}
		if b == nil || !b.alive() {
			w.WriteHeader(http.StatusGone)
			return
		}
		var in browserInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
			http.Error(w, "Invalid input.", http.StatusBadRequest)
			return
		}
		if err := b.input(in); err != nil {
			http.Error(w, "Input not delivered.", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

// googleCountryHost matches Google's country domains (google.de, google.co.uk),
// where sign-in sets cookies too.
var googleCountryHost = regexp.MustCompile(`(^|\.)google\.(com?\.)?[a-z]{2,3}$`)

// googleSignInPage says whether a page belongs to Google sign-in (or to
// Facebook, where it returns).
func googleSignInPage(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range []string{"google.com", "youtube.com", "gstatic.com", "googleusercontent.com", "googleapis.com", "facebook.com"} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return googleCountryHost.MatchString(host)
}

// providerResource says what a sign-in page may load besides other sign-in
// pages: Facebook's pages take their scripts and images from its CDNs.
func providerResource(u *url.URL) bool {
	if googleSignInPage(u) {
		return true
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range []string{"fbcdn.net", "facebook.net"} {
		if u.Scheme == "https" && (host == d || strings.HasSuffix(host, "."+d)) {
			return true
		}
	}
	return false
}

func isFacebookPage(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && (host == "facebook.com" || strings.HasSuffix(host, ".facebook.com"))
}

// metaOAuthError says whether Google is sending the browser back to Facebook
// with an error (e.g. the user pressed Cancel). The network handles that
// address itself. A return with a code goes on to Facebook, which answers
// with the app link.
func metaOAuthError(u *url.URL) bool {
	if !isFacebookPage(u) || strings.TrimSuffix(u.Path, "/") != "/oauth2/redirect" {
		return false
	}
	frag, _ := url.ParseQuery(u.Fragment)
	return u.Query().Get("error") != "" || frag.Get("error") != ""
}
