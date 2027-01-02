import json
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPTS_DIR = Path(__file__).resolve().parents[1]
if str(SCRIPTS_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPTS_DIR))

import main as agent_manager_main
import runtime_state


class TestQuotaAndSessionHistory(unittest.TestCase):
    def test_detect_error_reason_quota_exhausted_across_providers(self):
        samples = [
            "Error: You have exhausted your quota. Try again in 2h.",
            "You've reached your usage limit. Resets at 5pm UTC.",
            "You've hit your weekly limit · resets Jan 2 at 11pm (America/Los_Angeles)",
            "API error: 429 rate_limit_exceeded",
            "Your organization's prepaid balance is insufficient",
        ]
        for sample in samples:
            self.assertEqual(runtime_state.detect_error_reason(sample), "quota_exhausted", sample)

    def test_detect_error_reason_auth_failed(self):
        self.assertEqual(
            runtime_state.detect_error_reason("UNAUTHENTICATED: please sign in"),
            "auth_failed",
        )

    def test_detect_error_reason_scans_tail_only_for_quota(self):
        # Old scrollback mentioning quota must not trigger false positive when tail is idle/clean.
        old_mention = "Earlier report: we fixed quota exceeded alerts.\n"
        clean_tail = "\n".join(f"normal output line {i}" for i in range(40))
        self.assertIsNone(runtime_state.detect_error_reason(old_mention + clean_tail))

    def test_save_provider_session_id_appends_session_history(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo_root = Path(tmp)
            cwd = str(repo_root)
            session_id = "11111111-2222-3333-4444-555555555555"
            agent_manager_main._save_provider_session_id(
                repo_root,
                "claude-code",
                "main",
                session_id=session_id,
                cwd=cwd,
            )
            hist_path = agent_manager_main._session_history_path(repo_root)
            self.assertTrue(hist_path.exists())
            lines = [json.loads(line) for line in hist_path.read_text(encoding="utf-8").splitlines() if line.strip()]
            self.assertEqual(len(lines), 1)
            self.assertEqual(lines[0]["agent_id"], "main")
            self.assertEqual(lines[0]["provider"], "claude-code")
            self.assertEqual(lines[0]["session_id"], session_id)
            self.assertIn(session_id + ".jsonl", lines[0]["transcript_path"])


if __name__ == "__main__":
    unittest.main()
