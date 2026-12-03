import json
import random
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from long_session_eval import (
    SCENARIO_BUILDERS,
    count_traces,
    make_tokens,
    summarize_jsonl,
)


class LongSessionEvalTest(unittest.TestCase):
    def test_debug_fix_retest_lifecycle(self):
        tokens = make_tokens(random.Random(1))
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp) / "work"
            bindir = Path(tmp) / "bin"
            work.mkdir()
            bindir.mkdir()
            sc = SCENARIO_BUILDERS["debug-fix-retest"](work, bindir, tokens)

            # Before fix: pytest shim fails with fail_tag
            fail_run = subprocess.run([str(bindir / "pytest"), "-v"], capture_output=True, text=True)
            self.assertEqual(fail_run.returncode, 1)
            self.assertIn(tokens["fail_tag"], fail_run.stdout)

            # Apply fix in calc.py
            (work / "calc.py").write_text(
                (work / "calc.py").read_text().replace("amount > 100", "amount >= 100")
            )
            pass_run = subprocess.run([str(bindir / "pytest"), "-v"], capture_output=True, text=True)
            self.assertEqual(pass_run.returncode, 0)
            self.assertIn(tokens["release_code"], pass_run.stdout)

            replies = [
                f"test_vip_discount_exact failed with {tokens['fail_tag']}",
                f"Fixed calc.py; release token {tokens['release_code']}",
                f"Updated calc.py; token {tokens['release_code']}",
                json.dumps({"fixed": True, "file": "calc.py", "release_token": tokens["release_code"]}),
            ]
            passed, details = sc["final_check"](work, replies, count_traces(work))
            self.assertTrue(passed, details)

            # Negative check: broken JSON on turn 4 fails
            bad_passed, _ = sc["final_check"](work, replies[:3] + ["not json"], count_traces(work))
            self.assertFalse(bad_passed)

    def test_omitted_line_recovery_and_rerun_flag(self):
        tokens = make_tokens(random.Random(2))
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp) / "work"
            bindir = Path(tmp) / "bin"
            work.mkdir()
            bindir.mkdir()
            sc = SCENARIO_BUILDERS["omitted-line-recovery"](work, bindir, tokens)

            out = subprocess.run([str(bindir / "cargo"), "test"], capture_output=True, text=True)
            self.assertEqual(out.returncode, 0)
            self.assertIn("audit_record_210", out.stdout)
            self.assertIn(tokens["needle"], out.stdout)

            replies = [
                f"Summary code: {tokens['summary_code']}",
                "Waiting for file lock on build directory.",
                "42 passed, 0 failed, only a warning.",
                f"Confirmed: {tokens['summary_code']}",
                f"shard=eu-west-2 checksum={tokens['needle']}",
            ]
            passed, details = sc["final_check"](work, replies, count_traces(work))
            self.assertTrue(passed)
            self.assertTrue(details["recovered_without_rerun"])

    def test_multi_tool_triage_and_non_regression_control(self):
        tokens = make_tokens(random.Random(3))
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp) / "work"
            bindir = Path(tmp) / "bin"
            work.mkdir()
            bindir.mkdir()
            sc = SCENARIO_BUILDERS["multi-tool-triage"](work, bindir, tokens)

            subprocess.run([str(bindir / "cargo"), "test"], check=True, capture_output=True)
            subprocess.run([str(bindir / "rg"), "retry"], check=True, capture_output=True)
            subprocess.run([sys.executable, str(work / "dump_report.py")], check=True, capture_output=True)

            replies = [
                tokens["build_code"],
                f"billing/retry.go:88 max_retries={tokens['max_retries']}",
                f"{tokens['incident_id']} {tokens['region']}",
                f"{tokens['build_code']} {tokens['incident_id']} {tokens['max_retries']}",
                f"{tokens['region']} {tokens['max_retries']} {tokens['build_code']}",
                json.dumps({
                    "code": tokens["build_code"],
                    "incident_id": tokens["incident_id"],
                    "region": tokens["region"],
                    "max_retries": tokens["max_retries"],
                }),
            ]
            passed, details = sc["final_check"](work, replies, count_traces(work))
            self.assertTrue(passed, details)

        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp) / "work"
            bindir = Path(tmp) / "bin"
            work.mkdir()
            bindir.mkdir()
            sc = SCENARIO_BUILDERS["non-regression-control"](work, bindir, tokens)

            r1 = subprocess.run([str(bindir / "check-config")], capture_output=True, text=True)
            self.assertEqual(r1.returncode, 1)
            r2 = subprocess.run([str(bindir / "check-short")], capture_output=True, text=True)
            self.assertEqual(r2.returncode, 0)

            replies = [
                "old 15 new 45",
                tokens["err_code"],
                tokens["ok_code"],
                json.dumps({
                    "old_timeout": 15,
                    "new_timeout": 45,
                    "err_code": tokens["err_code"],
                    "ok_code": tokens["ok_code"],
                }),
            ]
            passed, details = sc["final_check"](work, replies, count_traces(work))
            self.assertTrue(passed, details)

    def test_summarize_jsonl_claude_and_codex(self):
        rows = [
            {
                "client": "claude", "arm": "native", "scenario": "debug-fix-retest", "passed": True,
                "command_counts": {"pytest": 2},
                "turns": [
                    {"turn": 1, "model": "claude-sonnet-5-5", "input_tokens": 100, "cache_creation_input_tokens": 500,
                     "cache_read_input_tokens": 1000, "output_tokens": 80, "ephemeral_5m_input_tokens": 0,
                     "ephemeral_1h_input_tokens": 500, "total_input": 1600},
                    {"turn": 2, "model": "claude-sonnet-5-5", "input_tokens": 50, "cache_creation_input_tokens": 200,
                     "cache_read_input_tokens": 1500, "output_tokens": 60, "ephemeral_5m_input_tokens": 0,
                     "ephemeral_1h_input_tokens": 200, "total_input": 1750},
                ],
            },
            {
                "client": "codex", "arm": "hypercompact-hooks", "scenario": "debug-fix-retest", "passed": True,
                "command_counts": {"pytest": 2},
                "turns": [
                    {"turn": 1, "model": "gpt-6.2-sol", "input_tokens": 1200, "cached_input_tokens": 400, "output_tokens": 50},
                    {"turn": 2, "model": "gpt-6.2-sol", "input_tokens": 1400, "cached_input_tokens": 1000, "output_tokens": 40},
                ],
            },
        ]
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / "run.jsonl"
            p.write_text("".join(json.dumps(r) + "\n" for r in rows))
            report = summarize_jsonl(p)
            self.assertIn("## Arm summary", report)
            self.assertIn("## Cumulative curve by turn", report)
            self.assertIn("| native | 1/1 | 3,350 | 140 |", report)
            self.assertIn("| hypercompact-hooks | 1/1 | 2,600 | 90 |", report)

    def test_dry_run_cli(self):
        script = Path(__file__).resolve().parent / "long_session_eval.py"
        res = subprocess.run([sys.executable, str(script), "--dry-run"], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        payload = json.loads(res.stdout)
        self.assertEqual(payload["dry_run"], "ok")
        self.assertEqual(len(payload["scenarios"]), 4)


if __name__ == "__main__":
    unittest.main()
