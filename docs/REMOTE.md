# Remote MCP (hosted, multi-user)

The same binary serves MCP over **Streamable HTTP** with `--http`, so it can run always-on in the
cloud. The stdio server (the default, no `--http`) is unchanged and needs none of this.

Two auth modes, chosen with `MESSAGE_MCP_AUTH_MODE`. Both verify a signed JWT against the issuer's
public keys. Every valid token gets in, unless you set an allowlist or the server reaches its user
limit (see Users below).

| Mode | For | How the caller gets a token |
|---|---|---|
| `edison-jwt` (default) | SealGate | SealGate signs a short-lived per-user JWT and attaches it to every call. No login page, no consent screen. Same contract as the first-party fleet in [Edison-Watch/custom-mcps](https://github.com/Edison-Watch/custom-mcps) (`shared/auth`). |
| `oauth` | Claude.ai, ChatGPT, Cursor directly | MCP authorization spec: this server is the resource server, your OAuth provider (WorkOS, Auth0, ...) is the authorization server. |

```
                       ┌──────────── edison-jwt (default) ────────────┐
 agent ──▶ SealGate ──▶│ /mcp  Bearer RS256 JWT                       │
           (signed in) │   iss = https://demo-dashboard.sealgate.ai   │
                       │   aud = message-mcp     sub = a user         │
                       │   verified via SealGate's /.well-known/jwks  │
                       └──────────────────────────────────────────────┘
 every mode:  /login/<one-time token>  cookie / password forms for linking accounts
              /healthz
```

**Users:** every caller with a valid token gets their own accounts, within the allowlist and the
user limit below. In `edison-jwt` mode that is
every signed-in SealGate user; in `oauth` mode, everyone your provider signs in. The server keeps
each user's linked accounts, messages, media, policy limits and audit log in their own directory,
`<data-dir>/users/<hash of subject>/`, and gives them their own MCP server. One user cannot see or
use another user's accounts. A user's networks start on their first call and keep running until
the process stops, so they keep receiving messages. After a restart, the server reopens every
user who has a directory. With an allowlist, it reopens only the listed users.

`MESSAGE_MCP_MAX_USERS` (default 100) limits how many users can have a directory. A new user past
the limit gets 503. Each active user keeps a connection to each linked network open, and all users
share one outbound IP, which networks can count against ban limits (see the ban-risk chart in the
README).

To limit the server to some users, set `MESSAGE_MCP_ALLOWED_SUBJECTS` to their subjects (user IDs).
Others then get 403, and their subject is logged
(`Valid token from a subject not in MESSAGE_MCP_ALLOWED_SUBJECTS`).

**Upgrading from a single-owner server:** at startup the server moves any data in the root of the
data directory into the directory of the **first** subject in `MESSAGE_MCP_ALLOWED_SUBJECTS`, the
former owner. If that data exists and the variable is empty, the server refuses to start. Deploy
once with the variable unchanged, then remove it to open the server to everyone. The log and
`data.key` stay in the root.

## Environment

| Variable | Mode | Default / example |
|---|---|---|
| `MESSAGE_MCP_PUBLIC_URL` | all, required | `https://messages.example.com` |
| `MESSAGE_MCP_ALLOWED_SUBJECTS` | all, optional | unset: every valid token; else allowed `sub` values, comma-separated |
| `MESSAGE_MCP_MAX_USERS` | all | `100`; `0` for no limit |
| `MESSAGE_MCP_DATA_KEY` | all, required on servers | `openssl rand -base64 32`, as a secret |
| `MESSAGE_MCP_AUTH_MODE` | all | `edison-jwt` |
| `EDISON_JWT_ISSUER` | edison-jwt | `https://demo-dashboard.sealgate.ai` |
| `EDISON_JWT_AUDIENCE` | edison-jwt | `message-mcp` (the catalog id) |
| `EDISON_JWKS_URL` | edison-jwt | `https://demo-dashboard.sealgate.ai/.well-known/jwks.json` |
| `MESSAGE_MCP_OAUTH_ISSUER` | oauth, required | `https://your-app.authkit.app` (exactly as in tokens' `iss`) |
| `MESSAGE_MCP_OAUTH_AUDIENCE` | oauth | `<PUBLIC_URL>/mcp` |
| `MESSAGE_MCP_OAUTH_JWKS_URL` | oauth | discovered from the issuer's metadata |
| `MESSAGE_MCP_OAUTH_SCOPES` | oauth | advertised in metadata |
| `MESSAGE_MCP_TELEGRAM_API_ID` / `_API_HASH` | for Telegram | from my.telegram.org |
| `MESSAGE_MCP_SENDING` | all | `off` disables all sends |
| `MESSAGE_MCP_CHROME` | all | unset: find Chromium/Chrome; a path to use that browser; `off` disables the server's browser |
| `MESSAGE_MCP_CHROME_USER` | all, as root | `chrome`, else `nobody`: the unprivileged user the server's browser runs as |
| `MESSAGE_MCP_EGRESS_CHECK` | all | unset: log the public IPv4 address and its country (from Cloudflare's `/cdn-cgi/trace`) at start and when it changes, checked hourly; `off` disables. Networks place sign-ins by this address, so it explains "login from <country>" alerts |
| `MESSAGE_MCP_PROXY` | all | unset: Meta sees connections from the server's address. `http://user:pass@host:8080`, or `socks5://host:1080` without a password: Messenger and Instagram connect through it (Messenger's encrypted chats too), and so does the server's browser. Meta judges a sign-in by where it comes from, and a data center far away looks like someone else ("Was this you?", then a locked account). Without placeholders every user shares this one address, so pick a fixed one in the country most of your users are in. With `{country}` in the URL, each user gets a proxy in their own country: `account_login_start` then requires a `country` (a two-letter code such as GB) for Messenger and Instagram, and saves the first one in the file `proxy-country` in the user's data directory. `{session}` becomes a 10-character ID that is the same for a user on every start, for providers with sticky sessions, e.g. `http://USER-country={country}-sticky={session}-time=1d:PASS@connect.proxybase.org:6500`. While accounts on those networks are linked, a different country is refused, so that a linked account never moves to another country. Until a user has a country, their Messenger and Instagram connections and the server's browser fail instead of going around the proxy. Meta then sees the proxy's address, not the one `MESSAGE_MCP_EGRESS_CHECK` logs. Chrome cannot use a SOCKS proxy with a password, so the server's browser refuses to start with one |

The `EDISON_*` names and values match the fleet servers' `wrangler.jsonc`.

## SealGate (edison-jwt)

SealGate only mints these tokens for catalog servers marked `"auth": "edison-jwt"`. The entry is in
[`sealgate/catalog-entry.json`](../sealgate/catalog-entry.json) with its icon. It is the
[fleet catalog schema](https://github.com/Edison-Watch/custom-mcps/blob/main/shared/catalog/schema.json)'s
shape, with reviewed per-tool ACLs. To publish it, copy both files to
`servers/message-mcp/` in custom-mcps. The catalog `id` must equal `EDISON_JWT_AUDIENCE`.

Registering the URL as a plain custom MCP (the dashboard's *Add MCP*) uses OAuth discovery instead,
which this mode deliberately does not offer.

## OAuth (direct clients)

Set `MESSAGE_MCP_AUTH_MODE=oauth`. Any provider works if it (1) supports **Dynamic Client
Registration** (Claude and ChatGPT register themselves) and (2) issues **JWT access tokens** whose
`aud` is the MCP URL.

- **WorkOS AuthKit**: built for MCP. Enable Dynamic Client Registration, set the resource /
  audience to `<PUBLIC_URL>/mcp`. Issuer = your AuthKit domain.
- **Auth0**: create an API with identifier `<PUBLIC_URL>/mcp` (that becomes `aud`), enable
  *OIDC Dynamic Application Registration*, promote your login connection to domain level, and set
  the API as the tenant's default audience so DCR clients get JWTs for it.

In this mode the server also serves `/.well-known/oauth-protected-resource` (RFC 9728) and answers
401 with `WWW-Authenticate: Bearer resource_metadata=...` so clients can find the provider.

## Railway

1. New service from this GitHub repo; Railway builds the `Dockerfile` (build arg `VARIANT=lite`
   to leave out Telegram and LINE).
2. Attach a **volume** at `/data` (every user's sessions, messages and audit log live there).
3. Set the variables above (`MESSAGE_MCP_DATA_KEY` as a secret).
4. Generate a domain; set `MESSAGE_MCP_PUBLIC_URL` to it.
5. Enable **static outbound IPs** (Pro plan) so networks see one stable IP.
6. Health check path: `/healthz`.

## Connecting clients (oauth mode)

- **Claude.ai / Claude Desktop**: Settings → Connectors → Add custom connector → `<PUBLIC_URL>/mcp`.
- **ChatGPT**: Settings → Connectors (developer mode) → add `<PUBLIC_URL>/mcp`.
- **Claude Code**: `claude mcp add --transport http messages <PUBLIC_URL>/mcp`.
- **Cursor**: `{"mcpServers": {"messages": {"url": "<PUBLIC_URL>/mcp"}}}`.

Each client opens your provider's login page once, then calls the tools with the issued token.

## Remote differences

- `media_download` returns the file (images inline, others as an embedded resource), not a path.
- `media_send` takes `file_base64` + `file_name`; server paths are refused.
- Password, code and cookie logins open a sign-in page at `<PUBLIC_URL>/login/...`: one link per login, valid 15 minutes, which walks the user through every step (password, 2FA, ...). Each submission is bound to the step it was shown for.
- The server cannot open a browser on the user's machine, so LinkedIn defaults to its password flow here and X to pasting its `ct0` and `auth_token` cookies on the sign-in page (X's password flow needs a browser after the password). Slack, in builds with `-tags slack`, defaults to its email-code flow.
- Steps that only an app's webview can finish (Messenger's "Verify with Google") run in a Chromium on the server, which the sign-in page shows live and the user drives; the image installs `chromium` for this (~250 MB of RAM while a sign-in is open). `MESSAGE_MCP_CHROME` names another browser binary, or `off` to fall back to pasting the return address. A server running as root runs Chromium as an unprivileged user (`chrome`, which the image creates, else `nobody`; or `MESSAGE_MCP_CHROME_USER`) with a clean environment, and does not start Chromium at all if there is no such user. It tries Chromium's sandbox first; most container hosts forbid the namespaces the sandbox needs, and then Chromium runs without it (still as the unprivileged user, with a warning in the log).
