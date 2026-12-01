# Building and running

## Default build (8 networks, no Signal)

Needs Go (the toolchain line in go.mod fetches Go 1.27.2 automatically) and a C compiler (SQLite).

```bash
CGO_ENABLED=1 go build -tags goolm -trimpath -ldflags="-s -w" -o message-mcp ./cmd/message-mcp
```

## With Signal

Signal links Signal's Rust library `libsignal_ffi`. Build it at the commit that mautrix-signal pins
(the `pkg/libsignalgo/libsignal` submodule of the mautrix-signal version in go.mod; currently
`68ba4f58a6c41553ac31c955d34d961b181e062b`, libsignal v0.108.7). Needs Rust, clang, cmake and protoc.

```bash
git clone https://github.com/signalapp/libsignal.git && cd libsignal && git checkout 68ba4f58a6c41553ac31c955d34d961b181e062b
```

```bash
RUSTFLAGS="-Ctarget-feature=-crt-static" cargo build -p libsignal-ffi --profile=release
```

Then build with the `signal` tag, pointing the linker at the library:

```bash
CGO_ENABLED=1 CGO_LDFLAGS="-L/path/to/libsignal/target/release" go build -tags "goolm signal" -trimpath -ldflags="-s -w" -o message-mcp ./cmd/message-mcp
```

Sizes today: 86 MB default, 125 MB with Signal (trimming is an M3 item).

## Telegram API credentials

Telegram requires every client to use an app registered at https://my.telegram.org (API development tools).
Pass its ID and hash in the environment:

```bash
export MESSAGE_MCP_TELEGRAM_API_ID=123456 MESSAGE_MCP_TELEGRAM_API_HASH=0123456789abcdef0123456789abcdef
```

## Adding to Claude Desktop

In `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "messages": {
      "command": "/absolute/path/to/message-mcp",
      "env": { "MESSAGE_MCP_TELEGRAM_API_ID": "...", "MESSAGE_MCP_TELEGRAM_API_HASH": "..." }
    }
  }
}
```

Flags: `--data-dir` (default: the OS config dir + `/message-mcp`), `--networks whatsapp,telegram`
to enable only some networks, `--version` to list the networks compiled in.
Set `MESSAGE_MCP_SENDING=off` to disable all sending.

## Upstream replace directives

Go ignores `replace` directives in dependencies, so go.mod copies two from the bridges:
`slack-go/slack` → `beeper/slackgo` (mautrix-slack) and `imroc/req/v3` → `beeper/req/v3`
(mautrix-meta). Re-check them when bumping the bridges.
