# Building and running

## Variants

| Build | Tags | Networks | Size (linux/amd64) | Download |
|---|---|---|---|---|
| **full** (default) | `goolm` | WhatsApp, Telegram, Google Messages, Instagram, Messenger, LinkedIn, X, LINE | 89 MB | 29 MB |
| **lite** | `goolm notelegram noline` | the same without Telegram and LINE | 50 MB | 18 MB |
| + Signal | add `signal` | adds Signal | +39 MB | |
| + Slack | add `slack` | adds Slack (not yet working, see [Slack](#slack)) | about +2 MB | |

Telegram is about 35% of the full binary: its whole API schema is generated Go code. LINE is most of the rest of the gap: a pure-Go port of its Letter Sealing encryption module. LINE makes video thumbnails with the `ffmpeg` command when it is installed; `third_party/ffmpeg-go` stands in for the upstream wrapper, which pulled in the AWS SDK.

## Default build (8 networks, no Signal or Slack)

Needs Go (the toolchain line in go.mod fetches Go 1.27.2 automatically) and a C compiler (SQLite).

```bash
CGO_ENABLED=1 go build -tags goolm -trimpath -ldflags="-s -w" -o message-mcp ./cmd/message-mcp
```

## Slack

Slack is out of the default build since 2026-12-15. The code is kept; build with `-tags slack`
(for example `-tags "goolm slack"`) to try it. Where it stands after live tests on macOS with
Google sign-in:

- Works: the window opens on slack.com, the sign-in finishing in a second tab is followed,
  "use Slack in your browser" is clicked automatically, both values are captured (the `d`
  cookie is URL-decoded), and the window and its profile are cleaned up.
- Not working: Slack rejected the captured session when message-mcp verified it. The reason
  was hidden at the time; it is now logged and shown in the failed status. message-mcp also
  now picks the workspace in the `app.slack.com/client/<team>` URL, in case the user is in
  several workspaces, but that has not been live-tested.
- The email-code flow (`email`) has not been live-tested either.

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

Sizes today: 89 MB full, 50 MB lite, about 128 MB full with Signal (Signal size estimated, not measured since LINE was added).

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
