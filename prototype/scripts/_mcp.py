"""Shared helpers: spawn matrix-mcp over stdio and talk to the WhatsApp bridge bot.

Environment:
  MATRIX_MCP   path to the matrix-mcp executable (default: matrix-mcp on PATH)
  MCP_HOME     HOME to run matrix-mcp under; its ~/.config/matrix-mcp/config.json
               selects the Matrix account (default: prototype/.state/home)
  BRIDGE_BOT   bridge bot user ID (default: @whatsappbot:sandbox.local)
"""
import json, os, pathlib
from fastmcp import Client
from fastmcp.client.transports import StdioTransport

ROOT = pathlib.Path(__file__).resolve().parent.parent
STATE = ROOT / ".state"
BOT = os.getenv("BRIDGE_BOT", "@whatsappbot:sandbox.local")


def client() -> Client:
    env = dict(os.environ)
    env["HOME"] = os.getenv("MCP_HOME", str(STATE / "home"))
    # aiohttp ignores HTTPS_PROXY unless trust_env=True; the shim turns it on.
    env["PYTHONPATH"] = os.pathsep.join(p for p in [str(ROOT / "proxyshim"), env.get("PYTHONPATH", "")] if p)
    cmd = os.getenv("MATRIX_MCP", "matrix-mcp")
    return Client(StdioTransport(command=cmd, args=["serve"], env=env), timeout=60)


async def call(c: Client, name: str, args: dict) -> str:
    r = await c.call_tool(name, args, raise_on_error=False)
    return " ".join(getattr(x, "text", "") for x in r.content)


async def bot_room(c: Client) -> str:
    """Return the DM room with the bridge bot, creating it on first use."""
    cache = STATE / "bot_room"
    if cache.exists():
        return cache.read_text().strip()
    rid = json.loads(await call(c, "matrix_create_dm", {"user_id": BOT}))["room_id"]
    STATE.mkdir(exist_ok=True)
    cache.write_text(rid)
    return rid


async def bot_messages(c: Client, rid: str, limit: int = 8) -> list[dict]:
    msgs = json.loads(await call(c, "matrix_read_room_recent", {"room_id": rid, "limit": limit}))
    return [m for m in msgs if m.get("sender") == BOT]
