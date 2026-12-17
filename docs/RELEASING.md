# Releasing

Push a version tag; `.github/workflows/release.yml` does the rest:

```bash
git tag v0.3.0 && git push origin v0.3.0
```

1. Two variants, `message-mcp-*` (full) and `message-mcp-lite-*` (no Telegram, no LINE), built for
   linux/amd64, where the server runs. Each binary is smoke-tested with `--version`.
2. `checksums.txt` (SHA-256) and a GitHub release with all archives.
3. The Homebrew formulae (`Formula/message-mcp.rb`, `Formula/message-mcp-lite.rb`) are **disabled**
   (`if: false` in `release.yml`): `scripts/gen-formula.sh` needs macOS and linux/arm64 archives.
   Re-enable the step together with those builds.
4. The npm launcher `@edison-watch/message-mcp` published at the same version. It runs on Linux
   x86-64 only (`RELEASED` in `npm/bin/message-mcp.js`) and tells users elsewhere to build from source.

Every push to `main` and every PR runs `.github/workflows/ci.yml`: vet, the race-enabled test
suite (fake-network end-to-end tests included) and the same linux/amd64 build.

## One-time setup

- **npm**: create the `edison-watch` org on npmjs.com (the unscoped name `message-mcp` is taken by
  another project), create an automation token, and add it as the `NPM_TOKEN` repository secret.
  Without it, releases skip the npm step with a warning.
- **Branch protection** (only once the Homebrew step is re-enabled): if `main` requires reviews,
  allow `github-actions[bot]` to push, or the formula commit fails (the release itself still succeeds).

## Not in the pipeline yet

- Signal builds (need libsignal compiled per platform; see BUILDING.md).
- macOS code signing and notarization. Binaries installed via Homebrew or the npm launcher don't
  get the quarantine flag, so they run without it; a downloaded-in-browser binary would be blocked
  by Gatekeeper.
