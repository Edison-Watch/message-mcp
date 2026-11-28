"""Link WhatsApp with an 8-character pairing code (no QR race).

  python scripts/login_phone.py +447700900123

Then on the phone: WhatsApp > Settings > Linked devices > Link a device >
"Link with phone number instead", and type the code printed here.
"""
import asyncio, re, sys
from _mcp import client, call, bot_room, bot_messages

CODE = re.compile(r"\b[A-Z0-9]{4}-[A-Z0-9]{4}\b")


async def main(number: str):
    async with client() as c:
        rid = await bot_room(c)
        await call(c, "matrix_send_message", {"room_id": rid, "body": "cancel"})
        await asyncio.sleep(2)
        await call(c, "matrix_send_message", {"room_id": rid, "body": "login phone"})
        await asyncio.sleep(4)
        await call(c, "matrix_send_message", {"room_id": rid, "body": number})
        for _ in range(15):
            await asyncio.sleep(2)
            for m in await bot_messages(c, rid):
                if (hit := CODE.search(m.get("body", ""))):
                    print(f"Pairing code: {hit.group(0)}")
                    return
        print("No pairing code yet; check the bridge log.")


if __name__ == "__main__":
    if len(sys.argv) != 2 or not sys.argv[1].startswith("+"):
        sys.exit(__doc__)
    asyncio.run(main(sys.argv[1]))
