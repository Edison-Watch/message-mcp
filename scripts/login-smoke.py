#!/usr/bin/env python3
"""Drive one account login against a local message-mcp binary, for manual testing.

Usage: scripts/login-smoke.py ./message-mcp linkedin [flow] [--persist] [--check-read]

The default is a throwaway login. --persist uses the binary's normal data
directory and reuses a linked account on later runs. --check-read verifies a
synced message without printing the sender or body. Sending is always disabled.
"""

import argparse
import base64
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time


def wait_for_login(tool, args):
    out = tool("account_login_start", args)
    last = None
    deadline = time.monotonic() + 16 * 60
    while out.get("status") != "complete":
        status = out.get("status")
        if status == "failed":
            sys.exit("Login failed. Check the sign-in page for details.")
        if out != last:
            visible = {key: out[key] for key in ("status", "login_url", "browser_url", "qr_image_path", "code") if key in out}
            print(time.strftime("%H:%M:%S"), json.dumps(visible, indent=2), flush=True)
            last = out
        # A choice (e.g. LinkedIn's verification method) is still actionable
        # on the same page. Exiting here would shut down its HTTP listener.
        form_input = status == "needs_input" and out.get("login_url")
        if not form_input and status not in ("waiting_for_user", "processing"):
            sys.exit("Login did not complete.")
        if time.monotonic() >= deadline:
            sys.exit("Login timed out.")
        time.sleep(3)
        out = tool("account_login_status", {})
    if not out.get("login_id"):
        sys.exit("Login completed without an account ID. Cannot verify the connection.")
    return out["login_id"]


def check_connection(tool, network, login_id, read, *, fresh=False):
    """A completed sign-in can precede CONNECTED and history sync."""
    last = None
    deadline = time.monotonic() + 180
    while time.monotonic() < deadline:
        accounts = tool("accounts_list", {})
        state = next((a["state"] for a in accounts
                      if a["network"] == network and a["login_id"] == login_id), "")
        if state != last:
            print("Account state:", state or "pending", flush=True)
            last = state
        if state == "CONNECTED":
            if not read:
                return
            # Filter before limiting so newer shared rooms cannot hide this login's history.
            chats = tool("chats_list", {"network": network, "login_id": login_id, "exclusive_only": True, "limit": 5})
            for chat in chats:
                # Older binaries ignore the filter. Never open an unverified chat.
                if chat.get("network") != network or chat.get("login_id") != login_id:
                    sys.exit("Cannot verify the chat's account. Rebuild the MCP binary.")
                if chat.get("login_scope") == "shared":
                    # Room membership does not identify which account synced a message.
                    continue
                if chat.get("login_scope") != "exclusive":
                    sys.exit("Cannot verify the chat's history scope. Rebuild the MCP binary.")
                messages = tool("messages_read", {"chat_id": chat["chat_id"], "limit": 1})
                if messages and messages[0].get("message_id") and (messages[0].get("text") or messages[0].get("kind")):
                    print("PASS: listed a chat and read a message.", flush=True)
                    return
        elif state == "BAD_CREDENTIALS" and not fresh:
            sys.exit("The saved login was rejected. Start a fresh login with --relink.")
        time.sleep(2)
    if last == "CONNECTED":
        sys.exit("Connected, but no readable account-specific message was found within three minutes.")
    if last == "BAD_CREDENTIALS":
        sys.exit("The network rejected the new login.")
    sys.exit("Account did not reach CONNECTED within three minutes.")


def run_check(tool, opts):
    network = opts.network
    fresh = not opts.persist or opts.relink
    if not fresh:
        saved = [a["login_id"] for a in tool("accounts_list", {}) if a["network"] == network]
        if opts.login_id and opts.login_id not in saved:
            sys.exit("No matching saved login on this network.")
        if len(saved) > 1 and not opts.login_id:
            sys.exit("Multiple saved accounts. Select one with --login-id from accounts_list.")
        if saved:
            if opts.flow:
                sys.exit("To use an explicit flow with a saved login, pass --relink.")
            login_id = opts.login_id or saved[0]
            print("Checking the saved login.", flush=True)
        else:
            fresh = True
    if fresh:
        args = {"network": network}
        if opts.flow:
            args["flow"] = opts.flow
        login_id = wait_for_login(tool, args)
    check_connection(tool, network, login_id, opts.check_read, fresh=fresh)


