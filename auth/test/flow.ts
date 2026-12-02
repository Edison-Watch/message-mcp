// Drives the whole MCP-client OAuth flow against a running auth service, the
// way Claude/ChatGPT do: DCR, PKCE authorize with `resource`, sign-in,
// consent, code exchange, refresh. Returns the access token.
import { createHash, randomBytes } from "node:crypto";

const b64url = (b: Buffer) => b.toString("base64url");

export async function runFlow(base: string, resource: string, email: string, password: string, log = (..._: unknown[]) => {}) {
  const jar = new Map<string, string>();
  const cookieHeader = () => [...jar].map(([k, v]) => `${k}=${v}`).join("; ");
  const remember = (r: Response) => {
    for (const c of r.headers.getSetCookie()) {
      const [kv] = c.split(";");
      const i = kv.indexOf("=");
      jar.set(kv.slice(0, i), kv.slice(i + 1));
    }
  };
  const req = async (url: string, init: RequestInit = {}) => {
    const r = await fetch(url, { redirect: "manual", ...init, headers: { cookie: cookieHeader(), ...(init.headers ?? {}) } });
    remember(r);
    return r;
  };
  const postJSON = async (path: string, body: unknown) => {
    const r = await req(base + path, { method: "POST", headers: { "content-type": "application/json", accept: "application/json", origin: new URL(base).origin }, body: JSON.stringify(body) });
    const data = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(`${path}: ${r.status} ${JSON.stringify(data)}`);
    return data as Record<string, any>;
  };

  const meta = await (await fetch(base + "/.well-known/oauth-authorization-server/api/auth")).json();
  const redirect = "http://127.0.0.1:33418/callback";
  const reg = await (await fetch(meta.registration_endpoint, {
    method: "POST", headers: { "content-type": "application/json" },
    body: JSON.stringify({ client_name: "Flow Test", redirect_uris: [redirect], token_endpoint_auth_method: "none", grant_types: ["authorization_code", "refresh_token"], response_types: ["code"] }),
  })).json();
  if (!reg.client_id) throw new Error("DCR failed: " + JSON.stringify(reg));
  log("registered", reg.client_id);

  const verifier = b64url(randomBytes(32));
  const challenge = b64url(createHash("sha256").update(verifier).digest());
  const state = b64url(randomBytes(8));
  const q = new URLSearchParams({ response_type: "code", client_id: reg.client_id, redirect_uri: redirect, scope: "openid offline_access", state, code_challenge: challenge, code_challenge_method: "S256", ...(resource ? { resource } : {}) });
  let r = await req(`${meta.authorization_endpoint}?${q}`, { headers: { accept: "text/html", "sec-fetch-mode": "navigate" } });
  let loc = r.headers.get("location") ?? "";
  log("authorize ->", r.status, loc.slice(0, 80));
  if (!loc && r.status === 200) { const b = await r.json(); loc = b.url ?? b.redirect_uri ?? ""; if (!loc) throw new Error("authorize: " + JSON.stringify(b)); }
  const loginURL = new URL(loc, base);
  if (loginURL.pathname !== "/login") throw new Error("expected /login, got " + loc);

  let step = await postJSON("/api/auth/sign-in/email", { email, password, oauth_query: loginURL.search.slice(1) });
  let next = new URL(step.url, base);
  log("sign-in ->", next.pathname);
  if (next.pathname === "/consent") {
    step = await postJSON("/api/auth/oauth2/consent", { accept: true, oauth_query: next.search.slice(1) });
    next = new URL(step.url, base);
    log("consent ->", next.origin + next.pathname);
  }
  if (next.origin + next.pathname !== redirect) throw new Error("did not reach redirect_uri: " + next);
  if (next.searchParams.get("state") !== state) throw new Error("state mismatch");
  const code = next.searchParams.get("code")!;

  const tok = await (await fetch(meta.token_endpoint, {
    method: "POST", headers: { "content-type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({ grant_type: "authorization_code", code, redirect_uri: redirect, client_id: reg.client_id, code_verifier: verifier, ...(resource ? { resource } : {}) }),
  })).json();
  if (!tok.access_token) throw new Error("token exchange failed: " + JSON.stringify(tok));
  const refreshed = await (await fetch(meta.token_endpoint, {
    method: "POST", headers: { "content-type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({ grant_type: "refresh_token", refresh_token: tok.refresh_token, client_id: reg.client_id, ...(resource ? { resource } : {}) }),
  })).json();
  return { meta, client: reg, token: tok, refreshed };
}

export function claims(jwt: string) {
  const [h, p] = jwt.split(".");
  return { header: JSON.parse(Buffer.from(h, "base64url").toString()), payload: JSON.parse(Buffer.from(p, "base64url").toString()) };
}

if (import.meta.main) {
  const [base, resource, email, password] = process.argv.slice(2);
  const out = await runFlow(base, resource, email, password, console.log);
  console.log(claims(out.token.access_token), "refresh ok:", !!out.refreshed.access_token);
  console.log("ACCESS_TOKEN=" + out.token.access_token);
}
