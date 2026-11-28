"""Accept bridged-chat invites, read the newest WhatsApp chat and reply to it.

  python scripts/roundtrip.py "Hi from the agent"

Uses only matrix-mcp tools, except one /sync call to discover pending invites
(matrix-mcp has no list-invites tool).
"""
import asyncio, json, os, sys, urllib.request, pathlib
from _mcp import STATE, BOT, client, call


def pending_invites() -> list[str]:
    home = pathlib.Path(os.getenv("MCP_HOME", str(STATE / "home")))
    cfg = json.loads((home / ".config/matrix-mcp/config.json").read_text())
    req = urllib.request.Request(
        cfg["homeserver"].rstrip("/") + "/_matrix/client/v3/sync?timeout=0",
        headers={"Authorization": "Bearer " + cfg["access_token"]},
    )
    return list(json.load(urllib.request.urlopen(req))["rooms"].get("invite", {}).keys())


async def main(reply: str):
    async with client() as c:
        for rid in pending_invites():
            print("join", rid, await call(c, "matrix_join_room", {"room_id_or_alias": rid}))
        await asyncio.sleep(3)
        rooms = json.loads(await call(c, "matrix_list_rooms", {}))
        chats = [r for r in rooms if (r.get("name") or "").endswith("(WA)")]
        if not chats:
            sys.exit("No bridged chats yet: send the linked number a WhatsApp message first.")
        rid = chats[0]["room_id"]
        print("chat:", chats[0]["name"])
        msgs = json.loads(await call(c, "matrix_read_room_recent", {"room_id": rid, "limit": 5}))
        for m in reversed(msgs):
            print(f"  {m['sender']}: {m.get('body')}")
        print("sent:", await call(c, "matrix_send_message", {"room_id": rid, "body": reply}))


if __name__ == "__main__":
    asyncio.run(main(" ".join(sys.argv[1:]) or "Hi from the agent"))
