# Remote MCP (hosted, single owner)

The same binary serves MCP over **Streamable HTTP** with `--http`, for clients that can't run a
local process (ChatGPT, Claude.ai) or when you want it always on. Auth is **OAuth 2.1** per the
MCP authorization spec: this server is the *resource server*; your OAuth provider is the
*authorization server*.

```
client ──HTTPS──▶ /mcp (Bearer JWT checked: signature, issuer, audience, expiry, owner)
                  /.well-known/oauth-protected-resource  → tells clients which provider to use
                  /login/<one-time token>                 → cookie / password forms for linking
                  /healthz
```

**Single owner:** the server refuses to start without `MESSAGE_MCP_ALLOWED_SUBJECTS`. Anyone who can
sign in to your provider gets a valid token; only listed subjects get access to your accounts.

## Environment

| Variable | Required | Example |
|---|---|---|
| `MESSAGE_MCP_PUBLIC_URL` | yes | `https://messages.example.com` |
| `MESSAGE_MCP_OAUTH_ISSUER` | yes | `https://your-app.authkit.app` or `https://tenant.us.auth0.com/` (exactly as in tokens' `iss`) |
| `MESSAGE_MCP_ALLOWED_SUBJECTS` | yes | your user's `sub`, comma-separated if several |
| `MESSAGE_MCP_DATA_KEY` | yes (servers) | `openssl rand -base64 32`, stored as a secret |
| `MESSAGE_MCP_OAUTH_AUDIENCE` | no | defaults to `<PUBLIC_URL>/mcp` |
| `MESSAGE_MCP_OAUTH_JWKS_URL` | no | discovered from the issuer's metadata |
| `MESSAGE_MCP_OAUTH_SCOPES` | no | advertised in metadata |
| `MESSAGE_MCP_TELEGRAM_API_ID` / `_API_HASH` | for Telegram | from my.telegram.org |
| `MESSAGE_MCP_SENDING` | no | `off` disables all sends |

## OAuth provider

Any provider works if it (1) supports **Dynamic Client Registration** (Claude and ChatGPT register
themselves) and (2) issues **JWT access tokens** whose `aud` is the MCP URL.

### Bundled: Better Auth (`auth/`)

`auth/` is a small self-hosted authorization server built on
[Better Auth](https://www.better-auth.com) (`oauthProvider` + `jwt` + `cimd` plugins). It is made for
exactly this: one owner, one resource.

```
Claude / ChatGPT / Cursor                auth/ (Better Auth)                     message-mcp
        │  POST /mcp ───────────────────────────────────────────────────────────▶ 401 + resource_metadata
        │  GET /.well-known/oauth-protected-resource ───────────────────────────▶ authorization_servers
        │  POST /api/auth/oauth2/register  (DCR) ───▶ client_id
        │  browser: /oauth2/authorize ─▶ /login ─▶ /consent ─▶ redirect with code
        │  POST /oauth2/token (PKCE, resource) ─────▶ ES256 JWT  aud=<PUBLIC_URL>/mcp  sub=owner
        │  POST /mcp  Bearer JWT ───────────────────────────────────────────────▶ verified via JWKS
```

- **Single owner:** the owner account is created on first boot from `OWNER_EMAIL` +
  `OWNER_PASSWORD`; sign-up is closed at the router. The log prints the owner's user ID: put it in
  message-mcp's `MESSAGE_MCP_ALLOWED_SUBJECTS`.
- **Every client:** open DCR (with loopback redirects treated as native apps, for Claude Code and
  Cursor), Client ID Metadata Documents, PKCE required. Clients that forget RFC 8707 `resource`
  still get a token for the MCP URL, because it is the only resource.
- **Tokens:** ES256 JWT access tokens, 1 hour, with refresh tokens. The session-JWT endpoint is
  closed, so the only JWTs minted are audience-bound access tokens.
- **Metadata** at `/.well-known/oauth-authorization-server/api/auth` (RFC 8414) and
  `/api/auth/.well-known/openid-configuration`.

| Variable | Required | Example |
|---|---|---|
| `AUTH_URL` | yes | `https://auth.example.com` (issuer becomes `<AUTH_URL>/api/auth`) |
| `BETTER_AUTH_SECRET` | yes | `openssl rand -base64 32`, as a secret |
| `MCP_RESOURCE` | yes | `<message-mcp PUBLIC_URL>/mcp` |
| `OWNER_EMAIL` | yes | your email |
| `OWNER_PASSWORD` | first boot | 12+ characters; can be removed after the owner exists |
| `DATA_DIR` | no | `/data` (SQLite `auth.db`; mount a volume) |

Then set message-mcp's `MESSAGE_MCP_OAUTH_ISSUER=<AUTH_URL>/api/auth`. Tests: `cd auth && npm test`.

### Hosted providers

- **WorkOS AuthKit**: built for MCP. Enable Dynamic Client Registration, set the resource /
  audience to `<PUBLIC_URL>/mcp`. Issuer = your AuthKit domain.
- **Auth0**: create an API with identifier `<PUBLIC_URL>/mcp` (that becomes `aud`), enable
  *OIDC Dynamic Application Registration*, promote your login connection to domain level, and set
  the API as the tenant's default audience so DCR clients get JWTs for it.

Your `sub` (for `ALLOWED_SUBJECTS`) is in the provider's user dashboard (WorkOS: user ID;
Auth0: `user_id`, e.g. `google-oauth2|123...`).

## Railway

Two services from this repo in one project:

- **auth**: root directory `auth/` (its `Dockerfile`), volume at `/data`, health check `/healthz`,
  variables from the table above.
- **message-mcp**, set up as below.

1. New service from this GitHub repo; Railway builds the `Dockerfile` (build arg `VARIANT=lite`
   to leave out Telegram).
2. Attach a **volume** at `/data` (sessions, messages, audit log live there).
3. Set the variables above (`MESSAGE_MCP_DATA_KEY` as a secret).
4. Generate a domain; set `MESSAGE_MCP_PUBLIC_URL` to it.
5. Enable **static outbound IPs** (Pro plan) so networks see one stable IP.
6. Health check path: `/healthz`.

## Connecting clients

- **Claude.ai / Claude Desktop**: Settings → Connectors → Add custom connector → `<PUBLIC_URL>/mcp`.
- **ChatGPT**: Settings → Connectors (developer mode) → add `<PUBLIC_URL>/mcp`.
- **Claude Code**: `claude mcp add --transport http messages <PUBLIC_URL>/mcp`.
- **Cursor**: `{"mcpServers": {"messages": {"url": "<PUBLIC_URL>/mcp"}}}`.

Each client opens your provider's login page once, then calls the tools with the issued token.

## Remote differences

- `media_download` returns the file (images inline, others as an embedded resource), not a path.
- `media_send` takes `file_base64` + `file_name`; server paths are refused.
- Cookie and password logins open a one-time form at `<PUBLIC_URL>/login/...` (10 minutes, one use).
