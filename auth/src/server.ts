import http from "node:http";
import { toNodeHandler } from "better-auth/node";
import { makeAuth, settingsFromEnv } from "./auth.ts";
import { prepare } from "./seed.ts";
import { consentPage, loginPage } from "./pages.ts";

const settings = settingsFromEnv();
const auth = makeAuth(settings);
const ownerId = await prepare(auth);
console.log(`owner user id: ${ownerId}  (set MESSAGE_MCP_ALLOWED_SUBJECTS=${ownerId} on message-mcp)`);

const betterAuth = toNodeHandler(auth);
const securityHeaders = {
  "x-content-type-options": "nosniff",
  "referrer-policy": "no-referrer",
  "x-frame-options": "DENY",
};

// This server guards exactly one resource. MCP clients must send RFC 8707
// `resource`, but some older ones don't, and without it Better Auth issues an
// opaque token message-mcp can't verify. Default it so every client works.
function withResource(params: URLSearchParams) {
  if (!params.has("resource")) params.set("resource", settings.mcpResource);
  return params;
}

async function readBody(req: http.IncomingMessage, limit = 64 << 10) {
  const chunks: Buffer[] = [];
  let size = 0;
  for await (const c of req) {
    size += c.length;
    if (size > limit) throw new Error("body too large");
    chunks.push(c);
  }
  return Buffer.concat(chunks).toString();
}

async function tokenWithResource(req: http.IncomingMessage, res: http.ServerResponse) {
  let body = await readBody(req);
  if ((req.headers["content-type"] ?? "").startsWith("application/x-www-form-urlencoded")) {
    body = withResource(new URLSearchParams(body)).toString();
  }
  const headers = new Headers();
  for (const [k, v] of Object.entries(req.headers)) {
    if (v !== undefined && k !== "content-length") headers.set(k, Array.isArray(v) ? v.join(", ") : v);
  }
  const r = await auth.handler(new Request(settings.baseURL + req.url, { method: "POST", headers, body }));
  const out: Record<string, string | string[]> = {};
  r.headers.forEach((v, k) => { out[k] = v; });
  const cookies = r.headers.getSetCookie();
  if (cookies.length) out["set-cookie"] = cookies;
  res.writeHead(r.status, out);
  res.end(Buffer.from(await r.arrayBuffer()));
}

function send(res: http.ServerResponse, status: number, type: string, body: string, extra: Record<string, string> = {}) {
  res.writeHead(status, { "content-type": type, "cache-control": "no-store", ...securityHeaders, ...extra });
  res.end(body);
}

// Paths that must not be reachable over HTTP: account creation (single
// owner) and the jwt plugin's session-token endpoint (only OAuth access
// tokens should exist).
const closed = [/^\/api\/auth\/sign-up(\/|$)/, /^\/api\/auth\/token$/];

const asMetadata = new Set(["/.well-known/oauth-authorization-server", "/.well-known/oauth-authorization-server/api/auth", "/api/auth/.well-known/oauth-authorization-server"]);
const oidcMetadata = new Set(["/.well-known/openid-configuration", "/.well-known/openid-configuration/api/auth", "/api/auth/.well-known/openid-configuration"]);

const server = http.createServer(async (req, res) => {
  const url = new URL(req.url ?? "/", "http://x");
  const p = url.pathname;
  try {
    if (closed.some((r) => r.test(p))) return send(res, 404, "text/plain", "not found\n");
    if (req.method === "GET" && (asMetadata.has(p) || oidcMetadata.has(p))) {
      const meta = asMetadata.has(p) ? await auth.api.getOAuthServerConfig() : await auth.api.getOpenIdConfig();
      return send(res, 200, "application/json", JSON.stringify(meta), { "access-control-allow-origin": "*", "cache-control": "public, max-age=300" });
    }
    if (req.method === "GET" && p === "/login") return send(res, 200, "text/html; charset=utf-8", loginPage);
    if (req.method === "GET" && p === "/consent") return send(res, 200, "text/html; charset=utf-8", consentPage);
    if (req.method === "GET" && p === "/healthz") return send(res, 200, "text/plain", "ok\n");
    if (p === "/api/auth/oauth2/authorize" && req.method === "GET") {
      req.url = p + "?" + withResource(url.searchParams).toString();
    }
    if (p === "/api/auth/oauth2/token" && req.method === "POST") return await tokenWithResource(req, res);
    if (p.startsWith("/api/auth/")) return betterAuth(req, res);
    return send(res, 404, "text/plain", "not found\n");
  } catch (err) {
    console.error(err);
    if (!res.headersSent) send(res, 500, "text/plain", "internal error\n");
  }
});

const port = Number(process.env.PORT ?? 4000);
server.listen(port, () => console.log(`auth listening on :${port}, issuer ${settings.baseURL}/api/auth`));
for (const sig of ["SIGTERM", "SIGINT"]) process.on(sig, () => server.close(() => process.exit(0)));
