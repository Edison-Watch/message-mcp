// Boots the real auth server on a temp database and drives it like an MCP
// client would. Run: npm test
import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { spawn, type ChildProcess } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { claims, runFlow } from "./flow.ts";

const port = 40000 + Math.floor(Math.random() * 10000);
const base = `http://localhost:${port}`;
const resource = "https://mcp.example.test/mcp";
const email = "owner@example.test";
const password = "correct-horse-battery";
let proc: ChildProcess;
let dir: string;
let ownerId = "";

before(async () => {
  dir = mkdtempSync(path.join(tmpdir(), "mm-auth-"));
  proc = spawn(process.execPath, [path.join(import.meta.dirname, "../src/server.ts")], {
    env: { ...process.env, AUTH_ALLOW_HTTP: "1", AUTH_URL: base, BETTER_AUTH_SECRET: "test-secret-".repeat(4), MCP_RESOURCE: resource, DATA_DIR: dir, OWNER_EMAIL: email, OWNER_PASSWORD: password, PORT: String(port) },
    stdio: ["ignore", "pipe", "inherit"],
  });
  await new Promise<void>((resolve, reject) => {
    let out = "";
    proc.stdout!.on("data", (d) => {
      out += d;
      const m = out.match(/owner user id: (\S+)/);
      if (m) ownerId = m[1];
      if (out.includes("listening")) resolve();
    });
    proc.on("exit", (c) => reject(new Error("server exited " + c)));
  });
});

after(() => {
  proc?.kill();
  rmSync(dir, { recursive: true, force: true });
});

for (const [name, res] of [["with resource", resource], ["without resource (older clients)", ""]]) {
  test(`full MCP client flow ${name}: JWT bound to the MCP URL`, async () => {
    const out = await runFlow(base, res, email, password);
    const { header, payload } = claims(out.token.access_token);
    assert.equal(header.alg, "ES256");
    assert.ok(payload.aud.includes(resource), "aud must contain the MCP URL");
    assert.equal(payload.sub, ownerId);
    assert.equal(payload.iss, `${base}/api/auth`);
    assert.ok(payload.exp - payload.iat <= 3600);
    assert.ok(claims(out.refreshed.access_token).payload.aud.includes(resource), "refresh keeps the audience");
  });
}

test("metadata is served where RFC 8414 and OIDC clients look", async () => {
  for (const p of ["/.well-known/oauth-authorization-server/api/auth", "/api/auth/.well-known/openid-configuration", "/.well-known/openid-configuration/api/auth"]) {
    const r = await fetch(base + p);
    assert.equal(r.status, 200, p);
    const m = await r.json();
    assert.equal(m.issuer, `${base}/api/auth`);
    assert.ok(m.registration_endpoint && m.jwks_uri);
    assert.ok(m.code_challenge_methods_supported.includes("S256"));
  }
});

test("nobody else can sign up, and session JWTs are not minted", async () => {
  const r = await fetch(base + "/api/auth/sign-up/email", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ email: "intruder@example.test", password: "aaaaaaaaaaaaaaaa", name: "x" }) });
  assert.equal(r.status, 404);
  assert.equal((await fetch(base + "/api/auth/token")).status, 404);
});

test("wrong password is refused", async () => {
  await assert.rejects(runFlow(base, resource, email, "not-the-password!"), /401/);
});

test("a token for another resource is refused", async () => {
  await assert.rejects(runFlow(base, "https://evil.example/mcp", email, password));
});
