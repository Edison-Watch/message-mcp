# message-mcp v1 spec: on-device stdio MCP

Status: draft from the product interview, 2026-11-28. Remote MCP is a later phase.

![Architecture](architecture.png)

## 1. What we're building

One small binary that runs on the user's own computer and gives any MCP client safe,
policy-checked access to the user's messaging accounts over **stdio**. The MCP client
launches it on demand; nothing runs in the background and nothing is hosted.

| Decision | Choice |
|---|---|
| Architecture | Single Go binary. Each network's mautrix **bridgev2 `NetworkConnector`** is compiled in. In place of Matrix, our own **MCP connector** implements bridgev2's `MatrixConnector` interface. No homeserver, no Matrix. |
| Transport | MCP over stdio |
| Platforms | macOS, Linux, Windows |
| Install | `npx message-mcp` and Homebrew (tap this repo by URL; formula updated by GoReleaser) |
| Audience | Open-source on-device core; the hosted remote MCP is the paid product (see the licensing section) |
| Accounts | One account per network per install |
| History | Rolling 30-day window in a local SQLite DB, encrypted with a key held in the OS keychain |

Measured footprint of a WhatsApp-only build: **16 MB** binary (6 MB gzipped), **~23 MB** RAM
at idle. Each extra network adds a few MB; Signal adds more (native libsignal).

## 2. Networks

| Release | Networks | Source |
|---|---|---|
| **v1** | WhatsApp, Telegram, LinkedIn, Signal, Instagram, Messenger, Slack, X DMs, Google Messages (bonus) | Existing mautrix bridgev2 connectors (`whatsapp`, `telegram`, `linkedin`, `signal`, `meta`, `slack`, `twitter`, `gmessages`) |
| **v1** | LINE | Beeper's bridgev2 connector [`beeper/line`](https://github.com/beeper/line) (MIT, Go module `github.com/beeper/line`) |
| **v1.1** | Discord | Port mautrix-discord (old framework) to bridgev2 |
| **v1.1** | iMessage (macOS only) | Native Mac approach: read the local Messages database, send via AppleScript; or port mautrix-imessage |
| Research | WeChat | No mautrix bridge. Community options hook the WeChat desktop app; high ToS and ban risk |

Telegram needs a Telegram API ID and hash. LINE logs in as a LINE for Chrome client, and LINE allows one such session per account: signing in to LINE for Chrome logs out message-mcp, and the reverse. Signal's native code complicates cross-compiling
for three operating systems; budget CI time for it.

## 3. MCP clients

| Client | v1 (stdio) | Note |
|---|---|---|
| Claude Desktop | ✅ | primary target; config-file install must be one line |
| Gemini CLI / Antigravity | ✅ | standard stdio config |
| ChatGPT | ❌ in v1 | only supports remote MCP; covered by the remote phase |
| Grokbot, Muse | to verify | confirm stdio MCP support before promising |

## 4. Tools

Each network has its own four tools, `<network>_<verb>`, listed only while it has a linked
account. Linking or unlinking sends `notifications/tools/list_changed`. An unlisted tool still
answers, with "not linked". Chat and message IDs are globally unique; a tool rejects an ID from
another network and names the right tool.

| Tool | Arguments |
|---|---|
| `<network>_chats` | none: all chats. `query`, `groups_only`, `login_id`, `exclusive_only` (needs `login_id`) filter and combine. `chat_id` alone: details and members. `limit` |
| `<network>_read` | `chat_id`: history, pages with `before`. `query`: search, in one chat with `chat_id`. `limit`. `media_message_id` alone: its attachment |
| `<network>_send` | `chat_id`, and `text`, a file (`file_path`, or `file_base64` + `file_name`) or both (`text` is the caption). `reply_to`: a message in that chat |
| `<network>_react` | `message_id`, `emoji` |

Shared by all networks, always listed: `networks_list`, `accounts_list`, `login_start(network, flow?)`,
`login_status`, `login_submit(values)`, `logout(network, login_id)`, `policy_status` (current limits and
remaining budget), `audit_log(limit?)`.

**Linking happens in chat.** bridgev2 already models every network's login as steps:
user input, cookies, or display-and-wait. `login_start` returns the first step
(for example, a WhatsApp pairing code to type on the phone, or a Telegram code prompt).
A cookies step is bridgev2's "webview" step. In local mode message-mcp opens the user's Chromium-based browser on the network's own sign-in page with a throwaway profile, the user signs in as usual, and message-mcp reads the listed cookies, local storage, request headers and bodies, and runs the connector's extraction script over the DevTools protocol (`internal/browserlogin`). The user never handles a token. If that window fails or is closed, or no browser is available, a cookies step falls back to the one-use form below. For a password or verification-code step, the user opens a short-lived loopback link and enters values directly in a browser. The agent polls `login_status`. Other user-input steps use `login_submit`.

