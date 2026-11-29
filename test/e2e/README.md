# End-to-end test against a real WhatsApp account

Drives the built binary over stdio MCP exactly like an MCP client would.
Needs Python with `fastmcp`.

```bash
CGO_ENABLED=1 go build -tags goolm -o message-mcp ./cmd/message-mcp
```

1. Link: prints a pairing code; enter it on the phone under Linked devices →
   Link with phone number instead. Waits up to ~5 minutes.

   ```bash
   python test/e2e/link.py ./message-mcp ./e2e-data +447700900123
   ```

2. Round trip: waits up to ~10 minutes for an incoming chat, then reads it,
   replies and reacts 👍.

   ```bash
   python test/e2e/roundtrip.py ./message-mcp ./e2e-data
   ```

The scripts pass the parent environment through so HTTPS_PROXY works.
