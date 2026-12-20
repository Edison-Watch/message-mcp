// Tests for the launcher against a local fake of GitHub's release pages.
// Run: node --test npm/test/launcher.test.js
"use strict";
const test = require("node:test");
const assert = require("node:assert");
const fs = require("fs");
const os = require("os");
const path = require("path");
const http = require("http");
const crypto = require("crypto");
const { spawn, execFileSync } = require("child_process");

const LAUNCHER = path.join(__dirname, "..", "bin", "message-mcp.js");
const GOOS = { darwin: "darwin", linux: "linux" }[process.platform];
const GOARCH = { x64: "amd64", arm64: "arm64" }[process.arch];
const ASSET = `message-mcp-${GOOS}-${GOARCH}.tar.gz`;
const skip = !GOOS || !GOARCH ? "the fake builds are shell scripts: macOS and Linux only" : false;

// A fake release server. `latest` answers the /latest redirect (null: no
// redirect, like an outage); `releases` maps a version to its assets, and the
// release feed lists them all (`feedDown`: the feed fails).
function fakeGitHub(t) {
  const work = fs.mkdtempSync(path.join(os.tmpdir(), "mm-launcher-"));
  t.after(() => fs.rmSync(work, { recursive: true, force: true }));
  const state = { latest: null, releases: {}, hits: [], feedDown: false };
  // A release whose build prints its version and arguments.
  state.publish = (version, { corrupt = false, asset = ASSET } = {}) => {
    const dir = path.join(work, `build-${version}`);
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, "message-mcp"), `#!/bin/sh\necho "message-mcp ${version} $*"\n`, { mode: 0o755 });
    const tgz = path.join(work, `${version}-${asset}`);
    execFileSync("tar", ["-czf", tgz, "-C", dir, "message-mcp"]);
    const data = fs.readFileSync(tgz);
    const sum = crypto.createHash("sha256").update(corrupt ? "not it" : data).digest("hex");
    state.releases[version] = { [asset]: data, "checksums.txt": Buffer.from(`${sum}  ${asset}\n`) };
  };
  const server = http.createServer((req, res) => {
    state.hits.push(req.url);
    if (req.url === "/releases/latest") {
      if (!state.latest) return res.writeHead(500).end();
      res.writeHead(302, { location: `http://${req.headers.host}/releases/tag/v${state.latest}` });
      return res.end();
    }
    if (req.url === "/releases.atom") {
      if (state.feedDown) return res.writeHead(500).end();
      const base = `http://${req.headers.host}/releases/tag/v`;
      const entries = Object.keys(state.releases).map((v) => `<entry><link rel="alternate" type="text/html" href="${base}${v}"/></entry>`);
      return res.writeHead(200).end(`<?xml version="1.0"?><feed>${entries.join("")}</feed>`);
    }
    const m = req.url.match(/^\/releases\/download\/v([^/]+)\/(.+)$/);
    const body = m && state.releases[m[1]] && state.releases[m[1]][m[2]];
    if (!body) return res.writeHead(404).end();
    res.writeHead(200).end(body);
  });
  return new Promise((resolve) =>
    server.listen(0, "127.0.0.1", () => {
      t.after(() => server.close());
      state.url = `http://127.0.0.1:${server.address().port}/releases`;
      state.cache = path.join(work, "cache");
      resolve(state);
    }),
  );
}

function run(gh, env = {}, args = ["--probe"]) {
  return new Promise((resolve) => {
    const child = spawn(process.execPath, [LAUNCHER, ...args], {
      env: {
        PATH: process.env.PATH,
        HOME: process.env.HOME,
        MESSAGE_MCP_RELEASES_URL: gh.url,
        MESSAGE_MCP_CACHE: gh.cache,
        ...env,
      },
    });
    let stdout = "";
    let stderr = "";
    child.stdout.on("data", (d) => (stdout += d));
    child.stderr.on("data", (d) => (stderr += d));
    // "close", not "exit": it waits for stdout and stderr to drain.
    child.on("close", (code) => resolve({ code, stdout: stdout.trim(), stderr }));
  });
}

// Make every channel's last check old enough that the next start asks GitHub again.
function expireLatest(gh) {
  for (const n of fs.readdirSync(gh.cache).filter((n) => /^latest-.*\.json$/.test(n))) {
    const f = path.join(gh.cache, n);
    const j = JSON.parse(fs.readFileSync(f, "utf8"));
    fs.writeFileSync(f, JSON.stringify({ ...j, checked: 0 }));
  }
}

