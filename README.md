# message-mcp

Safe, policy-checked access to your personal messaging accounts for AI agents, through one MCP server.

One binary links your own accounts on **WhatsApp, Telegram, Google Messages, Instagram, Messenger, LinkedIn, X and LINE** (plus Signal and Slack as build options) and gives an agent 20 MCP tools to list chats, read, search, reply, react and send media. Every send passes a policy gate and lands in an audit log.

> WhatsApp appears in the examples and images below because it was the first network we tested end to end. Every network uses the same tools, the same policy gate and the same storage.

```
                    ┌──────────────────── message-mcp (one binary) ────────────────────┐
                    │                                                                  │
 ┌───────┐   MCP    │  ┌───────────┐   ┌─────────────┐   ┌──────────────────────────┐  │      ┌──────────────────┐
 │ Agent │◀────────▶│  │ 20 tools  │──▶│ policy gate │──▶│ network connectors       │──┼─────▶│ WhatsApp         │
 └───────┘  stdio   │  │ read,     │   │ kill switch │   │ (bridgev2, in-process)   │  │      │ Telegram         │
            or HTTP │  │ search,   │   │ reply-first │   │                          │  │      │ Google Messages  │
                    │  │ send, ... │   │ rate caps   │   │                          │  │      │ Instagram        │
                    │  └───────────┘   │ broadcast   │   └────────────┬─────────────┘  │      │ Messenger        │
                    │                  │ audit log   │                │                │      │ LinkedIn, X      │
                    │                  └─────────────┘   ┌────────────▼─────────────┐  │      │ LINE             │
                    │                                    │ encrypted SQLite storage │  │      │ (+ Signal, Slack)│
                    │                                    │ sessions, messages, media│  │      └──────────────────┘
                    │                                    └──────────────────────────┘  │
                    └──────────────────────────────────────────────────────────────────┘
```

## Two ways to run it: local or cloud

The same binary runs either on your own computer (local) or as a hosted, always-on server (cloud).

```
 LOCAL: stdio, one user                       CLOUD: Streamable HTTP, many users

 ┌────────── your computer ──────────┐        ┌───────┐         ┌────────────────────┐
 │                                   │        │ Agent │──MCP───▶│ SealGate (JWT), or │
 │  ┌────────────┐      ┌──────────┐ │        └───────┘         │ OAuth: Claude.ai,  │
 │  │ MCP client │stdio │message-  │ │                          │ ChatGPT, Cursor    │
 │  │ (Claude..) │◀────▶│mcp       │ │                          └─────────┬──────────┘
 │  └────────────┘      └────┬─────┘ │                                    │ /mcp
 │                           │       │        ┌───────────────────────────▼──────────┐
 │  data dir + OS keychain ◀─┤       │        │  message-mcp --http  (e.g. Railway)  │
 │                           │       │        │  users/<hash>/  one dir per user     │
 └───────────────────────────┼───────┘        │  /data volume + DATA_KEY secret      │
                             │                │  /login/<token>  sign-in pages       │
                     your home IP             └───────────────────┬──────────────────┘
                             │                                    │ one static IP
                             ▼                                    ▼
                        networks                              networks
```

| | **Local** | **Cloud** (remote) |
|---|---|---|
| How it starts | Your MCP client launches it (`npx`, Homebrew or a binary) | `message-mcp --http :8080`, from the [Dockerfile](Dockerfile) |
| Transport | MCP over stdio | MCP over Streamable HTTP at `/mcp` |
| Users | One: you | Many, each with separate accounts and data (default limit 100) |
| Auth | None needed, it is your own process | SealGate signed JWT (default), or OAuth for Claude.ai, ChatGPT and Cursor |
| Always on | Only while your MCP client runs | Yes, keeps receiving messages between calls |
| Where data lives | OS config dir, key in the OS keychain | `/data` volume, key from the `MESSAGE_MCP_DATA_KEY` secret |
| Outbound IP | Your own home IP | One shared static IP for every user |
| Account sign-in | QR or phone code; LinkedIn and X open a browser window on your machine | A one-time sign-in page at `/login/...`; LinkedIn by password, X by pasted cookies |
| Media | `media_download` returns a file path; `media_send` takes a path | Files go inline (images) or as base64 |
| Best for | Personal use, lowest ban risk | Teams, hosted agents, SealGate users |

Cloud setup, auth modes and every environment variable: [docs/REMOTE.md](docs/REMOTE.md).

## Two builds: full or lite

Both builds have the same tools, policy gate and storage. Lite leaves out the two networks that take the most space.

| | **Full** (default) | **Lite** |
|---|---|---|
| Networks | WhatsApp, Telegram, Google Messages, Instagram, Messenger, LinkedIn, X, LINE (8) | WhatsApp, Google Messages, Instagram, Messenger, LinkedIn, X (6) |
| Left out | | Telegram, LINE |
| Download | 29 MB | 18 MB (38% smaller) |
| Binary on disk | 89 MB | 50 MB (44% smaller) |
| Go build tags | `goolm` | `goolm notelegram noline` |
| npx | default | `"env": { "MESSAGE_MCP_VARIANT": "lite" }` |
| Homebrew | `brew install message-mcp` | `brew install message-mcp-lite` |
| Docker (cloud) | default | build arg `VARIANT=lite` |

Sizes are linux/amd64. Telegram is about 35% of the full binary (its whole API schema is generated Go code), and LINE's encryption module is most of the rest of the gap.

Optional extras, built from source only:

