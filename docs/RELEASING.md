# Releasing

Push a version tag; `.github/workflows/release.yml` does the rest:

```bash
git tag v0.3.0 && git push origin v0.3.0
```

1. Two variants per platform, `message-mcp-*` (full) and `message-mcp-lite-*` (no Telegram, no LINE), as native builds on GitHub runners: linux amd64/arm64, macOS arm64 + Intel (on an Apple Silicon
   runner), windows amd64. Each binary is smoke-tested with `--version` where the runner can run it.
2. `checksums.txt` (SHA-256) and a GitHub release with all archives, plus the npm launcher
   as `message-mcp-npm.tgz`. That runs without npm:
   `npx -y https://github.com/Edison-Watch/message-mcp/releases/latest/download/message-mcp-npm.tgz`.
   The launcher runs the newest release on its channel, not the one it came with: on start it
   looks that release up (at most every 15 minutes), downloads its build if it is not cached,
   checks it against `checksums.txt` and keeps the previous one to fall back to. So publishing a
   release is all it takes: each device that launches message-mcp this way moves to it the first
   time its daemon starts message-mcp after its next check, which can be up to 15 minutes after
   the release. Offline, it runs the newest cached build of its channel (demo also takes a
   cached stable one); a device with nothing cached cannot start until it is online, since the
   launcher tarball holds no binary.

   | Channel | Releases | Found via | Launch |
   |---|---|---|---|
   | stable (default) | `vX.Y.Z`, this workflow | GitHub's `/releases/latest` redirect | `npx -y <url>` |
   | demo | `vX.Y.Z-beta.N`, `release-demo.yml` on each push to `main` that changes shipped code | the newest `-beta.N` in `releases.atom` | `npx -y <url> --channel=demo` |

   The two lineages never mix: demo does not jump to a newer stable, stable never takes a
   beta. Demo runs stable until its first build exists. The SealGate demo dashboard's catalog
   entry carries `--channel=demo`; every other one leaves it out. `--pin=X.Y.Z` (or
   `MESSAGE_MCP_VERSION`) runs one release; `MESSAGE_MCP_CHANNEL` overrides the channel on a
   device. Launcher options go before message-mcp's own arguments and are not passed on.
3. `Formula/message-mcp.rb` and `Formula/message-mcp-lite.rb` regenerated from the checksums and committed to `main`.
4. The npm launcher `@edison-watch/message-mcp` published at the same version.

Every push to `main` and every PR runs `.github/workflows/ci.yml`: vet, the race-enabled test
suite (fake-network end-to-end tests included) and the same 5 builds.

## One-time setup

- **npm**: create the `edison-watch` org on npmjs.com (the unscoped name `message-mcp` is taken by
  another project), create an automation token, and add it as the `NPM_TOKEN` repository secret.
  Without it, releases skip the npm step with a warning.
- **Branch protection**: if `main` requires reviews, allow `github-actions[bot]` to push, or the
  formula commit fails (the release itself still succeeds).

## Not in the pipeline yet

- Signal builds (need libsignal compiled per platform; see BUILDING.md).
- macOS code signing and notarization. Binaries installed via Homebrew or the npm launcher don't
  get the quarantine flag, so they run without it; a downloaded-in-browser binary would be blocked
  by Gatekeeper.
