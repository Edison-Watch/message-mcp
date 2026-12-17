#!/usr/bin/env node
// Launcher for message-mcp. On first run it downloads the native binary for
// this platform from the matching GitHub release, verifies its SHA-256
// against the release's checksums.txt, caches it, then runs it with stdio
// passed straight through (MCP over stdio). Everything this launcher prints
// goes to stderr so stdout stays a clean MCP channel.
//
// MESSAGE_MCP_VARIANT=lite picks the build without Telegram and LINE (about half the size).
"use strict";
const fs = require("fs");
const os = require("os");
const path = require("path");
const crypto = require("crypto");
const { spawn, spawnSync } = require("child_process");
const { version } = require("../package.json");

const PLATFORMS = { darwin: "darwin", linux: "linux", win32: "windows" };
const ARCHES = { x64: "amd64", arm64: "arm64" };
// What releases build for now (.github/workflows/build.yml). Add a platform
// here when its build is back.
const RELEASED = new Set(["linux-amd64"]);

function fail(msg) {
  process.stderr.write(`message-mcp: ${msg}\n`);
  process.exit(1);
}

function cacheRoot() {
  if (process.env.MESSAGE_MCP_CACHE) return process.env.MESSAGE_MCP_CACHE;
  if (process.platform === "win32") return path.join(process.env.LOCALAPPDATA || os.homedir(), "message-mcp", "cache");
  return path.join(process.env.XDG_CACHE_HOME || path.join(os.homedir(), ".cache"), "message-mcp");
}

async function download(url) {
  const res = await fetch(url, { redirect: "follow" });
  if (!res.ok) throw new Error(`GET ${url}: HTTP ${res.status}`);
  return Buffer.from(await res.arrayBuffer());
}

async function ensureBinary() {
  const goos = PLATFORMS[process.platform];
  const goarch = ARCHES[process.arch];
  if (!goos || !goarch || !RELEASED.has(`${goos}-${goarch}`)) {
    fail(`no prebuilt binary for ${process.platform}/${process.arch}: releases are built for Linux x86-64 only. ` +
      "Build from source: https://github.com/Edison-Watch/message-mcp/blob/main/docs/BUILDING.md");
  }
  const variant = (process.env.MESSAGE_MCP_VARIANT || "full").toLowerCase();
  if (variant !== "full" && variant !== "lite") fail(`MESSAGE_MCP_VARIANT must be "full" or "lite", not "${variant}"`);
  const prefix = variant === "lite" ? "message-mcp-lite" : "message-mcp";
  const exe = goos === "windows" ? "message-mcp.exe" : "message-mcp";
  const dir = path.join(cacheRoot(), version, `${variant}-${goos}-${goarch}`);
  const bin = path.join(dir, exe);
  if (fs.existsSync(bin)) return bin;

  const asset = `${prefix}-${goos}-${goarch}${goos === "windows" ? ".zip" : ".tar.gz"}`;
  const base = process.env.MESSAGE_MCP_DOWNLOAD_BASE ||
    `https://github.com/Edison-Watch/message-mcp/releases/download/v${version}`;
  process.stderr.write(`message-mcp: downloading ${asset} (v${version}) ...\n`);

  const sums = (await download(`${base}/checksums.txt`)).toString("utf8");
  const line = sums.split("\n").find((l) => l.trim().endsWith(`  ${asset}`) || l.trim().split(/\s+/)[1] === asset);
  if (!line) fail(`checksums.txt has no entry for ${asset}`);
  const want = line.trim().split(/\s+/)[0].toLowerCase();
  const data = await download(`${base}/${asset}`);
  const got = crypto.createHash("sha256").update(data).digest("hex");
  if (got !== want) fail(`checksum mismatch for ${asset}: expected ${want}, got ${got}`);

  // Extract into a temp dir, then move into place so a half-written cache never runs.
  fs.mkdirSync(path.dirname(dir), { recursive: true });
  const tmp = fs.mkdtempSync(path.join(path.dirname(dir), ".tmp-"));
  const archive = path.join(tmp, asset);
  fs.writeFileSync(archive, data);
  // bsdtar ships with macOS, Linux distros and Windows 10+, and reads both .tar.gz and .zip.
  const tar = spawnSync("tar", ["-xf", archive, "-C", tmp], { stdio: ["ignore", "ignore", "inherit"] });
  if (tar.status !== 0) fail(`could not extract ${asset} (is tar installed?)`);
  fs.rmSync(archive);
  if (!fs.existsSync(path.join(tmp, exe))) fail(`${asset} did not contain ${exe}`);
  if (goos !== "windows") fs.chmodSync(path.join(tmp, exe), 0o755);
  try {
    fs.renameSync(tmp, dir);
  } catch (e) {
    fs.rmSync(tmp, { recursive: true, force: true }); // another process won the race
    if (!fs.existsSync(bin)) throw e;
  }
  return bin;
}

ensureBinary()
  .then((bin) => {
    const child = spawn(bin, process.argv.slice(2), { stdio: "inherit" });
    for (const sig of ["SIGINT", "SIGTERM", "SIGHUP"]) {
      process.on(sig, () => child.kill(sig));
    }
    child.on("exit", (code, signal) => {
      if (signal) process.kill(process.pid, signal);
      else process.exit(code ?? 1);
    });
  })
  .catch((err) => fail(err.message));
