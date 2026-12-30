import asyncio, sys, json, time, os
from fastmcp import Client
from fastmcp.client.transports import StdioTransport
def out(*a): print(*a, flush=True)
async def main():
    binary, data, phone = sys.argv[1:4]
    async with Client(StdioTransport(command=binary, args=["--data-dir", data], env=dict(os.environ)), timeout=120) as c:
        r = json.loads((await c.call_tool("login_start", {"network": "whatsapp", "flow": "phone"})).content[0].text)
        out("start ->", json.dumps(r))
        field = r["fields"][0]["id"]
        r = json.loads((await c.call_tool("login_submit", {"values": {field: phone}})).content[0].text)
        out("submit ->", json.dumps(r))
        for _ in range(100):  # ~5 minutes for the user to type the code
            await asyncio.sleep(3)
            s = json.loads((await c.call_tool("login_status", {})).content[0].text)
            if s.get("status") != "waiting_for_user":
                out("status ->", json.dumps(s)); break
        if s.get("status") != "complete":
            sys.exit("login did not complete")
        await asyncio.sleep(20)  # let the first sync settle
        out("accounts ->", (await c.call_tool("accounts_list", {})).content[0].text)
        out("chats ->", (await c.call_tool("whatsapp_chats", {"limit": 5})).content[0].text)
asyncio.run(main())
