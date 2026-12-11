# Building and running

## Variants

| Build | Tags | Networks | Size (linux/amd64) | Download |
|---|---|---|---|---|
| **full** (default) | `goolm` | WhatsApp, Telegram, LINE, Google Messages, Instagram, Messenger, LinkedIn, Slack, X | 106 MB | 34 MB (gzip) |
| **lite** | `goolm notelegram noline` | the same without Telegram and LINE | 55 MB | 20 MB (gzip) |
| + Signal | add `signal` | adds Signal | +39 MB | |

Telegram is about 36 MB of the full binary: its whole API schema is generated Go code. LINE is about 14 MB:
its connector ([beeper/line](https://github.com/beeper/line), MIT) embeds a pure-Go port of LINE's
secure module for Letter Sealing (E2EE). Leave either out with `notelegram` / `noline`.

`third_party/ffmpeg-go` replaces `github.com/u2takey/ffmpeg-go` (see the `replace` in `go.mod`). beeper/line uses that
library for one video-thumbnail call, and the real module pulls in the AWS SDK; the local copy runs the `ffmpeg`
command directly and saves about 5 MB. It needs `ffmpeg` on the PATH, as the original library did; without it LINE video
messages are sent without a thumbnail. The Docker image does not include ffmpeg (it would add over 100 MB).

## Default build (9 networks, no Signal)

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

Sizes today: 106 MB full, 55 MB lite, about 145 MB full with Signal (Signal adds about 39 MB; not rebuilt since LINE was added).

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

## Tests

```bash
CGO_ENABLED=1 go test -race -tags goolm ./...
```

`internal/app/e2e_test.go` runs the real bridge framework, MCP connector, policy gate and tools
against two fake in-memory networks (`internal/fakenet`) through an in-process MCP client:
login, read, search, reply, react, media in and out, reply-first, rate caps (including 20
concurrent sends against a cap of 10), the kill switch on every send type, unknown IDs, logout.
No accounts or network access needed.

## Cross-compiling

Windows builds from Linux with Zig as the C compiler (`pip install ziglang`):

```bash
CGO_ENABLED=1 GOOS=windows GOARCH=amd64 CC="python -m ziglang cc -target x86_64-windows-gnu" go build -tags goolm -o message-mcp.exe ./cmd/message-mcp
```

macOS binaries compile but must be linked on macOS (or a macOS CI runner): cgo on darwin links
Apple's CoreFoundation and Security frameworks, which only ship in the macOS SDK.
