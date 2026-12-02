// Better Auth configured as the OAuth 2.1 authorization server for one
// remote message-mcp. It signs JWT access tokens whose audience is the MCP
// URL, which is exactly what message-mcp's resource server checks.
import path from "node:path";
import Database from "better-sqlite3";
import { betterAuth } from "better-auth";
import { jwt } from "better-auth/plugins";
import { oauthProvider } from "@better-auth/oauth-provider";
import { cimd } from "@better-auth/cimd";
import { fetchClientMetadataResource } from "@better-auth/cimd/node";

export type Settings = {
  baseURL: string; // public origin of this service, https://auth.example.com
  secret: string;
  mcpResource: string; // https://mcp.example.com/mcp
  dataDir: string;
};

export function settingsFromEnv(env = process.env): Settings {
  const need = (k: string) => {
    const v = env[k]?.trim();
    if (!v) throw new Error(`${k} is required`);
    return v;
  };
  const s: Settings = {
    baseURL: need("AUTH_URL").replace(/\/+$/, ""),
    secret: need("BETTER_AUTH_SECRET"),
    mcpResource: need("MCP_RESOURCE"),
    dataDir: env.DATA_DIR?.trim() || "/data",
  };
  if (s.secret.length < 32) throw new Error("BETTER_AUTH_SECRET must be at least 32 characters (openssl rand -base64 32)");
  for (const [k, v] of [["AUTH_URL", s.baseURL], ["MCP_RESOURCE", s.mcpResource]]) {
    const u = new URL(v);
    if (u.protocol !== "https:" && !(env.AUTH_ALLOW_HTTP === "1" && u.hostname === "localhost")) {
      throw new Error(`${k} must be https`);
    }
  }
  return s;
}

export function makeAuth(s: Settings) {
  return betterAuth({
    baseURL: s.baseURL,
    basePath: "/api/auth",
    secret: s.secret,
    database: new Database(path.join(s.dataDir, "auth.db")),
    // One owner, created at boot (see seed.ts). Sign-up is closed at the
    // router, so nobody else can make an account.
    emailAndPassword: { enabled: true, minPasswordLength: 12 },
    // Sessions back the OAuth consent flow only; keep them short.
    session: { expiresIn: 60 * 60 * 24 * 7, updateAge: 60 * 60 * 24 },
    // Rate limits key on X-Real-IP, which Railway's edge sets; the leftmost
    // X-Forwarded-For entry is client-controlled, so it is not trusted.
    advanced: { ipAddress: { ipAddressHeaders: ["x-real-ip"] } },
    rateLimit: { enabled: true, window: 60, max: 60, customRules: { "/sign-in/email": { window: 300, max: 10 } } },
    plugins: [
      jwt({
        jwks: { keyPairConfig: { alg: "ES256" } },
        // No session JWTs in headers: the only JWTs we hand out are OAuth
        // access tokens, audience-bound to the MCP URL.
        disableSettingJwtHeader: true,
      }),
      oauthProvider({
        loginPage: "/login",
        consentPage: "/consent",
        resources: [{ identifier: s.mcpResource, name: "message-mcp", accessTokenTtl: 60 * 60 }],
        // MCP clients (Claude, ChatGPT, Cursor, ...) register themselves.
        allowDynamicClientRegistration: true,
        allowUnauthenticatedClientRegistration: true,
        clientRegistrationDefaultResources: [s.mcpResource],
        clientRegistrationRequirePKCE: true,
        // Desktop/CLI clients (Claude Code, Cursor) register loopback
        // redirects without saying application_type; treat those as native.
        clientRegistrationDefaultApplicationType: "infer",
        grantTypes: ["authorization_code", "refresh_token"],
      }),
      // Clients that identify themselves by a metadata URL instead of DCR.
      cimd({ fetchClientMetadataResource }),
    ],
  });
}

export type Auth = ReturnType<typeof makeAuth>;
