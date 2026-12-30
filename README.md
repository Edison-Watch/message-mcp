<h1><img src="sealgate/message-mcp.svg" width="44" align="top" alt=""> message-mcp</h1>

Safe, policy-checked access to your own messaging accounts for AI agents, through one MCP server.

Link WhatsApp, Telegram, Google Messages, Instagram, Messenger, LinkedIn, X or LINE, and your agent can read, search, reply, react and send media. Every send is checked by a policy gate and logged.

![One server, every messaging app](docs/architecture.png)

<details>
<summary>Architecture in depth: hosted + on-device (WhatsApp prototype)</summary>

<br>

![The hosted and on-device WhatsApp prototype: agent, mcp-gateway policy, Synapse and Postgres, static-IP hosted bridges, an outbound wsproxy tunnel, and a bridge on your Mac](docs/architecture-prototype.png)

The first prototype, with WhatsApp as the example. The policy gate, static-IP hosting and running on your own computer still work this way. Synapse, Postgres, the separate bridges and the wsproxy tunnel are gone: message-mcp is now one binary with the bridges built in, and message content and media are encrypted at rest.

</details>

## Quickstart

Paste this to your agent:

```text
Install message-mcp (https://github.com/Edison-Watch/message-mcp) for me.
If you run on my computer, add it as a local stdio MCP server: npx -y @edison-watch/message-mcp
(if that package is not published yet, build it from source: docs/BUILDING.md)
If you run anywhere else, add the cloud MCP server through SealGate: https://msg.sealgate.ai/mcp
Then help me link my first messaging account.
```

The agent picks for you: local when it runs on your computer, cloud when it runs anywhere else.

## Examples

![Three requests and the chats they reach: a catch-up on a Telegram group, a reply on LinkedIn, and a WhatsApp broadcast the policy gate holds back to lower the risk of a ban](docs/examples.png)

