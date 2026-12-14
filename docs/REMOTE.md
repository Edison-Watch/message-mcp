# Remote MCP (hosted, multi-user)

The same binary serves MCP over **Streamable HTTP** with `--http`, so it can run always-on in the
cloud. The stdio server (the default, no `--http`) is unchanged and needs none of this.

Two auth modes, chosen with `MESSAGE_MCP_AUTH_MODE`. Both verify a signed JWT against the issuer's
public keys and admit only the subjects (user IDs) on the allowlist.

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

**Users:** the server refuses to start without `MESSAGE_MCP_ALLOWED_SUBJECTS`. Every SealGate
user (or anyone your OAuth provider signs in) can present a valid token, but only listed subjects
get in. Others get 403, and their subject is logged
(`Valid token from a subject not in MESSAGE_MCP_ALLOWED_SUBJECTS`). To add a user, have them call
the server once through SealGate, copy the subject from the log, add it to the list, and redeploy.

Each listed user has separate accounts. The server keeps every user's linked accounts, messages,
media, policy limits and audit log in their own directory, `<data-dir>/users/<hash of subject>/`,
and gives them their own MCP server. One user cannot see or use another user's accounts. A
user's networks start on their first call and keep running until the process stops, so they keep
receiving messages. After a restart, the server reopens every user who has a directory.

The server is sized for a small team (tens of users). Each active user runs a connection to each
linked network, and all users share one outbound IP, which networks can count against ban limits
(see the ban-risk chart in the README).

**Upgrading from a single-owner server:** at startup the server moves any data in the root of the
data directory into the directory of the **first** subject in `MESSAGE_MCP_ALLOWED_SUBJECTS`. Keep
the existing owner first in the list. The log and `data.key` stay in the root.

## Environment

| Variable | Mode | Default / example |
|---|---|---|
| `MESSAGE_MCP_PUBLIC_URL` | all, required | `https://messages.example.com` |
| `MESSAGE_MCP_ALLOWED_SUBJECTS` | all, required | users' `sub` values, comma-separated; the first is the former single owner |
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
   to leave out Telegram).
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
- Cookie and password logins open a one-time form at `<PUBLIC_URL>/login/...` (10 minutes, one use).
