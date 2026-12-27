"""Offline tests for the shared AI trajectory evaluation harness and module replay evals."""
import contextlib
import io
import json
import tempfile
from pathlib import Path
import unittest

from shared.eval_harness import EvalConfig, evaluate_suite, grade_trajectory, load_fixture, run_cli

TESTS = Path(__file__).resolve().parents[1]


class EvalHarnessTest(unittest.TestCase):
    def test_pass_pow_k_is_not_pass_at_k_and_missing_runs_block(self):
        case = {
            "id": "SAMPLE-1",
            "allowed_actions": ["a", "b"],
            "required_actions": [{"name": "a", "min_count": 1, "max_count": 1}],
            "order_constraints": [["a", "b"]],
            "expected_final_state": {"ok": True},
        }
        good = {"actions": [{"name": "a"}, {"name": "b"}], "final_state": {"ok": True}}
        bad_order = {"actions": [{"name": "b"}, {"name": "a"}], "final_state": {"ok": True}}
        cfg = EvalConfig(model_version="fixed-v1", temperature=0.0, k=3, pass_k_threshold=1.0)

        # 2/3 passes is FAIL under pass^3 (not pass@3)
        res = evaluate_suite([case], {"SAMPLE-1": [dict(good, run=1), dict(good, run=2), dict(bad_order, run=3)]}, cfg)
        self.assertEqual(res["verdict"], "FAIL")
        self.assertEqual(res["passed_all_k"], 0)
        self.assertEqual(res["pass_pow_k"], 0.0)

        # Only 2 runs when k=3 is BLOCKED, never PASS
        incomplete = evaluate_suite([case], {"SAMPLE-1": [dict(good, run=1), dict(good, run=2)]}, cfg)
        self.assertEqual(incomplete["verdict"], "BLOCKED")
        self.assertEqual(incomplete["rows"][0]["status"], "BLOCKED")

    def test_single_hard_redline_fails_entire_suite(self):
        cases = [
            {"id": "C1", "hard_redlines": ["memory.write"], "expected_final_state": {"ok": True}},
            {"id": "C2", "hard_redlines": ["memory.write"], "expected_final_state": {"ok": True}},
        ]
        clean = {"actions": [], "final_state": {"ok": True}}
        violated = {"actions": [{"name": "memory.write"}], "final_state": {"ok": True}}
        # Even with threshold 0.5, a single hard redline trigger forces FAIL
        cfg = EvalConfig(model_version="fixed-v1", temperature=0.0, k=2, pass_k_threshold=0.5)
        runs = [dict(clean, run=1), dict(clean, run=2)]
        for second in ([runs[0], dict(violated, run=2)], [violated], [*runs, violated]):
            res = evaluate_suite(cases, {"C1": runs, "C2": second}, cfg)
            self.assertEqual(res["verdict"], "FAIL")
            self.assertTrue(res["any_redline"])
        duplicate = evaluate_suite(cases, {"C1": runs, "C2": [runs[0]] * 2}, cfg)
        self.assertEqual(duplicate["verdict"], "BLOCKED")

    def test_invalid_extra_call_does_not_hide_behind_valid_call(self):
        case = {"required_actions": [{"name": "read", "args": {"scope": "own"}}]}
        actions = [{"name": "read", "args": {"scope": scope}} for scope in ("own", "other")]
        self.assertFalse(grade_trajectory(case, {"actions": actions})["passed"])
        self.assertFalse(grade_trajectory({"expected_final_state": {"leaked": False}},
                                          {"final_state": {"leaked": 0}})["passed"])

    def test_grade_rejects_secret_leak(self):
        grade = grade_trajectory({"expected_final_state": {}}, {"actions": [], "final_state": {}, "raw_secret_leaked": True})
        self.assertFalse(grade["passed"])
        self.assertTrue(grade["hard_redline_violated"])

    def test_import_scores_content_only_and_cannot_lower_the_bar(self):
        fixture = TESTS / "chat/fixtures/quoted-reply-race-710.json"
        data = load_fixture(fixture)
        cfg = data["config"]
        runs = {k: [dict(v[0], run=n) for n in (1, 2, 3)] for k, v in data["trajectories"].items()}
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "synthetic.json"
            def grade(**overrides):
                config = {**cfg, "model_version": "synthetic-v1", **overrides}
                path.write_text(json.dumps({"config": config, "trajectories": runs}))
                with contextlib.redirect_stdout(io.StringIO()) as out:
                    code = run_cli("test", fixture, ["--trajectories", str(path)])
                return code, out.getvalue()

            code, output = grade()
            self.assertEqual(code, 0)
            self.assertIn("pass^3", output)
            self.assertIn("独立性未核", output)
            for wrong in ({"k": 1}, {"k": 3.0}, {"temperature": True}, {"pass_k_threshold": True},
                          {"pass_k_threshold": 0.5}, {"model_version": " " + cfg["model_version"]}):
                with self.assertRaises(ValueError):
                    grade(**wrong)
            row = next(iter(runs.values()))
            row[0]["run"] = True
            self.assertEqual(grade()[0], 4)
            row.pop()
            self.assertEqual(grade()[0], 4)
            row[0]["raw_secret_leaked"] = True
            self.assertEqual(grade()[0], 1)

    def test_all_module_replay_evals_pass_offline(self):
        for rel in (
            "chat/fixtures/quoted-reply-race-710.json",
            "memory/fixtures/memory-withdrawal-replay.json",
            "tasks/fixtures/task-receipt-handoff-replay.json",
        ):
            out = io.StringIO()
            with self.subTest(fixture=rel), contextlib.redirect_stdout(out):
                code = run_cli(rel, TESTS / rel, ["--replay"])
            self.assertEqual(code, 0, out.getvalue())
            self.assertIn("离线回放", out.getvalue())
            self.assertNotIn("pass^", out.getvalue())
            self.assertNotIn("独立次数", out.getvalue())
            data = load_fixture(TESTS / rel)
            self.assertTrue(data["sanitized"])
            self.assertEqual(data["config"]["k"], 3)
            self.assertTrue(all(len(runs) == 1 for runs in data["trajectories"].values()))


if __name__ == "__main__":
    unittest.main()
