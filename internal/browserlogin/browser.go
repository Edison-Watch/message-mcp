// Package browserlogin completes bridgev2 "cookies" login steps in a real
// browser window. bridgev2 designs that step for a client-side webview: open
// a URL, let the user sign in normally, then read the listed cookies, local
// storage keys, request headers or bodies, and run the connector's extraction
// JavaScript. We do the same by launching the user's installed Chromium-based
// browser with a throwaway profile and reading those values over the Chrome
// DevTools Protocol, so the user never copies a token or cookie by hand.
package browserlogin

import (
	"bytes"
	"context"
	"html"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// EnvBrowser overrides browser discovery with a path to a Chromium-based browser.
// Set it to "off" to disable browser sign-in.
const EnvBrowser = "MESSAGE_MCP_BROWSER"

// Browsers and their helpers may outlive the server. Keep MCP credentials
// and configuration out of both normal tabs and isolated sign-in windows.
func browserEnv() []string {
	env := os.Environ()
	filtered := env[:0]
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "MESSAGE_MCP_") {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

// formRedirect keeps the one-time form URL out of process listings. Only
// the current user can read the short-lived HTML file. Reuse the profile
// prefix so SweepStale can clean up after a crash.
func formRedirect(ctx context.Context, target string) (string, error) {
	dir, err := os.MkdirTemp("", profilePrefix)
	if err != nil {
		return "", err
	}
	path, err := filepath.Abs(filepath.Join(dir, "login.html"))
	if err == nil {
		page := `<!doctype html><meta name="referrer" content="no-referrer"><meta http-equiv="refresh" content="0;url=` + html.EscapeString(target) + `">`
		err = os.WriteFile(path, []byte(page), 0600)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	go func() {
		select {
		case <-ctx.Done():
		case <-time.After(time.Minute):
		}
		_ = os.RemoveAll(dir)
	}()
	path = filepath.ToSlash(path)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String(), nil
}

// OpenTab hands a local form or a registry-defined inbox URL to a normal
// browser profile. Only the short-lived OS launcher is bound to the login.
func OpenTab(ctx context.Context, browser, target string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasPrefix(target, "http://127.0.0.1:") {
		link, err := formRedirect(ctx, target)
		if err != nil {
			return err
		}
		target = link
	}
	if runtime.GOOS == "darwin" {
		if app, _, ok := strings.Cut(browser, ".app/Contents/MacOS/"); ok {
			launchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(launchCtx, "/usr/bin/open", "-a", app+".app", target)
			cmd.Env = browserEnv()
			return cmd.Run()
		}
	}
	cmd := exec.Command(browser, target)
	cmd.Env = browserEnv()
	detachBrowser(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	// The caller runs this asynchronously. Report even slow launcher failures
	// until the form expires, without killing a long-running browser.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Find returns the browser to use for sign-in windows, or "" if there is none.
// MESSAGE_MCP_BROWSER, when set, decides alone ("off" disables browser sign-in;
// a path is trusted even without a detected display, for setups we cannot
// detect). Otherwise it is the first installed browser, provided there is a
// display to show a window on.
func Find() string {
	if v := os.Getenv(EnvBrowser); v != "" {
		p, _ := fromEnv(v)
		return p
	}
	if !hasDisplay() {
		return ""
	}
	return FindInstalled()
}

// Warning explains why MESSAGE_MCP_BROWSER could not be used, or returns "".
func Warning() string {
	v := os.Getenv(EnvBrowser)
	if v == "" {
		return ""
	}
	_, warn := fromEnv(v)
	return warn
}

func fromEnv(v string) (path, warning string) {
	switch v {
	case "off", "none", "0":
		return "", ""
	}
	if p, err := exec.LookPath(v); err == nil {
		if isSnap(p) {
			return "", EnvBrowser + "=" + v + " is a Snap package, so browser sign-in is off: Snap gives it a private /tmp, " +
				"so message-mcp could not delete its sign-in profiles. Use a .deb or other non-Snap browser."
		}
		return p, ""
	}
	return "", EnvBrowser + "=" + v + " is not an executable, so browser sign-in is off. " +
		"Give the browser binary itself, e.g. \"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome\", not the .app folder."
}

// FindInstalled returns the first installed Chromium-based browser, ignoring
// MESSAGE_MCP_BROWSER and whether a display exists.
// Snap-packaged browsers (Ubuntu's default Chromium) are skipped: Snap gives
// them a private /tmp, so their profile is not where message-mcp can find or
// delete it.
func FindInstalled() string {
	for _, c := range candidates() {
		if filepath.IsAbs(c) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() && !isSnap(c) {
				return c
			}
			continue
		}
		if p, err := exec.LookPath(c); err == nil && !isSnap(p) {
			return p
		}
	}
	return ""
}

// isSnap reports whether path is a Snap package's binary, or a launcher script
// for one, such as Ubuntu's /usr/bin/chromium-browser.
func isSnap(path string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if real, err := filepath.EvalSymlinks(path); err == nil && (strings.HasPrefix(real, "/snap/") || real == "/usr/bin/snap") {
		return true
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 4096)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	return bytes.HasPrefix(head, []byte("#!")) && (bytes.Contains(head, []byte("/snap/")) || bytes.Contains(head, []byte("snap run")))
}

func candidates() []string {
	switch runtime.GOOS {
	case "darwin":
		var out []string
		for _, app := range []string{
			"Google Chrome.app/Contents/MacOS/Google Chrome",
			"Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"Brave Browser.app/Contents/MacOS/Brave Browser",
			"Chromium.app/Contents/MacOS/Chromium",
			"Arc.app/Contents/MacOS/Arc",
			"Vivaldi.app/Contents/MacOS/Vivaldi",
		} {
			out = append(out, "/Applications/"+app)
			if home, err := os.UserHomeDir(); err == nil {
				out = append(out, filepath.Join(home, "Applications", app))
			}
		}
		return out
	case "windows":
		var out []string
		for _, env := range []string{"PROGRAMFILES", "PROGRAMFILES(X86)", "LOCALAPPDATA"} {
			base := os.Getenv(env)
			if base == "" {
				continue
			}
			out = append(out,
				filepath.Join(base, `Google\Chrome\Application\chrome.exe`),
				filepath.Join(base, `Microsoft\Edge\Application\msedge.exe`),
				filepath.Join(base, `BraveSoftware\Brave-Browser\Application\brave.exe`),
				filepath.Join(base, `Chromium\Application\chrome.exe`),
				filepath.Join(base, `Vivaldi\Application\vivaldi.exe`),
			)
		}
		return out
	default:
		return []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser",
			"microsoft-edge", "microsoft-edge-stable", "brave-browser", "brave", "vivaldi"}
	}
}

// hasDisplay is false on Linux/BSD machines without X11 or Wayland (servers,
// containers, SSH sessions), where a sign-in window cannot be shown.
func hasDisplay() bool {
	switch runtime.GOOS {
	case "darwin", "windows":
		return true
	}
	return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
}
