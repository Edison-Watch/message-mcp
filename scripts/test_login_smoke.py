"""Regression tests for the stdio login driver. No network or account needed."""

import runpy
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock, call, patch

driver = runpy.run_path(str(Path(__file__).with_name("login-smoke.py")))


class LoginSmokeTest(unittest.TestCase):
    def test_validation_errors_are_actionable_and_private(self):
        def reason(tool, text):
            return driver["tool_error"](tool, {"result": {"isError": True, "content": [{"text": text}]}})

        missing = "the existing flow requires a supported network and a local browser"
        self.assertEqual(reason("account_login_start", missing), missing)
        self.assertIn("accounts_list", reason("chats_list", "unknown login_id on linkedin"))
        details = reason("account_login_start", 'could not start linkedin login (flow "x"): private')
        self.assertIn("networks_list", details)
        self.assertNotIn("private", details)
        self.assertNotIn("private", reason("messages_read", "private message"))

    @patch("builtins.print")
    def test_login_failure_does_not_print_connector_details(self, output):
        with self.assertRaisesRegex(SystemExit, "Login failed"):
            driver["wait_for_login"](Mock(return_value={"status": "failed", "error": "private"}), {})
        output.assert_not_called()

    @patch("builtins.print")
    @patch("time.sleep")
    def test_method_choice_keeps_the_form_alive(self, sleep, _print):
        url = "http://127.0.0.1:12345/test"
        choice = {"status": "needs_input", "login_url": url, "step": "user_input"}
        tool = Mock(side_effect=[
            {"status": "waiting_for_user", "login_url": url},
            choice,
            choice,
            {"status": "processing"},
            {"status": "complete", "login_id": "new"},
        ])
        args = {"network": "linkedin"}
        self.assertEqual(driver["wait_for_login"](tool, args), "new")
        self.assertEqual(tool.call_args_list, [call("account_login_start", args)] +
                         [call("account_login_status", {})] * 4)
        self.assertEqual(sleep.call_count, 4)

    @patch("builtins.print")
    def test_terminal_error_or_input_without_form_stops_polling(self, _print):
        for result in ({"status": "failed", "login_url": "expired"}, {"status": "needs_input"}):
            with self.subTest(result=result), self.assertRaises(SystemExit):
                driver["wait_for_login"](Mock(side_effect=[result]), {"network": "linkedin"})


def options(**kwargs):
    defaults = dict(network="linkedin", persist=True, relink=False, login_id=None, flow=None, check_read=True)
    return SimpleNamespace(**{**defaults, **kwargs})


old = {"network": "linkedin", "login_id": "old", "state": "CONNECTED"}
rejected = {"network": "linkedin", "login_id": "new", "state": "BAD_CREDENTIALS"}
connected = dict(rejected, state="CONNECTED")
chat = {"network": "linkedin", "login_id": "new", "login_scope": "exclusive", "chat_id": "example"}


@patch("builtins.print")
class CheckConnectionTest(unittest.TestCase):
    def test_saved_account_read_is_scoped_and_private(self, output):
        tool = Mock(side_effect=[
            [old, connected], [old, connected], [dict(chat, login_scope="shared", chat_id="other"), chat],
            [{"message_id": "1", "text": "private-body", "from": "private-sender"}],
        ])
        driver["run_check"](tool, options(login_id="new"))
        self.assertEqual(tool.call_args_list, [
            call("accounts_list", {}), call("accounts_list", {}),
            call("chats_list", {"network": "linkedin", "login_id": "new", "exclusive_only": True, "limit": 5}),
            call("messages_read", {"chat_id": "example", "limit": 1}),
        ])
        self.assertNotIn("private-", str(output.call_args_list))

    def test_rejected_saved_login_cannot_pass_using_other_login(self, _print):
        tool = Mock(return_value=[old, rejected])
        with self.assertRaisesRegex(SystemExit, "rejected"):
            driver["run_check"](tool, options(login_id="new"))
        self.assertEqual(tool.call_count, 2)

    @patch("time.sleep")
    def test_relink_waits_for_the_new_login(self, sleep, _print):
        tool = Mock(side_effect=[
            {"status": "complete", "login_id": "new"}, [old, rejected], [old, connected],
        ])
        driver["run_check"](tool, options(relink=True, flow="password", check_read=False))
        self.assertEqual(tool.call_args_list[0],
                         call("account_login_start", {"network": "linkedin", "flow": "password"}))
        sleep.assert_called_once()

    def test_unscoped_and_wrong_account_chats_never_read(self, _print):
        for candidate in (dict(chat, login_id="old"), dict(chat, login_scope=None), {"chat_id": "other", "network": "linkedin"}):
            tool = Mock(side_effect=[[connected], [connected], [candidate]])
            with self.subTest(candidate=candidate), self.assertRaisesRegex(SystemExit, "verify"):
                driver["run_check"](tool, options())
            self.assertEqual(tool.call_count, 3)

    def test_ambiguous_saved_logins_or_flow_do_not_start_a_login(self, _print):
        for opts, accounts in ((options(), [old, connected]), (options(flow="cookies"), [old]),
                               (options(login_id="absent"), [old])):
            tool = Mock(return_value=accounts)
            with self.subTest(opts=opts), self.assertRaises(SystemExit):
                driver["run_check"](tool, opts)
            tool.assert_called_once_with("accounts_list", {})

    @patch("time.monotonic", side_effect=[0, 1, 181])
    @patch("time.sleep")
    def test_empty_inbox_times_out(self, sleep, _clock, _print):
        tool = Mock(side_effect=[[connected], [connected], []])
        with self.assertRaisesRegex(SystemExit, "no readable account-specific message"):
            driver["run_check"](tool, options())
        sleep.assert_called_once()


if __name__ == "__main__":
    unittest.main()
