# Releasing

Push a version tag; `.github/workflows/release.yml` does the rest:

```bash
git tag v0.3.0 && git push origin v0.3.0
```

1. Two variants per platform, `message-mcp-*` (full) and `message-mcp-lite-*` (no Telegram, no LINE), as native builds on GitHub runners: linux amd64/arm64, macOS arm64 + Intel (on an Apple Silicon
   runner), windows amd64. Each binary is smoke-tested with `--version` where the runner can run it.
2. `checksums.txt` (SHA-256) and a GitHub release with all archives, plus the npm launcher
   versioned to the release as `message-mcp-npm.tgz`. That runs without npm:
   `npx -y https://github.com/Edison-Watch/message-mcp/releases/download/v0.3.0/message-mcp-npm.tgz`
   (the SealGate marketplace's Messages (Local) uses it until the npm package is published).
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