## 5. Policy gate (on by default, configurable)

Every `<network>_send` and `<network>_react` call passes
the gate before reaching the network. A blocked call returns a clear reason to the agent.

| Rule | Default |
|---|---|
| Reply-first | Can only send in chats with an inbound message in the last 14 days; no cold messages |
| Rate caps | 30 sends/hour, 200/day per account; 10/hour and 50/day for the first 14 days after linking |
| No broadcast | Block the same or near-identical text going to more than 3 chats within 10 minutes |
| Audit log | Append-only local log of every send attempt, allowed or blocked, with the network, kind (text, reply, media, react) and reason |
| Kill switch | `MESSAGE_MCP_SENDING=off` disables all sends instantly |

Behavior on send is auto-send when the policy allows. No per-message confirmation by default.

## 6. Data and security

- All state lives in one per-user data directory (OS standard location), mode 0700.
- Message content and media are encrypted with AES-256-GCM; the key is in the macOS Keychain,
  Windows Credential Manager or Secret Service (Linux), with a 0600 key file fallback where none
  exists (headless Linux, containers).
- The database (which also holds the network session keys) and data directory are owner-only
  (0600/0700). Full-database encryption (SQLCipher) for the session tables is a later item.
- History pruned to 30 days. Media downloads go to a cache directory with the same retention.
- No telemetry by default.

## 7. Licensing: decided, AGPL-3.0

The mautrix bridge connectors are **AGPL-3.0**. The libraries under them (`mautrix-go`,
`whatsmeow`) are **MPL-2.0**.

- Compiling the connectors into our binary makes **the binary AGPL**. That fits an open-source
  on-device core: we publish its source.
- AGPL's network clause means the **hosted remote version** must also offer its source to users if
  it runs these connectors, including our modifications.
- **Decision (2026-11-28): AGPL-3.0 is fine.** The on-device binary and the hosted version ship under AGPL-3.0.
- Options that were considered:
  1. AGPL everything, and monetize hosting, operations and support (code is open, service is paid).
  2. Ask the mautrix maintainers about a commercial license.
  3. Hosted version runs **unmodified** bridges as separate processes over Matrix (today's
     prototype shape), keeping our gateway separate from the AGPL code.
  4. Write our own connectors on the MPL libraries for selected networks (WhatsApp first).

## 8. Milestones

| # | Milestone | Done when |
|---|---|---|
| M0 ✅ | **Spike**: MCP connector implementing `MatrixConnector`, WhatsApp only | Done 2026-11-29: linked by pairing code via MCP tools, read, replied and reacted on a real account; session survives restarts; messages sent while offline arrive on reconnect. Binary 31.6 MB (trim the Matrix-only imports in M3). Claude Desktop check still to do. |
| M1 ✅ | Full tool set + policy gate + audit log + encrypted storage | Done 2026-11-29: 19 tools; policy gate (kill switch, reply-first, rate caps with new-account limits, no broadcast) with unit tests and audit log; messages and media AES-GCM encrypted at rest, key in OS keychain (0600 key file fallback), 30-day retention. Live-tested on the test account: kill switch, search, chat info, media download. Not yet live-tested: sending media and receiving media (the sandbox blocks WhatsApp's media CDN), groups (test account has none). |
| M2 ✅ | Add Telegram, LinkedIn, Signal, Meta, Slack, X, Google Messages | Done 2026-12-01 (built, not yet live-tested): one bridge per network in one process (own DB each, shared policy/audit), tools route across networks, QR logins return an image, cookie logins list where to find each value. All 8 default networks start and return their first login step; Signal builds with `-tags signal`. Live testing per network: docs/TESTING-M2.md. Binary 86 MB (125 MB with Signal). Slack moved behind `-tags slack` on 2026-12-15 after failed live tests. |
| M3 (in progress) | Packaging: GoReleaser, npx wrapper, Homebrew formula, CI for 3 OSes | Done 2026-12-01: CI (tests + native builds for linux amd64/arm64, macOS arm64/Intel, windows amd64), tag-driven release with checksums, generated Homebrew formula, npm launcher `@edison-watch/message-mcp` (downloads + verifies the binary). Full and lite (no Telegram or LINE, 50 MB vs 89 MB) variants. Remaining: first release run, NPM_TOKEN, Signal builds, macOS signing. See docs/RELEASING.md. |
| M4 | v1.1: Discord port, iMessage | |

## 9. Risks

| Risk | Mitigation |
|---|---|
| `MatrixConnector` was designed for Matrix, not MCP; using it this way is unofficial | M0 spike proves it with WhatsApp before committing to the rest |
| Account bans (all unofficial protocols) | Policy gate defaults; on-device means the user's own IP; clear disclosure |
| Upstream bridge changes break our connector | Pin bridge versions; CI against upstream weekly |
| AGPL obligations | Decided: ship under AGPL-3.0 (section 7) |
