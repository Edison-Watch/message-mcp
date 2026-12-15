#!/usr/bin/env python3
"""Drive one account login against a local message-mcp binary, for manual testing.

Usage: scripts/login-smoke.py ./message-mcp linkedin [flow]

It starts the binary over stdio with a throwaway data directory, calls
account_login_start, then prints account_login_status every 3 seconds until
the login completes, fails or asks for typed input. Sign in in the browser
window that opens. It gives up after 16 minutes (a sign-in window lives 15).
The data directory is deleted at the end, and message-mcp deletes the
browser profile it made when it exits, so the test leaves no session on
disk, including after Ctrl-C. message-mcp runs with its own TMPDIR inside
the data directory, so even if it has to be killed before it cleans up, its
sign-in profiles go with that directory, and no other run's are touched.
"""

import json
import os
import shutil
import subprocess
import sys
import tempfile
import time


def main() -> None:
    if len(sys.argv) < 3:
        sys.exit(__doc__)
    binary, network = sys.argv[1], sys.argv[2]
    flow = sys.argv[3] if len(sys.argv) > 3 else ""
    data_dir = tempfile.mkdtemp(prefix="message-mcp-smoke-")
    tmp_dir = os.path.join(data_dir, "tmp")
    os.mkdir(tmp_dir, 0o700)
    proc = subprocess.Popen(
        [binary, "-networks", network, "-data-dir", data_dir],
        # TMPDIR on macOS and Linux; TMP and TEMP on Windows.
        env={**os.environ, "TMPDIR": tmp_dir, "TMP": tmp_dir, "TEMP": tmp_dir},
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        text=True,
        bufsize=1,
    )
    next_id = 0

    def rpc(method: str, params: dict) -> dict:
        nonlocal next_id
        next_id += 1
        try:
            proc.stdin.write(json.dumps({"jsonrpc": "2.0", "id": next_id, "method": method, "params": params}) + "\n")
        except BrokenPipeError:
            sys.exit("message-mcp exited; see its log output above")
        while True:
            line = proc.stdout.readline()
            if not line:
                sys.exit("message-mcp exited; see its log output above")
            msg = json.loads(line)
            if msg.get("id") == next_id:
                return msg

    def tool(name: str, args: dict) -> str:
        res = rpc("tools/call", {"name": name, "arguments": args})
        if "error" in res:
            return json.dumps(res["error"])
        return "\n".join(c.get("text", "") for c in res["result"].get("content", []))

    args = {"network": network}
    if flow:
        args["flow"] = flow
    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "login-smoke", "version": "0"}})
        proc.stdin.write(json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized"}) + "\n")
        out = tool("account_login_start", args)
        print("start:", out, flush=True)
        last = out
        deadline = time.monotonic() + 16 * 60
        # Typed input (no browser window) shows as needs_input or, for the
        # local login form, a login_url.
        typed = lambda o: '"needs_input"' in o or '"login_url"' in o
        while not typed(out) and time.monotonic() < deadline:
            time.sleep(3)
            out = tool("account_login_status", {})
            if out != last:
                print(time.strftime("%H:%M:%S"), out, flush=True)
                last = out
            if '"complete"' in out or '"failed"' in out or "no login in progress" in out:
                break
        if typed(out):
            print("The login fell back to typed input (no browser window). Stopping here.", flush=True)
        print("accounts:", tool("accounts_list", {}), flush=True)
    except KeyboardInterrupt:
        print("Stopped. Waiting for message-mcp to close the browser and delete its profile...", flush=True)
    finally:
        proc.terminate()
        try:
            # message-mcp closes the sign-in browser and deletes its profile
            # on exit; give it time to finish before forcing it.
            proc.wait(timeout=15)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
            # Any sign-in profile it left is in tmp_dir, deleted with data_dir.
        # Show why a login failed before the data directory (and its log) goes.
        try:
            with open(f"{data_dir}/message-mcp.log", encoding="utf-8", errors="replace") as log:
                problems = [line.rstrip() for line in log if '"level":"warn"' in line or '"level":"error"' in line]
            if problems:
                print("message-mcp warnings and errors:", *problems[-20:], sep="\n", flush=True)
        except OSError:
            pass
        shutil.rmtree(data_dir, ignore_errors=True)


if __name__ == "__main__":
    main()
