#!/usr/bin/env node
// Launcher for message-mcp. It runs the newest message-mcp release on its
// channel: on start it asks GitHub which release that is (at most every 15
// minutes), downloads the native binary for this platform if it is not cached
// yet, verifies its SHA-256 against that release's checksums.txt, then runs it
// with stdio passed straight through (MCP over stdio). Everything this
// launcher prints goes to stderr so stdout stays a clean MCP channel.
//
// So one launch command (a dashboard's catalog entry, the install scripts)
// keeps every device current: a new release reaches a device the next time
// its daemon starts message-mcp, with no change to the command.
//
// Channels, two separate lineages that never mix:
//   stable (default)  vX.Y.Z, GitHub's "Latest" release
//   demo              vX.Y.Z-beta.N, prereleases built from every push to main;
//                     until the first one exists, demo runs stable
//
// Launcher options, read only before message-mcp's own arguments and not
// passed on to it, so they can sit in the launch command itself:
//   --channel=stable|demo   (env MESSAGE_MCP_CHANNEL overrides it on a device)
//   --pin=X.Y.Z             run exactly this release (env MESSAGE_MCP_VERSION)
// MESSAGE_MCP_VARIANT=lite picks the build without Telegram and LINE (about half the size).
//
// When GitHub cannot be reached it runs the newest binary already cached, and
// failing that the version this launcher was packed with.
"use strict";
const fs = require("fs");
const os = require("os");
const path = require("path");
const crypto = require("crypto");
const { spawn, spawnSync } = require("child_process");
const { version: packedVersion } = require("../package.json");

const PLATFORMS = { darwin: "darwin", linux: "linux", win32: "windows" };
const ARCHES = { x64: "amd64", arm64: "arm64" };
// Builds to try per platform, best first. Windows on ARM runs the amd64 build
// under emulation when a release has no arm64 one.
const ARCH_FALLBACK = { "windows/arm64": ["arm64", "amd64"] };
const RELEASES =
  process.env.MESSAGE_MCP_RELEASES_URL || "https://github.com/Edison-Watch/message-mcp/releases";
const CHANNELS = ["stable", "demo"];
const LATEST_TTL_MS = 15 * 60 * 1000;
const LOOKUP_TIMEOUT_MS = 5000;
// A version taken from GitHub becomes a path segment: allow only a plain
// release version, so no "../" can steer where files are written.
const VERSION_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$/;
const STABLE_RE = /^\d+\.\d+\.\d+$/;
const DEMO_RE = /^\d+\.\d+\.\d+-beta\.\d+$/;

function log(msg) {
  process.stderr.write(`message-mcp: ${msg}\n`);
}

function fail(msg) {
  log(msg);
  process.exit(1);
}

function cacheRoot() {
  if (process.env.MESSAGE_MCP_CACHE) return process.env.MESSAGE_MCP_CACHE;
  if (process.platform === "win32") return path.join(process.env.LOCALAPPDATA || os.homedir(), "message-mcp", "cache");
  return path.join(process.env.XDG_CACHE_HOME || path.join(os.homedir(), ".cache"), "message-mcp");
}

// Split the launcher's own leading options off the arguments.
function parseArgs(argv) {
  const opts = {};
  let i = 0;
  for (; i < argv.length; i++) {
    const m = argv[i].match(/^--(channel|pin)(?:=(.*))?$/);
    if (!m) break;
    let value = m[2];
    if (value === undefined) value = argv[++i];
    if (value === undefined || value === "") fail(`--${m[1]} needs a value`);
    opts[m[1]] = value;
  }
  return { opts, rest: argv.slice(i) };
}

// Compare release versions: major.minor.patch numerically, then a release
// above its prereleases, then prerelease parts (numeric parts as numbers, so
// beta.10 is above beta.9).
function compareVersions(a, b) {
  const [ca, pa = null] = a.split(/-(.*)/s);
  const [cb, pb = null] = b.split(/-(.*)/s);
  const na = ca.split(".").map(Number);
  const nb = cb.split(".").map(Number);
  for (let i = 0; i < 3; i++) if (na[i] !== nb[i]) return na[i] - nb[i];
  if (pa === pb) return 0;
  if (pa === null) return 1;
  if (pb === null) return -1;
  const xa = pa.split(".");
  const xb = pb.split(".");
  for (let i = 0; i < Math.max(xa.length, xb.length); i++) {
    if (xa[i] === undefined) return -1;
    if (xb[i] === undefined) return 1;
    const da = /^\d+$/.test(xa[i]);
    const db = /^\d+$/.test(xb[i]);
    if (da && db && Number(xa[i]) !== Number(xb[i])) return Number(xa[i]) - Number(xb[i]);
    if (da !== db) return da ? -1 : 1;
    if (xa[i] !== xb[i]) return xa[i] < xb[i] ? -1 : 1;
  }
  return 0;
}

