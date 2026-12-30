import asyncio, sys, json, os
from fastmcp import Client
from fastmcp.client.transports import StdioTransport
def out(*a): print(*a, flush=True)
async def call(c, name, args):
    r = await c.call_tool(name, args, raise_on_error=False)
    t = r.content[0].text
    out(f"$ {name} {json.dumps(args, ensure_ascii=False)}\n  -> {t}")
    return t
async def main():
    binary, data = sys.argv[1:3]
    async with Client(StdioTransport(command=binary, args=["--data-dir", data], env=dict(os.environ)), timeout=120) as c:
        await asyncio.sleep(8)
        await call(c, "accounts_list", {})
        for i in range(200):  # up to ~10 min for an incoming message
            r = await c.call_tool("whatsapp_chats", {"limit": 5}, raise_on_error=False)
            t = r.content[0].text
            if t.startswith("["):
                break
            if i % 10 == 0: out(f'waiting for a chat... {i*3}s')
            await asyncio.sleep(3)
        else:
            out("no chats arrived"); return
        chats = json.loads(await call(c, "whatsapp_chats", {"limit": 5}))
        chat = chats[0]["chat_id"]
        msgs = json.loads(await call(c, "whatsapp_read", {"chat_id": chat, "limit": 5}))
        last = msgs[-1]["message_id"]
        await call(c, "whatsapp_send", {"chat_id": chat, "reply_to": last, "text": "Hi from message-mcp 👋 (single binary, no Matrix)"})
        await call(c, "whatsapp_react", {"message_id": last, "emoji": "👍"})
        await asyncio.sleep(3)
        await call(c, "whatsapp_read", {"chat_id": chat, "limit": 5})
asyncio.run(main())
