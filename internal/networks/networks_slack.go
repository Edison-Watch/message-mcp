//go:build slack

// Slack is not in the default build for now: its browser sign-in has not
// passed a live test (see docs/BUILDING.md). Build with -tags slack to try it.
package networks

import (
	slack "go.mau.fi/mautrix-slack/pkg/connector"
	"maunium.net/go/mautrix/bridgev2"

	"github.com/Edison-Watch/message-mcp/internal/loginprefs"
)

func init() {
	register("slack", func() bridgev2.NetworkConnector { return &slack.SlackConnector{} }, func(d *Def) {
		d.Note = "a browser window opens on slack.com; the user signs in to their workspace as usual"
		d.Prefs = loginprefs.Prefs{BrowserFlow: "token", PasswordFlow: "email",
			PasswordNote: "login with the Slack email address, then the 6-character code Slack emails, then pick the workspace",
			HiddenFlows:  []string{"app"}, PatchCookies: patchSlackCookies}
	})
}

// patchSlackCookies swaps in slackExtractJS for the token step only. Other
// cookie steps, such as the email flow's CAPTCHA, keep their own script.
func patchSlackCookies(p *bridgev2.LoginCookiesParams) {
	if p.ExtractJS == slack.ExtractSlackTokenJS {
		p.ExtractJS = slackExtractJS
	}
}

// slackExtractJS replaces mautrix-slack's ExtractSlackTokenJS, which returns
// the first workspace's token in localConfig_v2. Someone in several
// workspaces under one Google account gets all of them signed in, so the
// first may not be the one they opened. This picks the workspace in the
// app.slack.com/client/<team> URL, then Slack's last active one, then the
// only one, and only after 20 seconds (by the clock, since a background tab
// throttles timers) without a match falls back to the
// first, as the upstream script does. Like it, it clicks "use Slack in your
// browser" on the "open the desktop app" page.
const slackExtractJS = `
new Promise(resolve => {
	let clicked = false
	const start = Date.now()
	const timer = setInterval(() => {
		if (/(^|\.)slack\.com$/.test(location.hostname) && !clicked) {
			const link = document.querySelector('[data-qa="ssb_redirect_open_in_browser"]') ||
				document.querySelector(".p-ssb_redirect__body .c-link")
			if (link) {
				clicked = true
				location.href = link.getAttribute("href")
				return
			}
		}
		let cfg
		try { cfg = JSON.parse(localStorage.localConfig_v2 || "null") } catch (e) { return }
		const teams = cfg && cfg.teams
		if (!teams) return
		const ok = t => t && typeof t.token === "string" && t.token.startsWith("xoxc-")
		const m = location.pathname.match(/^\/client\/([A-Z0-9]+)/)
		let team = (m && teams[m[1]]) || (cfg.lastActiveTeamId && teams[cfg.lastActiveTeamId])
		if (!ok(team)) {
			const all = Object.values(teams).filter(ok)
			if (all.length === 1 || (all.length > 0 && Date.now() - start >= 20000)) team = all[0]
		}
		if (!ok(team)) return
		clearInterval(timer)
		resolve({ auth_token: team.token })
	}, 1000)
})
`