Ask in plain words. The agent picks the tools and the app, and the [policy gate](#policy-gate) holds back the sends most likely to get an account banned, like the same text to many chats, too many messages an hour, or messaging strangers.

## Local or cloud

<table>
<tr><th width="50%">Local</th><th width="50%">Cloud</th></tr>
<tr>
<td valign="top"><img src="docs/local.png" alt="Local: message-mcp runs on your computer and talks to your apps directly"></td>
<td valign="top"><img src="docs/cloud.png" alt="Cloud: your agent, anywhere, reaches message-mcp in the cloud through SealGate"></td>
</tr>
<tr>
<td valign="top">Runs on your computer<br>Just you, from your home IP<br>Runs while your MCP client is open</td>
<td valign="top">Runs on a hosted server, or <a href="docs/REMOTE.md">host your own</a><br>Many users, each kept apart, one outbound IP (static when configured)<br>Always on</td>
</tr>
<tr>
<td valign="top">Add to your MCP client (stdio):<br><code>npx -y @edison-watch/message-mcp</code><br>or <code>brew install message-mcp</code></td>
<td valign="top">Add to your MCP client, through <a href="https://sealgate.ai">SealGate</a>:<br><code>https://msg.sealgate.ai/mcp</code></td>
</tr>
</table>

Lite build (18 MB instead of 29 MB, without Telegram and LINE): `MESSAGE_MCP_VARIANT=lite` with npx, `brew install message-mcp-lite`, or the `VARIANT=lite` Docker build arg when hosting your own.

Homebrew needs `brew tap edison-watch/message-mcp https://github.com/Edison-Watch/message-mcp` first. npx and Homebrew download release binaries, so they work from the first tagged release; until then, [build from source](docs/BUILDING.md). Until `@edison-watch/message-mcp` is on npm, run the launcher straight from GitHub: `npx -y https://github.com/Edison-Watch/message-mcp/releases/latest/download/message-mcp-npm.tgz`. The launcher always runs the newest stable release (checked at most every 15 minutes); `--channel=demo` follows the demo builds of `main` instead, and `--pin=X.Y.Z` stays on one release ([details](docs/RELEASING.md)).

Then ask your agent to link an account. It walks you through the QR code, phone code or sign-in page.

## Reducing ban risk

No unofficial client is ban-proof. Messaging apps ban accounts for how they behave, so message-mcp keeps your agent behaving like you:

- **Your own IP.** Locally it sends from your home IP. In the cloud it sends from one outbound IP (static when configured). Instagram and Messenger run only locally unless the server is started with `--local-networks`: they are likely to treat a sign-in from a data center as a stolen account.
- **A policy gate on every send.** It holds back the patterns that get accounts banned, and logs every send (`audit_log`).
- **A slower start.** Newly linked accounts get lower limits for their first 14 days.

![Ban risk by behavior, and our defaults](docs/ban-risk.png)

### Policy gate

![Policy gate: allowed and blocked sends](docs/policy.png)

| Rule | Default |
|---|---|
| Kill switch | `MESSAGE_MCP_SENDING=off` blocks all sends |
| Reply-first | Only chats with an inbound message in the last 14 days |
| Rate caps | 30 sends per hour, 200 per day, per account |
| New accounts | 10 per hour, 50 per day for the first 14 days |
| No broadcast | Same or near-identical text (case, spacing, punctuation and digits ignored) to more than 3 chats within 10 minutes |

Ask your agent to run `policy_status` to see each account's limits and how much is left.

## Reference

<details>
<summary>How each network signs in</summary>

| Network | Local | Cloud |
|---|---|---|
| WhatsApp | QR, or a pairing code typed on the phone | same |
| Google Messages | QR from the phone app | same |
| LINE | QR from the phone app (or email, password and PIN) | same |
| Telegram | Phone number, code, then 2FA password if set | same, on a sign-in page |
| LinkedIn | Email and password in a one-time form that opens in your regular browser when available | Email and password on the hosted form, then any verification step |
| X | Browser window on x.com; without a browser, paste the `ct0` and `auth_token` cookies | Paste the `ct0` and `auth_token` cookies |
| Messenger | Email and password, then optionally the secure storage PIN to restore encrypted history | Only with `--local-networks` (see [REMOTE.md](docs/REMOTE.md)) |
| Instagram | Browser cookies | Only with `--local-networks` (see [REMOTE.md](docs/REMOTE.md)) |

LinkedIn links separately from your website session. Locally, `flow="existing"` opens your inbox for manual linking through the local form. Only `flow="cookies"` launches a separate browser profile.

To [test a local build](docs/TESTING-M2.md), stop the MCP client and run `scripts/login-smoke.py ./message-mcp linkedin --persist --check-read`. This saves the login and verifies a stored message without printing its contents.

In the cloud, passwords, codes and cookies go into a one-time sign-in page, never the chat. Telegram needs an app ID and hash from [my.telegram.org](https://my.telegram.org).

</details>

<details>
<summary>The tools</summary>

Each linked app adds four tools, named after it, e.g. `whatsapp_send`:

| Tool | Does |
|---|---|
| `<app>_chats` | List or search chats and groups; one chat's details and members |
| `<app>_read` | Read or search messages; get an attachment |
| `<app>_send` | Send text or a file, or reply |
| `<app>_react` | React with an emoji |

`<app>`: `whatsapp`, `telegram`, `gmessages`, `instagram`, `messenger`, `linkedin`, `twitter`, `line`.

Always there: `networks_list`, `accounts_list`, `login_start`, `login_status`, `login_submit`, `logout`, `policy_status`, `audit_log`.

New app's tools not showing? Refresh your client's tool list.

</details>

## Status

Done: one binary, 8 networks, 4 tools each, policy gate, encrypted storage, cloud mode. Next: live tests on every network ([checklist](docs/TESTING-M2.md)) and packaging.

Docs: [SPEC](docs/SPEC.md) · [BUILDING](docs/BUILDING.md) · [REMOTE](docs/REMOTE.md) · [RELEASING](docs/RELEASING.md) · [TESTING](docs/TESTING-M2.md)

<sub>Messaging app logos: [Simple Icons](https://simpleicons.org) (CC0); trademarks of their owners. MacBook and iPhone frames from [eito.me/ui/macbook-mock](https://eito.me/ui/macbook-mock) and [eito.me/ui/iphone-mock](https://eito.me/ui/iphone-mock), icons from [eito.me/icons](https://eito.me/icons). Diagrams are generated by [docs/diagrams](docs/diagrams).</sub>