const newestFirst = (versions) => [...versions].sort(compareVersions).reverse();
const lineageOf = (v) => (DEMO_RE.test(v) ? "demo" : STABLE_RE.test(v) ? "stable" : null);

function writeFileAtomic(file, text) {
  const tmp = `${file}.${process.pid}.tmp`;
  fs.writeFileSync(tmp, text);
  fs.renameSync(tmp, file);
}

async function download(url) {
  const res = await fetch(url, { redirect: "follow" });
  if (!res.ok) throw new Error(`GET ${url}: HTTP ${res.status}`);
  return Buffer.from(await res.arrayBuffer());
}

async function fetchWithTimeout(url, init) {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), LOOKUP_TIMEOUT_MS);
  try {
    return await fetch(url, { ...init, signal: ctrl.signal });
  } finally {
    clearTimeout(timer);
  }
}

// The stable release: the redirect GitHub answers <releases>/latest with
// (.../releases/tag/vX.Y.Z). A plain web redirect, not the API, so the API's
// per-IP rate limit does not apply. GitHub never points it at a prerelease.
async function lookupStable() {
  const res = await fetchWithTimeout(`${RELEASES}/latest`, { redirect: "manual" });
  const where = res.headers.get("location") || "";
  const m = where.match(/\/tag\/v?([^/?#]+)$/);
  if (!m || !STABLE_RE.test(m[1])) throw new Error(`no release version in the redirect (HTTP ${res.status})`);
  return m[1];
}

// The newest demo release, from the repository's release feed (the newest
// releases, prereleases included; no API rate limit). Null when the feed has
// no demo release.
async function lookupDemo() {
  const res = await fetchWithTimeout(`${RELEASES}.atom`, { redirect: "follow" });
  if (!res.ok) throw new Error(`GET ${RELEASES}.atom: HTTP ${res.status}`);
  const feed = await res.text();
  const tags = [...feed.matchAll(/\/releases\/tag\/v([^"'<>\s/?#]+)/g)].map((m) => m[1]);
  return newestFirst(tags.filter((v) => DEMO_RE.test(v)))[0] || null;
}

// The version to run on this channel. Answers from the channel's cache file
// while it is fresh; otherwise asks GitHub, falling back to the last answer
// when GitHub cannot be reached. Null when there is no answer at all.
async function channelVersion(root, channel) {
  const file = path.join(root, `latest-${channel}.json`);
  let cached = null;
  try {
    cached = JSON.parse(fs.readFileSync(file, "utf8"));
    if (!VERSION_RE.test(cached.version)) cached = null;
  } catch {}
  if (cached && Date.now() - cached.checked < LATEST_TTL_MS) return cached.version;
  try {
    // Demo with no demo release yet runs stable rather than nothing.
    const v = (channel === "demo" && (await lookupDemo())) || (await lookupStable());
    fs.mkdirSync(root, { recursive: true });
    writeFileAtomic(file, JSON.stringify({ version: v, checked: Date.now() }));
    return v;
  } catch (err) {
    log(`could not check for the latest ${channel} release (${err.message})`);
    return cached ? cached.version : null;
  }
}

function binName(goos) {
  return goos === "windows" ? "message-mcp.exe" : "message-mcp";
}

// The cached binary for this version, or null.
function cachedBin(root, version, variant, goos, arches) {
  for (const goarch of arches) {
    const bin = path.join(root, version, `${variant}-${goos}-${goarch}`, binName(goos));
    if (fs.existsSync(bin)) return bin;
  }
  return null;
}

// Cached versions that have a binary for this platform, newest first.
function cachedVersions(root, variant, goos, arches) {
  let names = [];
  try {
    names = fs.readdirSync(root);
  } catch {}
  return newestFirst(names.filter((v) => VERSION_RE.test(v) && cachedBin(root, v, variant, goos, arches)));
}

// The newest cached version to fall back to. Stable never falls back to a
// demo build; demo falls back to stable, as it runs stable before its first
// build exists.
function fallbackVersion(root, channel, variant, goos, arches) {
  const all = cachedVersions(root, variant, goos, arches);
  for (const lineage of channel === "demo" ? ["demo", "stable"] : ["stable"]) {
    const v = all.find((c) => lineageOf(c) === lineage);
    if (v) return v;
  }
  return null;
}

// Download, verify and unpack this version's build into the cache. Returns
// the binary's path.
async function fetchBinary(root, version, variant, goos, arches) {
  const prefix = variant === "lite" ? "message-mcp-lite" : "message-mcp";
  const base = process.env.MESSAGE_MCP_DOWNLOAD_BASE || `${RELEASES}/download/v${version}`;
  const sums = (await download(`${base}/checksums.txt`)).toString("utf8");
  const sumFor = (asset) => {
    const line = sums.split("\n").find((l) => l.trim().split(/\s+/)[1] === asset);
    return line ? line.trim().split(/\s+/)[0].toLowerCase() : null;
  };
  const goarch = arches.find((a) => sumFor(`${prefix}-${goos}-${a}${goos === "windows" ? ".zip" : ".tar.gz"}`));
  if (!goarch) throw new Error(`release v${version} has no ${variant} build for ${goos}/${arches[0]}`);
  const asset = `${prefix}-${goos}-${goarch}${goos === "windows" ? ".zip" : ".tar.gz"}`;
  const want = sumFor(asset);
  log(`downloading ${asset} (v${version}) ...`);
  const data = await download(`${base}/${asset}`);
  const got = crypto.createHash("sha256").update(data).digest("hex");
  if (got !== want) throw new Error(`checksum mismatch for ${asset}: expected ${want}, got ${got}`);

  const exe = binName(goos);
  const dir = path.join(root, version, `${variant}-${goos}-${goarch}`);
  // Extract into a temp dir, then move into place so a half-written cache never runs.
  fs.mkdirSync(path.dirname(dir), { recursive: true });
  const tmp = fs.mkdtempSync(path.join(path.dirname(dir), ".tmp-"));
  try {
    const archive = path.join(tmp, asset);
    fs.writeFileSync(archive, data);
    // bsdtar ships with macOS, Linux distros and Windows 10+, and reads both .tar.gz and .zip.
    const tar = spawnSync("tar", ["-xf", archive, "-C", tmp], { stdio: ["ignore", "ignore", "inherit"] });
    if (tar.status !== 0) throw new Error(`could not extract ${asset} (is tar installed?)`);
    fs.rmSync(archive);
    if (!fs.existsSync(path.join(tmp, exe))) throw new Error(`${asset} did not contain ${exe}`);
    if (goos !== "windows") fs.chmodSync(path.join(tmp, exe), 0o755);
    fs.renameSync(tmp, dir);
  } catch (e) {
    fs.rmSync(tmp, { recursive: true, force: true });
    if (!fs.existsSync(path.join(dir, exe))) throw e; // else another process won the race
  }
  return path.join(dir, exe);
}

// Delete cached versions of this version's lineage older than its two newest:
// the one now running and one to fall back to. The other channel's builds are
// left alone. Best effort: a version still running elsewhere may not be
// deletable on Windows, and stays for next time.
function prune(root, version, variant, goos, arches) {
  const lineage = lineageOf(version);
  const same = cachedVersions(root, variant, goos, arches).filter((v) => lineageOf(v) === lineage);
  for (const v of same.slice(2)) {
    try {
      fs.rmSync(path.join(root, v), { recursive: true, force: true });
    } catch {}
  }
}

async function ensureBinary(opts) {
  const goos = PLATFORMS[process.platform];
  const arch = ARCHES[process.arch];
  if (!goos || !arch) fail(`no prebuilt binary for ${process.platform}/${process.arch}`);
  const arches = ARCH_FALLBACK[`${goos}/${arch}`] || [arch];
  const variant = (process.env.MESSAGE_MCP_VARIANT || "full").toLowerCase();
  if (variant !== "full" && variant !== "lite") fail(`MESSAGE_MCP_VARIANT must be "full" or "lite", not "${variant}"`);
  const channel = (process.env.MESSAGE_MCP_CHANNEL || opts.channel || "stable").toLowerCase();
  if (!CHANNELS.includes(channel)) fail(`the channel must be "stable" or "demo", not "${channel}"`);
  const root = cacheRoot();

  const pin = (process.env.MESSAGE_MCP_VERSION || opts.pin || "").trim().replace(/^v/, "");
  if (pin && pin !== "latest") {
    if (!VERSION_RE.test(pin)) fail(`the pinned version must be a release version like 0.3.0, not "${pin}"`);
    return cachedBin(root, pin, variant, goos, arches) || (await fetchBinary(root, pin, variant, goos, arches));
  }

  const want =
    (await channelVersion(root, channel)) || fallbackVersion(root, channel, variant, goos, arches) || packedVersion;
  const have = cachedBin(root, want, variant, goos, arches);
  if (have) return have;
  try {
    const bin = await fetchBinary(root, want, variant, goos, arches);
    prune(root, want, variant, goos, arches);
    return bin;
  } catch (err) {
    // A release that cannot be fetched (offline, or no build for this
    // platform) must not take down a version that already works here.
    const fallback = fallbackVersion(root, channel, variant, goos, arches);
    if (!fallback) throw err;
    log(`${err.message}; running cached v${fallback}`);
    return cachedBin(root, fallback, variant, goos, arches);
  }
}

const { opts, rest } = parseArgs(process.argv.slice(2));
ensureBinary(opts)
  .then((bin) => {
    const child = spawn(bin, rest, { stdio: "inherit" });
    for (const sig of ["SIGINT", "SIGTERM", "SIGHUP"]) {
      process.on(sig, () => child.kill(sig));
    }
    child.on("exit", (code, signal) => {
      if (signal) process.kill(process.pid, signal);
      else process.exit(code ?? 1);
    });
  })
  .catch((err) => fail(err.message));
