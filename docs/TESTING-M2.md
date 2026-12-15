# M2 testing checklist (run on your own machine)

The sandbox this was built in can't reach most networks, so M2 was verified up to the first login
step of every network. Each network still needs a live test: link, read, send, react.

Build (see BUILDING.md), add it to Claude Desktop, then ask Claude to run `networks_list` and
`account_login_start` for each network. Use test accounts where you can.

| Network | Login flow (default first) | What you'll be asked for | Verified here |
|---|---|---|---|
| WhatsApp | `qr`, `phone` | QR scan, or a pairing code typed on the phone | ✅ full round trip |
| Telegram | `phone`, `qr`, `bot`, `manual` | phone number, then the code from Telegram, then 2FA password. Needs API ID/hash | first step ✅ |
| Signal (signal build) | QR | scan in Signal > Settings > Linked devices | starts ✅; QR blocked by sandbox network |
| Google Messages | `google` | Google cookies (`SAPISID`, `OSID`, ...) from messages.google.com | first step ✅ |
| Instagram | browser: `instagram`; else `instagram-password` | sign in on instagram.com in the window that opens; else username + password | first step ✅ |
| Messenger | browser: `facebook`; else `messenger-lite` | sign in on facebook.com in the window that opens; else email/phone + password | first step ✅ |
| LinkedIn | browser: `cookies`; else `password` | sign in on linkedin.com in the window that opens; else email + password | first step ✅ |
| Slack (slack build) | browser: `token`; else `email` | sign in on slack.com in the window that opens; else email, then the code Slack emails | not in the default build: live browser sign-in captured the session but Slack rejected it (see BUILDING.md) |
| X DMs | browser: `cookies`; else `password` | sign in on x.com in the window that opens; else username + password | first step ✅ |

**Browser sign-in (local mode).** When message-mcp finds Chrome, Edge, Brave, Chromium, Arc or Vivaldi, the default flow for Messenger, Instagram, LinkedIn and X (and Slack in the slack build) opens a window on the network's own sign-in page with a fresh, throwaway profile. The user signs in as usual. Verified against a fake sign-in site in Chromium; password, email-code, Google/SSO, 2FA and CAPTCHA sign-in on the real sites still need desktop testing (use this checklist). message-mcp reads the session over the DevTools protocol, submits it, and closes the window; the profile is deleted. Nobody copies tokens or cookies. Set `MESSAGE_MCP_BROWSER` to a browser binary to choose one (logged as a warning if it is not executable), or to `off` to disable this. Flows that need a developer bot token (Slack `app`) are no longer advertised to agents.

For password, PIN or verification-code steps, open the returned loopback link on the machine running message-mcp. Enter the requested values in that form, then poll `account_login_status`. The link expires after ten minutes. An accepted submission gets a fresh two-minute verification window. Start a new login to get a fresh link. If the sign-in window fails or is closed, the same one-use form is the fallback.

For each network, check:

1. `account_login_start` → finish the steps → `accounts_list` shows it `CONNECTED`.
2. Someone messages you → `chats_list` shows the chat with the right `network` → `messages_read` shows it.
3. `messages_reply` and `messages_react` arrive on the other side.
4. `media_send` an image; send yourself an image and `media_download` it.
5. Restart the client: the account reconnects without logging in again.

Report anything odd with the tail of `message-mcp.log` from the data directory.
