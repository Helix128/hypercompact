import json
import random
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from long_session_eval import (
    MCP_SERVER,
    SCENARIO_BUILDERS,
    INSTALLED_ARM,
    NOOP_SESSIONSTART_ARM,
    build_claude_command,
    claude_version,
    install_hc_project,
    thinking_tokens,
    write_noop_sessionstart,
    _parse_codex_turn,
    claude_evidence_calls,
    evidence_claude_options,
    evidence_codex_options,
    count_traces,
    make_tokens,
    summarize_jsonl,
    main as lse_main,
    _load_valid_resume_rows,
)
from unittest import mock


class LongSessionEvalTest(unittest.TestCase):
    def _cmd(self, arm, idx=1):
        return build_claude_command(arm, "m", "low", "hi", idx, "sid", Path("/w"), Path("/w/c.txt"))

    def test_new_arms_command_construction(self):
        installed = self._cmd(INSTALLED_ARM)
        self.assertEqual(installed[0], "claude")
        self.assertEqual(installed[installed.index("--setting-sources") + 1], "project")
        self.assertNotIn("--settings", installed)
        noop = self._cmd(NOOP_SESSIONSTART_ARM, idx=2)
        self.assertEqual(noop[noop.index("--setting-sources") + 1], "")
        self.assertEqual(noop[noop.index("--settings") + 1], "/w/noop-sessionstart.json")
        self.assertIn("--resume", noop)
        native = self._cmd("native")
        self.assertEqual(native[native.index("--setting-sources") + 1], "")
        self.assertEqual(self._cmd("hypercompact-hooks")[:4], ["hypercomp", "claude", "--mode", "compact"])

    def test_noop_sessionstart_settings(self):
        with tempfile.TemporaryDirectory() as tmp:
            hooks = json.loads(write_noop_sessionstart(Path(tmp)).read_text())["hooks"]
        self.assertEqual(hooks["SessionStart"][0]["hooks"], [{"type": "command", "command": "true"}])

    @unittest.skipUnless(shutil.which("hypercomp"), "hypercomp not installed")
    def test_hc_installed_writes_project_settings_with_sessionstart(self):
        with tempfile.TemporaryDirectory() as tmp:
            work = Path(tmp) / "work"
            work.mkdir()
            install_hc_project(work, {**os.environ, "HOME": tmp})
            hooks = json.loads((work / ".claude" / "settings.json").read_text())["hooks"]
        self.assertIn("SessionStart", hooks)

    def test_thinking_tokens_are_reported_not_estimated(self):
        self.assertIsNone(thinking_tokens({"output_tokens": 500}))
        self.assertEqual(thinking_tokens({"thinking_tokens": 7}), 7)
        self.assertEqual(thinking_tokens({"output_tokens_details": {"reasoning_tokens": 0}}), 0)
        self.assertIsNone(thinking_tokens({"thinking_tokens": "7"}))

    def test_claude_version_prefers_init_record(self):
        self.assertEqual(claude_version([{"type": "result"}, {"type": "system", "claude_code_version": "9.9.9"}]), "9.9.9")

    def test_evidence_arm_configs_and_call_counts(self):
        server = {"command": "/tmp/hc bins/hypercomp",
                  "args": ["skills", "mcp", "--evidence-workspace", "/tmp/work space"],
                  "env": {"HC_HOOKS_STATE_DIR": "/tmp/state"}}
        claude = evidence_claude_options(server)
        self.assertEqual(claude[0], f"mcp__{MCP_SERVER}__artifact_evidence")
        self.assertEqual(json.loads(claude[2])["mcpServers"][MCP_SERVER], {"type": "stdio", **server})
        codex = evidence_codex_options(server)
        self.assertEqual(json.loads(codex[3].split("=", 1)[1]), server["args"])
        self.assertEqual(claude_evidence_calls([{"type": "assistant", "message": {"content": [
            {"type": "tool_use", "name": claude[0]},
            {"type": "tool_use", "name": "Read"},
        ]}}]), 1)
        item = {"type": "mcp_tool_call", "server": MCP_SERVER, "tool": "artifact_evidence"}
        events = "\n".join(json.dumps({"type": stage, "item": item})
                           for stage in ("item.started", "item.completed"))
        self.assertEqual(_parse_codex_turn(events)["evidence_mcp_calls"], 1)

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

    def test_unknown_query_multiline_puts_the_duration_on_the_next_record(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            scenario = SCENARIO_BUILDERS["unknown-query-recovery"](
                path, path, make_tokens(random.Random(4)), multiline=True)
            output = (path / "cargo-fixture.txt").read_text().splitlines()
            expected = scenario["expected"]
            line = scenario["needle_line"] - 1
            self.assertEqual(output[line], f"test {expected['case']} ... ok")
            self.assertEqual(output[line + 1], f"test timing::elapsed_{expected['duration_ms']}ms ... ok")
            self.assertTrue(scenario["turns"][-1]["check"](json.dumps(expected)))
            self.assertFalse(scenario["turns"][-1]["check"](json.dumps({**expected, "duration_ms": 24})))

    def test_unknown_query_requires_exact_evidence_and_no_rerun(self):
        tokens = make_tokens(random.Random(4))
        with tempfile.TemporaryDirectory() as tmp:
            work, bindir = Path(tmp) / "work", Path(tmp) / "bin"
            work.mkdir()
            bindir.mkdir()
            scenario = SCENARIO_BUILDERS["unknown-query-recovery"](work, bindir, tokens)
            cargo = [str(bindir / "cargo"), "test"]
            result = subprocess.run(cargo, capture_output=True, text=True)
            self.assertEqual(result.returncode, 1)
            case = f"auth::cold_cache_refresh_session_31ms_{tokens['needle'].lower()}"
            self.assertIn(case, result.stdout.splitlines()[scenario["needle_line"] - 1])
            self.assertEqual(scenario["expected"], {"case": case, "duration_ms": 31})
            self.assertEqual(result.stdout.count(case), 1)
            self.assertNotIn(case, scenario["turns"][-1]["prompt"])
            self.assertEqual(result.stdout.count(" ... ok\n"), 600)
            self.assertIn("warm_cache_refresh_session", result.stdout)
            self.assertIn("cold_cache_init_session", result.stdout)
            replies = ["auth::reject_expired", "600 passed, 1 failed", "auth::reject_expired",
                       json.dumps({"case": case, "duration_ms": 31})]
            grade = scenario["final_check"]
            self.assertTrue(grade(work, replies, count_traces(work))[0])
            self.assertFalse(grade(work, replies[:3], count_traces(work))[0])
            self.assertFalse(grade(work, replies[:3] + ["invalid JSON"], count_traces(work))[0])
            self.assertFalse(grade(work, replies[:3] + [
                json.dumps({"case": case, "duration_ms": 31.0})
            ], count_traces(work))[0])
            subprocess.run(cargo, capture_output=True)
            self.assertFalse(grade(work, replies, count_traces(work))[0])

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
        self.assertEqual(len(payload["scenarios"]), len(SCENARIO_BUILDERS))

    def test_resume_filters_zero_tokens_and_skips_completed(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "run.jsonl"
            valid_row = {
                "arm": "native", "scenario": "debug-fix-retest", "rep": 1,
                "passed": True, "input_tokens": 10, "output_tokens": 5,
                "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0,
            }
            zero_row = {
                "arm": "hypercompact-hooks", "scenario": "debug-fix-retest", "rep": 1,
                "passed": False, "input_tokens": 0, "output_tokens": 0,
                "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0,
            }
            out.write_text(json.dumps(valid_row) + "\n" + json.dumps(zero_row) + "\n")
            rows, done = _load_valid_resume_rows(out)
            self.assertEqual(len(rows), 1)
            self.assertEqual(done, {("native", "debug-fix-retest", 1)})

            seen = []

            def fake_runner(arm, scenario, model, effort, rep, *_args):
                seen.append((arm, scenario, rep))
                return {
                    "arm": arm, "scenario": scenario, "rep": rep, "passed": True,
                    "input_tokens": 12, "output_tokens": 3,
                    "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0,
                }

            argv = [
                "long_session_eval.py", "--run-live", "--resume",
                "--arms", "native", "hypercompact-hooks",
                "--scenarios", "debug-fix-retest", "--repetitions", "1",
                "--out", str(out),
            ]
            with mock.patch("sys.argv", argv), mock.patch("long_session_eval.run_claude_session", side_effect=fake_runner):
                rc = lse_main()
            self.assertEqual(rc, 0)
            self.assertEqual(seen, [("hypercompact-hooks", "debug-fix-retest", 1)])
            saved = [json.loads(ln) for ln in out.read_text().splitlines() if ln.strip()]
            self.assertEqual(len(saved), 2)
            self.assertEqual({r["arm"] for r in saved}, {"native", "hypercompact-hooks"})

    def test_stop_on_zero_tokens_exits_75_without_writing_empty_rows(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "run.jsonl"

            def fake_runner(arm, scenario, model, effort, rep, *_args):
                return {
                    "arm": arm, "scenario": scenario, "rep": rep, "passed": False,
                    "input_tokens": 0, "output_tokens": 0,
                    "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0,
                }

            argv = [
                "long_session_eval.py", "--run-live", "--stop-on-zero-tokens", "2",
                "--arms", "native", "hypercompact-hooks", "hypercompact-full",
                "--scenarios", "debug-fix-retest", "--repetitions", "1",
                "--out", str(out),
            ]
            with mock.patch("sys.argv", argv), mock.patch("long_session_eval.run_claude_session", side_effect=fake_runner):
                rc = lse_main()
            self.assertEqual(rc, 75)
            self.assertEqual(out.read_text(), "")


if __name__ == "__main__":
    unittest.main()
