---
name: release
description: Release message-mcp - tag a stable vX.Y.Z, watch the release workflow, and verify that the binaries, checksums, launcher, Homebrew formulae and channels came out right. Use when asked to release, tag, publish or ship message-mcp, or when the Edison Watch full release (`/release` in edison-watch) reaches its message-mcp step.
---

# Release message-mcp

A stable release is one pushed tag. `.github/workflows/release.yml` does the
rest: native builds for linux amd64/arm64, macOS arm64/Intel and windows amd64
(full and lite), `checksums.txt`, the npm launcher tarball, a GitHub release,
the Homebrew formulae committed to `main`, and the npm package (only when the
`NPM_TOKEN` secret exists). See `docs/RELEASING.md`.

Devices pick a release up by themselves. Every stable-channel launch of the npm
launcher (`npx -y .../releases/latest/download/message-mcp-npm.tgz`, which is
what the release dashboard's Messages (Local) entry runs) moves to the newest
stable the first time its daemon starts message-mcp after the launcher's next
check. The launcher checks at most every 15 minutes, so a start soon after the
release may still run the old one; the update needs a start, not just time.
Nothing on a dashboard changes for a release.

Demo builds are not released by hand: `release-demo.yml` publishes a
`vX.Y.Z-beta.N` prerelease on every push to `main` that changes shipped code
(not docs, Markdown, `Formula/` or `ci.yml`), and the demo dashboard's
`--channel=demo` runs the newest one. Never push a `-beta` tag yourself.

## 1. What's shipping

1. `git fetch origin main --tags`
2. Newest stable: `gh release view --json tagName --jq .tagName` (GitHub's
   "Latest"; never a demo prerelease).
3. `git log --format="%h %s (%an)" <tag>..origin/main -- . ':!docs' ':!*.md' ':!Formula' ':!.github/workflows/ci.yml'`
   - Empty: say there is nothing to release and stop.
   - Otherwise list the commits, grouped as features, fixes and other.
4. CI must be green on the exact commit you will tag (`git rev-parse origin/main`):
   `gh run list --branch main --workflow ci.yml --limit 5 --json headSha,status,conclusion`.
   The run whose `headSha` is that commit must be `completed` / `success`. If it
   is red, running or missing, say so and wait; do not tag an untested commit.

## 2. Version

Propose the next version from the commits (patch for fixes, minor for new
networks, tools or flags, major for breaking changes to tool names or
arguments) and **ask me to confirm it** before tagging.

## 3. Tag

Tag the exact commit CI passed on, never a local one:

```
git tag -a vX.Y.Z <sha> -m "vX.Y.Z"
git push origin vX.Y.Z
```

The tag must be plain `vX.Y.Z`: `release.yml` ignores tags with a `-`.

## 4. Watch the release

`gh run watch $(gh run list --workflow release.yml --limit 1 --json databaseId --jq '.[0].databaseId') --exit-status`

The macOS builds are the slowest (about 10 minutes). If a build job fails,
nothing is published: fix it on `main`, delete the tag
(`git push origin :refs/tags/vX.Y.Z && git tag -d vX.Y.Z`) and tag again.
If only a later step failed (Homebrew, npm), the GitHub release already exists:
report it and fix that step; do not re-tag.

## 5. Verify

Check each, and report each one plainly, failures included:

1. **Assets**: `gh release view vX.Y.Z --json assets --jq '.assets[].name'`
   lists 10 archives (5 platforms x full and lite), `checksums.txt` and
   `message-mcp-npm.tgz`.
2. **Latest**: `curl -sI https://github.com/Edison-Watch/message-mcp/releases/latest | grep -i location`
   ends in `/tag/vX.Y.Z`.
3. **The launcher runs it**, from a clean cache so nothing earlier answers:
   ```
   C=$(mktemp -d)
   MESSAGE_MCP_CACHE=$C npm_config_cache=$C/npm npx -y https://github.com/Edison-Watch/message-mcp/releases/latest/download/message-mcp-npm.tgz --version
   status=$?; rm -rf "$C"; (exit $status)
   ```
   prints `message-mcp X.Y.Z`.
4. **Homebrew**: after the run finishes, `git fetch origin main` again (the
   workflow pushes the formula commit), then `git log origin/main -1 -- Formula/`
   is "Homebrew formulae for vX.Y.Z".
5. **npm**: if the run warned "NPM_TOKEN secret not set; skipping npm publish",
   say the npm package was **not** published (the launcher tarball above still
   works without it). Otherwise `npm view @edison-watch/message-mcp version`
   is X.Y.Z.
6. **Demo channel**: the next push to `main` that changes shipped code publishes `vX.Y.(Z+1)-beta.N`.
   Nothing to do now; mention that demo stays on its newest beta until then.

## 6. Report

One short summary: the version, what shipped, each check's result, and that
stable-channel devices running Messages (Local) move to it the first time
message-mcp starts after their launcher's next check (it checks at most every
15 minutes).
