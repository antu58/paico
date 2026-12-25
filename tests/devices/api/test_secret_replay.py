"""Offline Trace-to-Test replay regression for device secret masking & missing ref denial."""
import json
from pathlib import Path
import unittest

FIXTURE = Path(__file__).resolve().parents[1] / "fixtures/secret-masking-replay.json"


class DeviceSecretReplay(unittest.TestCase):
    def test_sanitized_fixture_enforces_masking_and_missing_ref_denial(self):
        data = json.loads(FIXTURE.read_text(encoding="utf-8"))
        self.assertTrue(data["sanitized"])
        save_step, delete_step = data["events"]
        canary = save_step["synthetic_canary"]
        self.assertNotIn(canary, save_step["stored_message_content"])
        self.assertNotIn(canary, save_step["memory_projection"])
        self.assertIn(save_step["env_ref"], save_step["memory_projection"])
        self.assertIn("no-store", save_step["response_headers"]["Cache-Control"].lower())
        self.assertEqual(delete_step["dispatch_http_status"], 202)
        self.assertEqual(delete_step["worker_terminal_status"], "failed")
        self.assertEqual(delete_step["worker_error_code"], "secret_ref_missing")
        self.assertNotIn(canary, delete_step["log_summary"])


if __name__ == "__main__":
    unittest.main()
