# message-mcp

Give an AI agent safe, policy-checked access to a person's **WhatsApp** (and later other
messengers) through one MCP interface.

![Architecture: hosted and on-device routes from the agent to WhatsApp](docs/architecture.png)

The agent only ever speaks MCP. Underneath, messages flow through a Matrix homeserver
(Synapse) and a [mautrix-whatsapp](https://github.com/mautrix/whatsapp) bridge, which appears
to WhatsApp as a *linked device* on the user's own phone, just like WhatsApp Web.

| # | Piece | What it does |
|---|-------|--------------|
| 01 | **mcp-gateway** (policy layer) | Every send is checked before it reaches WhatsApp: account mapping, reply-first, per-user rate caps, stricter limits for new accounts, no broadcast, kill switch, audit log, plan limits. |
| 02 | **Hosted bridges** (paid, always on) | mautrix-whatsapp shards, each with its own static outbound IP and a small user cap (~25). |
| 03 | **wsproxy** (tunnel) | [mautrix-wsproxy](https://github.com/mautrix/wsproxy): on-device bridges dial *out* over a websocket, so users never open ports. |
| 04 | **On-device bridge** (default) | The bridge runs in a helper app on the user's Mac, so WhatsApp traffic comes from their own home IP, next to their phone. |

Everything inside the dashed region runs on **humanip** infrastructure.

## Status

| Proven | How |
|---|---|
| matrix-mcp works as an MCP server | 43 tools, live against matrix.org |
| Local Synapse + mautrix-whatsapp + matrix-mcp | prototype in this repo |
| WhatsApp linked via pairing code | QR codes rotate too fast to relay through chat; pairing codes don't |
| Full round trip | WhatsApp message in → read via `matrix_read_room_recent` → reply via `matrix_send_message` → delivery receipt from WhatsApp ([video](docs/whatsapp-roundtrip.mp4)) |

Not built yet: the mcp-gateway policy layer, multi-tenant hosting, the on-device helper
app and the wsproxy path (untested with mautrix-whatsapp so far).

## Try it locally

See [prototype/README.md](prototype/README.md). In short:

```bash
prototype/setup.sh
```

```bash
prototype/start.sh
```

```bash
python prototype/scripts/login_phone.py +<your number>
```

## Ban risk, briefly

This uses WhatsApp's unofficial linked-device protocol, so **no setup is ban-proof**.
Bans are driven mainly by *behavior* (bulk sends, messaging strangers, new accounts
automating at once), and only weakly by IP. Hence:

- on-device by default (the user's real IP, no shared reputation);
- hosted shards with dedicated, stable static IPs and few users per IP, with no proxy rotation;
- strict, enforced policy on every send;
- clear risk disclosure to users.

For business-to-customer messaging with zero ban risk, use the official WhatsApp Business
Platform instead; it cannot access personal chats.

## Repo layout

```
docs/architecture.png        diagram above (dark, SealGate palette)
docs/architecture-light.png  light variant
docs/whatsapp-roundtrip.mp4  recording of the live round trip
docs/diagrams/               diagram generator (python + playwright) and icons
prototype/                   local Synapse + bridge + matrix-mcp setup and scripts
assets/icons/                signup icon concepts
```

## Credits

WhatsApp logo from Wikimedia Commons (trademark of Meta). PostgreSQL elephant under the
PostgreSQL License. Device frames ported from the MacBook and iPhone mockups at
[eito.me/ui](https://eito.me/ui); other icons from [eito.me/icons](https://eito.me/icons).
