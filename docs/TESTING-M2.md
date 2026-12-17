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
| Instagram | `android`, `instagram`, `instagram-password` | username + password (or cookies) | first step ✅ |
| Messenger | `messenger-lite`, `facebook`, `messenger`, `messenger-lite-android` | Facebook email and password on the sign-in page, then captcha/2FA if asked; "Verify with Google" in a browser on the server shown in the page (the cookie flows take `xs`, `c_user`, `datr`) | full sign-in on a real account ✅ (password, captcha, Verify with Google) |
| LinkedIn | `password` | one-use form in your usual browser, then any verification LinkedIn requests | ✅ linked with mobile approval on macOS, listed chats and read a message, reconnected and read again after restart. Sending and reactions untested. |
| Slack (slack build) | browser: `token`; else `email` | sign in on slack.com in the window that opens; else email, then the code Slack emails | not in the default build: live browser sign-in captured the session but Slack rejected it ([BUILDING.md](BUILDING.md#slack)) |
| X DMs | `cookies` (browser window, else pasted) | sign in on x.com in the window that opens; else paste `ct0`, `auth_token` (the `password` flow needs a browser after the password) | first step ✅ |
| LINE | `dev.highest.matrix.line.qr_login`, `dev.highest.matrix.line.email_login` | QR scan in LINE on the phone, or email and password then a PIN entered on the phone. Logs out LINE for Chrome | starts ✅; QR and email flows blocked by sandbox network |

**Connect LinkedIn to the local server.** Stop other clients using the same data directory, then run the command below.

```bash
scripts/login-smoke.py ./message-mcp linkedin --persist --check-read
```

The first run opens a one-use form in your regular browser. The form is served by message-mcp on 127.0.0.1. It signs in to LinkedIn separately from the website. Complete any verification there. Only an explicit `cookies` flow launches an isolated profile for LinkedIn. The script disables sending, waits for `accounts_list` to report `CONNECTED`, and checks that `messages_read` returns a message without printing the sender or body. An empty inbox can pass the connection check and time out on the read check. Run the same command again to test reconnecting with the saved login. If you have multiple accounts on a network, pass `--login-id` with the ID from `accounts_list`. The script uses `chats_list` with the network, login ID and `exclusive_only=true` to check the five most recently active chats with account-specific history. This excludes shared rooms before applying the limit because another account might have synced their messages. A pass verifies a stored read, not fresh history sync. Add `--relink` to start over or to explicitly select a different flow when you already have a saved login. The binary uses its normal local data directory, so the MCP client must use the same directory and encryption key. A hosted server uses separate storage.

**Temporary tests.** Omit `--persist` to use a throwaway data directory. The `existing` flow requires a supported local browser and display. On a headless machine, use the default password flow and open the form link manually. To open the regular LinkedIn inbox, use `scripts/login-smoke.py ./message-mcp linkedin existing`. The tab stays open after Ctrl-C. This flow requires the local form for manual linking because the server does not inherit the regular browser's session. Keep credentials out of chat.

**Separate sign-in window (local mode).** When message-mcp finds Chrome, Edge, Brave, Chromium, Arc or Vivaldi and a display, choosing LinkedIn’s `cookies` flow or linking X (and Slack in the slack build) opens a window on the network's own sign-in page with a fresh, throwaway profile. The user signs in as usual (password, Google or Apple, 2FA). Once signed in, message-mcp reads the session over the DevTools protocol, submits it, closes the window and deletes the profile; nobody copies cookies or headers. If the window fails or is closed, the manual form below is the fallback. Set `MESSAGE_MCP_BROWSER` to a browser binary to choose one, or to `off` to disable this. Without a browser, and in remote mode, LinkedIn defaults to the `password` flow. Other networks are unchanged.

For cookie, PIN, password, or token steps, `account_login_status` returns a sign-in link (loopback locally, `<PUBLIC_URL>/login/...` when hosted). The user completes every remaining step of that login on the same page (password, 2FA method, code, captcha) while the agent polls `account_login_status`. The link lasts fifteen minutes; each submission gets a two-minute verification window. Start a new login to get a fresh link. X sign-in steps that require a scripted webview direct you to the cookies flow.

For each network, check:

1. `account_login_start` → finish the steps → `accounts_list` shows it `CONNECTED`.
2. Someone messages you → `chats_list` shows the chat with the right `network` → `messages_read` shows it.
3. `messages_reply` and `messages_react` arrive on the other side.
4. `media_send` an image; send yourself an image and `media_download` it.
5. Restart the client: the account reconnects without logging in again.

Report anything odd with the tail of `message-mcp.log` from the data directory.
