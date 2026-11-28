"""Link WhatsApp by QR code. Writes .state/whatsapp-qr.png and re-renders it each
time the bridge rotates the code (first code ~60s, then ~20s each, ~6 total).

  python scripts/login_qr.py

Have WhatsApp > Settings > Linked devices > Link a device open before running.
"""
import asyncio, re
import qrcode
from _mcp import STATE, client, call, bot_room, bot_messages

LINK = re.compile(r"https://wa\.me/settings/linked_devices#\S+")


async def main():
    out = STATE / "whatsapp-qr.png"
    async with client() as c:
        rid = await bot_room(c)
        await call(c, "matrix_send_message", {"room_id": rid, "body": "cancel"})
        await asyncio.sleep(2)
        await call(c, "matrix_send_message", {"room_id": rid, "body": "login qr"})
        last = None
        for _ in range(90):
            await asyncio.sleep(2)
            msgs = await bot_messages(c, rid)
            bodies = " ".join(m.get("body", "") for m in msgs)
            if "Successfully logged in" in bodies or "Logged in as" in bodies:
                print("Linked.")
                return
            links = LINK.findall(bodies)
            if links and links[0] != last:
                last = links[0]
                qrcode.make(last, box_size=10, border=4).save(out)
                print(f"New QR written to {out}")
        print("Timed out; run again.")


if __name__ == "__main__":
    asyncio.run(main())
