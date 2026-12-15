// Package browserlogin completes bridgev2 "cookies" login steps in a real
// browser window. bridgev2 designs that step for a client-side webview: open
// a URL, let the user sign in normally, then read the listed cookies, local
// storage keys, request headers or bodies, and run the connector's extraction
// JavaScript. We do the same by launching the user's installed Chromium-based
// browser with a throwaway profile and reading those values over the Chrome
// DevTools Protocol, so the user never copies a token or cookie by hand.
package browserlogin

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// EnvBrowser overrides browser discovery with a path to a Chromium-based browser.
// Set it to "off" to disable browser sign-in.
const EnvBrowser = "MESSAGE_MCP_BROWSER"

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
		return p, ""
	}
	return "", EnvBrowser + "=" + v + " is not an executable, so browser sign-in is off. " +
		"Give the browser binary itself, e.g. \"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome\", not the .app folder."
}

// FindInstalled returns the first installed Chromium-based browser, ignoring
// MESSAGE_MCP_BROWSER and whether a display exists.
func FindInstalled() string {
	for _, c := range candidates() {
		if filepath.IsAbs(c) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c
			}
			continue
		}
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return ""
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
