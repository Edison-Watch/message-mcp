import { getMigrations } from "better-auth/db/migration";
import type { Auth } from "./auth.ts";

// Creates the schema, then the single owner account on first boot.
// Returns the owner's user id: that is the `sub` of every access token, and
// what message-mcp's MESSAGE_MCP_ALLOWED_SUBJECTS must contain.
export async function prepare(auth: Auth, env = process.env): Promise<string> {
  const { runMigrations } = await getMigrations(auth.options);
  await runMigrations();
  const ctx = await auth.$context;
  const email = env.OWNER_EMAIL?.trim().toLowerCase();
  if (!email) throw new Error("OWNER_EMAIL is required");
  const existing = await ctx.internalAdapter.findUserByEmail(email);
  if (existing) return existing.user.id;
  const users = await ctx.adapter.count({ model: "user" });
  if (users > 0) throw new Error(`OWNER_EMAIL ${email} does not match the existing owner; refusing to add a second account`);
  const password = env.OWNER_PASSWORD;
  if (!password || password.length < 12) throw new Error("first boot: OWNER_PASSWORD (12+ characters) is required to create the owner");
  const res = await auth.api.signUpEmail({ body: { email, password, name: "Owner" } });
  return res.user.id;
}