def tool_error(name, response):
    """Explain validation failures without echoing private tool or connector output."""
    content = response.get("result", {}).get("content", [])
    reason = content[0].get("text", "") if content else ""
    if name == "account_login_start":
        if reason == "the existing flow requires a supported network and a local browser":
            return reason
        if reason.startswith("unknown network;"):
            return "Unknown network. Check networks_list."
        if reason.startswith("could not start ") and " login (flow " in reason:
            return "Could not start the selected login flow. Check networks_list."
    if name == "chats_list" and reason.startswith(("unknown login_id on ", "login_id requires ")):
        return "Check the network and login ID against accounts_list."
    return f"{name} failed. Check the message-mcp log."


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary")
    parser.add_argument("network")
    parser.add_argument("flow", nargs="?")
    parser.add_argument("--persist", action="store_true", help="use the normal MCP data directory")
    parser.add_argument("--relink", action="store_true", help="start a new login even if an account exists")
    parser.add_argument("--check-read", action="store_true", help="check for one readable message")
    parser.add_argument("--login-id", help="select one saved login from accounts_list")
    opts = parser.parse_args()
    if opts.login_id and (not opts.persist or opts.relink):
        parser.error("--login-id requires --persist without --relink")
    data_dir = tempfile.mkdtemp(prefix="message-mcp-smoke-")
    try:
        run_server(opts, data_dir)
    finally:
        shutil.rmtree(data_dir, ignore_errors=True)


def run_server(opts, data_dir):
    command = [opts.binary, "-networks", opts.network]
    env = dict(os.environ, MESSAGE_MCP_SENDING="off")
    if not opts.persist:
        command.extend(["-data-dir", data_dir])
        # A temporary run never needs to create a permanent Keychain entry.
        env["MESSAGE_MCP_DATA_KEY"] = base64.b64encode(os.urandom(32)).decode()
    proc = subprocess.Popen(
        command, env=env,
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

    def tool(name: str, args: dict):
        res = rpc("tools/call", {"name": name, "arguments": args})
        if "error" in res or res["result"].get("isError"):
            sys.exit(tool_error(name, res))
        text = res["result"]["content"][0]["text"]
        if text.startswith(("No accounts linked.", "No chats yet.", "No messages stored")):
            return []
        return json.loads(text)

    success = False
    try:
        rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "login-smoke", "version": "0"}})
        proc.stdin.write(json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized"}) + "\n")
        run_check(tool, opts)
        success = True
        if opts.persist:
            print("Login saved in the normal MCP data directory.", flush=True)
        else:
            print("Temporary test finished. Use --persist to keep a login.", flush=True)
    except KeyboardInterrupt:
        sys.exit("Stopped. Cleaning up temporary sign-in data. Regular browser tabs stay open.")
    finally:
        try:
            proc.stdin.close()
        except OSError:
            pass
        try:
            # message-mcp closes the sign-in browser and deletes its profile
            # on exit; give it time to finish before forcing it.
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.terminate()
            try:
                proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
        if not success and opts.persist:
            # Never dump unrelated messages or historical entries from a real account.
            print("See message-mcp.log in the server's normal data directory.", file=sys.stderr)
        elif not success:
            try:
                with open(f"{data_dir}/message-mcp.log", encoding="utf-8", errors="replace") as log:
                    count = sum(1 for line in log if '"level":"warn"' in line or '"level":"error"' in line)
                if count:
                    print(f"Temporary server logged {count} warnings or errors. Details withheld for privacy.", file=sys.stderr)
            except OSError:
                pass


if __name__ == "__main__":
    main()