| Extra | Build tag | Size | Status |
|---|---|---|---|
| Signal | `signal` | +39 MB | Works; needs Rust's `libsignal_ffi` ([how](docs/BUILDING.md#with-signal)) |
| Slack | `slack` | +2.6 MB | Sign-in not yet passing live tests ([details](docs/BUILDING.md#slack)) |

## Install (local)

Claude Desktop (`claude_desktop_config.json`):

```json
{ "mcpServers": { "messages": { "command": "npx", "args": ["-y", "@edison-watch/message-mcp"] } } }
```

Homebrew (macOS, Linux):

```bash
brew tap edison-watch/message-mcp https://github.com/Edison-Watch/message-mcp
```

```bash
brew install message-mcp
```

Or download a binary from [Releases](https://github.com/Edison-Watch/message-mcp/releases). The npx launcher and the Homebrew formulas fetch release binaries, so they work from the first tagged release ([docs/RELEASING.md](docs/RELEASING.md)). Until then, build from source: [docs/BUILDING.md](docs/BUILDING.md).

Telegram needs an app ID and hash from [my.telegram.org](https://my.telegram.org) in `MESSAGE_MCP_TELEGRAM_API_ID` and `MESSAGE_MCP_TELEGRAM_API_HASH`.

## Linking accounts

Ask the agent to link a network; it calls `account_login_start` and walks you through it. In the cloud, every step that needs a password, code or cookie happens on a one-time sign-in page (valid 15 minutes), never in the chat.

| Network | Local | Cloud |
|---|---|---|
| WhatsApp | QR, or a pairing code typed on the phone | same |
| Signal, Google Messages | QR from the phone app | same |
| LINE | QR from the phone app (or email, password and PIN) | same |
| Telegram | Phone number, the code Telegram sends, then 2FA password if set | same, on the sign-in page |
| LinkedIn | Browser window on linkedin.com | Email and password, then any code LinkedIn sends |
| X | Browser window on x.com | Paste the `ct0` and `auth_token` cookies |
| Messenger | Email and password on a sign-in page, then the secure storage PIN for encrypted history | same; "Verify with Google" runs in a server-side Chromium |
| Instagram | Browser cookies from instagram.com | same |
| Slack (build tag) | Browser window | Email code |

The local browser window needs a Chromium-based browser (Chrome, Edge, Brave, Chromium, Vivaldi, or Arc on macOS) and a display. SSO and 2FA in that window still need testing on real accounts. Details: [docs/TESTING-M2.md](docs/TESTING-M2.md).

## Tools

| Group | Tools |
|---|---|
| Networks and accounts | `networks_list`, `accounts_list`, `account_login_start`, `account_login_status`, `account_login_submit`, `account_logout` |
| Chats | `chats_list`, `chats_search`, `chat_info`, `groups_list`, `group_members` |
| Messages | `messages_read`, `messages_search`, `messages_send`, `messages_reply`, `messages_react` |
| Media | `media_download`, `media_send` |
| Safety | `policy_status`, `audit_log` |

## Policy gate

Every send, reply, reaction and file is checked before it reaches any network, and every attempt (allowed or blocked) goes to the audit log.

| Rule | Default |
|---|---|
| Kill switch | `MESSAGE_MCP_SENDING=off` blocks all sends |
| Reply-first | Only chats with an inbound message in the last 14 days |
| Rate caps | 30 sends per hour, 200 per day, per account |
| New accounts | 10 per hour, 50 per day for the first 14 days after linking |
| No broadcast | Same text to more than 3 chats within 10 minutes is blocked |

![Policy gate: allowed and blocked sends (WhatsApp as the example)](docs/policy.png)

![Ban risk by behavior, and our defaults](docs/ban-risk.png)

## Security

- Sessions, messages and media are encrypted at rest. Locally the key is in the OS keychain (or `data.key` if there is none); on servers it comes from the `MESSAGE_MCP_DATA_KEY` secret, so it never sits on the same disk as the data.
- In cloud mode each user gets their own directory, MCP server and audit log; one user cannot see another's accounts.
- The server's Chromium runs as an unprivileged user, never as root, and checks every request against an allowlist.

## Status and docs

**Done (M0 to M2):** one binary, 10 networks, 20 tools, policy gate, encrypted storage, cloud mode with per-user isolation. **Next:** live tests ([checklist](docs/TESTING-M2.md)) and packaging (M3).

The first live proof came from the original prototype (Synapse and matrix-mcp, before everything moved into one binary): a real WhatsApp message read and answered by an agent, with a delivery receipt.

![Prototype round trip: a real WhatsApp message read and answered by an agent](docs/roundtrip.png)

▶ [Watch the live round trip](docs/whatsapp-roundtrip.mp4)

| Doc | What it covers |
|---|---|
| [docs/SPEC.md](docs/SPEC.md) | Design and milestones |
| [docs/BUILDING.md](docs/BUILDING.md) | Building, variants, Signal and Slack, cross-compiling, tests |
| [docs/REMOTE.md](docs/REMOTE.md) | Cloud mode: auth, users, environment, Railway, clients |
| [docs/RELEASING.md](docs/RELEASING.md) | Release pipeline, npm and Homebrew |
| [docs/TESTING-M2.md](docs/TESTING-M2.md) | Live-test checklist per network |
| [prototype/README.md](prototype/README.md) | The original Synapse-based WhatsApp prototype (historical) |

<sub>WhatsApp logo: Wikimedia Commons (trademark of Meta). Device frames from [eito.me/ui](https://eito.me/ui), icons from [eito.me/icons](https://eito.me/icons). Diagrams are generated by [docs/diagrams](docs/diagrams).</sub>
