# Local prototype

Runs the whole path on one machine:

```
agent script ──MCP──▶ matrix-mcp ──Matrix──▶ Synapse ──appservice──▶ mautrix-whatsapp ──▶ WhatsApp
```

All state (venv, Synapse data, bridge DB, logins) goes to `prototype/.state/`, which is
git-ignored. It holds WhatsApp session keys: treat it as secret.

## Requirements

python3, go (`GOTOOLCHAIN=auto` fetches the version the bridge needs), gcc (the bridge
needs CGO for sqlite), git.

## Steps

1. Set up Synapse (`sandbox.local` on 127.0.0.1:8008), build the bridge from source, create
   an admin user and log matrix-mcp in. The password goes to `.state/account.txt`.

   ```bash
   prototype/setup.sh
   ```

2. Start (or restart) Synapse and the bridge.

   ```bash
   prototype/start.sh
   ```

3. Link WhatsApp. A **pairing code** is the reliable option: on the phone go to
   Linked devices → Link a device → *Link with phone number instead* and type the code.

   ```bash
   prototype/.state/venv/bin/python prototype/scripts/login_phone.py +447700900123
   ```

   The QR alternative writes `.state/whatsapp-qr.png` and re-renders it as it rotates.

   ```bash
   prototype/.state/venv/bin/python prototype/scripts/login_qr.py
   ```

4. Send the linked number a WhatsApp message from another phone, then read it and reply
   through matrix-mcp:

   ```bash
   prototype/.state/venv/bin/python prototype/scripts/roundtrip.py "Hi from the agent"
   ```

5. When finished, remove the device under WhatsApp → Linked devices.

## Notes

- `proxyshim/sitecustomize.py` makes aiohttp honor `HTTPS_PROXY`; only needed behind an
  egress proxy (e.g. a sandbox). The scripts add it automatically.
- matrix-mcp always reads `~/.config/matrix-mcp/config.json`, so the scripts run it with
  `HOME=.state/home` to keep this account separate from any other matrix-mcp login.
- Set `MATRIX_MCP` to point at a specific matrix-mcp binary, and `BRIDGE_BOT` if your bot
  user ID differs from `@whatsappbot:sandbox.local`.