const cachedVersions = (gh) => fs.readdirSync(gh.cache).filter((n) => /^\d/.test(n)).sort();

test("runs the latest release, passing arguments and keeping stdout clean", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.1.0");
  gh.latest = "9.1.0";
  const r = await run(gh);
  assert.strictEqual(r.code, 0, r.stderr);
  assert.strictEqual(r.stdout, "message-mcp 9.1.0 --probe");
  assert.match(r.stderr, /downloading .* \(v9\.1\.0\)/);
});

test("a new release is picked up once the last check is stale, and old ones are pruned", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  for (const v of ["9.1.0", "9.2.0", "9.10.0"]) {
    gh.publish(v);
    gh.latest = v;
    if (v !== "9.1.0") expireLatest(gh);
    const r = await run(gh);
    assert.strictEqual(r.stdout, `message-mcp ${v} --probe`, r.stderr);
  }
  // 9.10.0 sorts above 9.2.0 (numeric, not text); 9.1.0 is pruned.
  assert.deepStrictEqual(cachedVersions(gh), ["9.10.0", "9.2.0"]);
});

test("within 15 minutes of a check it does not ask GitHub again", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.1.0");
  gh.latest = "9.1.0";
  await run(gh);
  gh.publish("9.2.0");
  gh.latest = "9.2.0";
  const before = gh.hits.length;
  const r = await run(gh);
  assert.strictEqual(r.stdout, "message-mcp 9.1.0 --probe");
  assert.strictEqual(gh.hits.length, before, "no request while the check is fresh");
});

test("GitHub unreachable: runs the release it last found", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.1.0");
  gh.latest = "9.1.0";
  await run(gh);
  expireLatest(gh);
  gh.latest = null;
  const r = await run(gh);
  assert.strictEqual(r.code, 0, r.stderr);
  assert.strictEqual(r.stdout, "message-mcp 9.1.0 --probe");
  assert.match(r.stderr, /could not check for the latest stable release/);
});

test("a new release that cannot be fetched does not take down the cached one", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.1.0");
  gh.latest = "9.1.0";
  await run(gh);
  for (const [v, opts, why] of [
    ["9.2.0", { asset: "message-mcp-plan9-amd64.tar.gz" }, /has no full build for/],
    ["9.3.0", { corrupt: true }, /checksum mismatch/],
  ]) {
    gh.publish(v, opts);
    gh.latest = v;
    expireLatest(gh);
    const r = await run(gh);
    assert.strictEqual(r.code, 0, r.stderr);
    assert.strictEqual(r.stdout, "message-mcp 9.1.0 --probe");
    assert.match(r.stderr, why);
    assert.match(r.stderr, /running cached v9\.1\.0/);
  }
});

test("a bad download with nothing cached fails, and runs nothing", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.1.0", { corrupt: true });
  gh.latest = "9.1.0";
  const r = await run(gh);
  assert.strictEqual(r.code, 1);
  assert.strictEqual(r.stdout, "");
  assert.match(r.stderr, /checksum mismatch/);
  assert.deepStrictEqual(cachedVersions(gh), []);
});

test("MESSAGE_MCP_VERSION pins a version and skips the latest check", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.1.0");
  gh.publish("9.2.0");
  gh.latest = "9.2.0";
  const r = await run(gh, { MESSAGE_MCP_VERSION: "v9.1.0" });
  assert.strictEqual(r.stdout, "message-mcp 9.1.0 --probe", r.stderr);
  assert.ok(!gh.hits.includes("/releases/latest"));
  const viaLink = await run(gh, {}, ["--pin=9.1.0", "--probe"]);
  assert.strictEqual(viaLink.stdout, "message-mcp 9.1.0 --probe", viaLink.stderr);
  const bad = await run(gh, { MESSAGE_MCP_VERSION: "../9.1.0" });
  assert.strictEqual(bad.code, 1);
  assert.match(bad.stderr, /must be a release version/);
});

test("a redirect that is not a plain version is not used as a path", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.1.0");
  gh.latest = "9.1.0";
  await run(gh);
  expireLatest(gh);
  gh.latest = "..%2F..%2Fescape";
  const r = await run(gh);
  assert.strictEqual(r.stdout, "message-mcp 9.1.0 --probe", r.stderr);
  assert.match(r.stderr, /no release version in the redirect/);
});

test("--channel=demo runs the newest demo build, not newer stables, and is not passed on", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  for (const v of ["9.1.0", "9.2.0-beta.9", "9.2.0-beta.10", "9.2.0-rc.1", "9.3.0"]) gh.publish(v);
  gh.latest = "9.3.0";
  const demo = await run(gh, {}, ["--channel=demo", "--probe", "--channel=kept"]);
  assert.strictEqual(demo.code, 0, demo.stderr);
  // beta.10 above beta.9 (numeric), an -rc is not the demo lineage, and the
  // stable 9.3.0 does not cross over. Arguments after the first of
  // message-mcp's own are message-mcp's, even one that looks like ours.
  assert.strictEqual(demo.stdout, "message-mcp 9.2.0-beta.10 --probe --channel=kept");
  const stable = await run(gh, {}, ["--channel", "stable", "--probe"]);
  assert.strictEqual(stable.stdout, "message-mcp 9.3.0 --probe", stable.stderr);
  // Each channel keeps its own builds when the other one prunes.
  gh.publish("9.4.0");
  gh.publish("9.5.0");
  for (const v of ["9.4.0", "9.5.0"]) {
    gh.latest = v;
    expireLatest(gh);
    await run(gh);
  }
  assert.deepStrictEqual(cachedVersions(gh), ["9.2.0-beta.10", "9.4.0", "9.5.0"]);
});

test("demo with no demo build yet runs stable, then moves to the first one", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.1.0");
  gh.latest = "9.1.0";
  const before = await run(gh, {}, ["--channel=demo", "--probe"]);
  assert.strictEqual(before.stdout, "message-mcp 9.1.0 --probe", before.stderr);
  gh.publish("9.1.1-beta.1");
  expireLatest(gh);
  const after = await run(gh, {}, ["--channel=demo", "--probe"]);
  assert.strictEqual(after.stdout, "message-mcp 9.1.1-beta.1 --probe", after.stderr);
});

test("channels keep separate last checks; the device's env overrides the link", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.1.0");
  gh.publish("9.2.0-beta.1");
  gh.latest = "9.1.0";
  assert.strictEqual((await run(gh)).stdout, "message-mcp 9.1.0 --probe");
  // A fresh stable answer does not stand in for demo's.
  const demo = await run(gh, {}, ["--channel=demo", "--probe"]);
  assert.strictEqual(demo.stdout, "message-mcp 9.2.0-beta.1 --probe", demo.stderr);
  const forced = await run(gh, { MESSAGE_MCP_CHANNEL: "stable" }, ["--channel=demo", "--probe"]);
  assert.strictEqual(forced.stdout, "message-mcp 9.1.0 --probe", forced.stderr);
  const bad = await run(gh, {}, ["--channel=nightly", "--probe"]);
  assert.strictEqual(bad.code, 1);
  assert.match(bad.stderr, /must be "stable" or "demo"/);
});

test("demo with the feed down runs its last demo build", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.2.0-beta.1");
  gh.publish("9.3.0");
  gh.latest = "9.3.0";
  await run(gh, {}, ["--channel=demo"]);
  await run(gh);
  expireLatest(gh);
  gh.feedDown = true;
  const r = await run(gh, {}, ["--channel=demo", "--probe"]);
  assert.strictEqual(r.stdout, "message-mcp 9.2.0-beta.1 --probe", r.stderr);
  assert.match(r.stderr, /could not check for the latest demo release/);
});

test("stable offline never falls back to a cached demo build", { skip }, async (t) => {
  const gh = await fakeGitHub(t);
  gh.publish("9.2.0-beta.1");
  const demo = await run(gh, {}, ["--channel=demo", "--probe"]);
  assert.strictEqual(demo.stdout, "message-mcp 9.2.0-beta.1 --probe", demo.stderr);
  // No stable release can be found or fetched, and only a demo build is cached.
  gh.feedDown = true;
  const r = await run(gh);
  assert.strictEqual(r.code, 1);
  assert.strictEqual(r.stdout, "");
  assert.match(r.stderr, /could not check for the latest stable release/);
});
