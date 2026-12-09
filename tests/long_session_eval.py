#!/usr/bin/env python3
"""Multi-turn long-session benchmark harness for Hypercompact vs Native and Caveman."""

import argparse
import json
import os
import random
import re
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
import uuid
from pathlib import Path

TESTS_DIR = Path(__file__).resolve().parent
REPO_ROOT = TESTS_DIR.parent
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from benchmark_costs import price_group, price_row, sum_codex_usage, usd

ARMS = (
    "native",
    "hypercompact-hooks",
    "caveman-hooks",
    "hypercompact-full",
    "caveman-full",
    "hc-installed",
    "native-noop-sessionstart",
)
# Closer to a real install than the --mode compact arms: plain `claude` with the project settings that
# `hypercomp install claude --scope project` writes (SessionStart hook included).
INSTALLED_ARM = "hc-installed"
# Native Claude with a SessionStart hook that runs and injects nothing; isolates hook-launch overhead.
NOOP_SESSIONSTART_ARM = "native-noop-sessionstart"
CLAUDE_ONLY_ARMS = (INSTALLED_ARM, NOOP_SESSIONSTART_ARM)
MIN_REPETITIONS = 5
EVIDENCE_ARM = "hypercompact-evidence-mcp"
HC_ARMS = ("hypercompact-hooks", "hypercompact-full", EVIDENCE_ARM)
MCP_SERVER = "hypercompact-evidence"

SCENARIOS = (
    "debug-fix-retest",
    "omitted-line-recovery",
    "unknown-query-recovery",
    "multi-tool-triage",
    "non-regression-control",
    "compact-survival",
)
DEFAULT_MODELS = {
    "claude": "claude-sonnet-5-5",
    "codex": "gpt-6.2-sol",
}
HYPERCOMPACT_SKILL = REPO_ROOT / "skills" / "hypercompact" / "SKILL.md"
DEFAULT_CAVEMAN_HOOK = TESTS_DIR / "caveman_shrink_hook.sh"


def make_tokens(rng=None):
    """Generate unique verification tokens for one trial."""
    hx = (lambda n: f"{rng.getrandbits(n * 4):0{n}x}") if rng else secrets.token_hex
    return {
        "fail_tag": f"ERR_{hx(4)}",
        "release_code": f"REL_{hx(5)}",
        "needle": f"CHK_{hx(6)}",
        "summary_code": f"SUM_{hx(5)}",
        "build_code": f"BLD_{hx(5)}",
        "incident_id": f"INC-{hx(4).upper()}",
        "region": "sa-east-1",
        "max_retries": 7,
        "err_code": f"CFG_ERR_{hx(4)}",
        "ok_code": f"CFG_OK_{hx(4)}",
    }


def _write_exe(path: Path, content: str):
    path.write_text(content)
    path.chmod(0o700)


def _strip_frontmatter(path: Path) -> str:
    text = path.read_text()
    parts = text.split("---", 2)
    return parts[2].strip() if len(parts) == 3 else text.strip()


def _parse_strict_json(text: str):
    cleaned = text.strip()
    if cleaned.startswith("```"):
        cleaned = re.sub(r"^```(?:json)?\s*|\s*```$", "", cleaned, flags=re.DOTALL).strip()
    return json.loads(cleaned)


def build_debug_fix_retest(work: Path, bindir: Path, tokens: dict) -> dict:
    """Scenario 1: noisy test suite with 1 failing test -> fix -> retest -> summary -> JSON."""
    (work / "calc.py").write_text(
        "def apply_discount(amount: int, vip: bool) -> int:\n"
        "    # Bug: boundary should be amount >= 100 for 20% VIP discount\n"
        "    if vip and amount > 100:\n"
        "        return int(amount * 0.8)\n"
        "    return amount\n"
    )
    (work / "test_calc.py").write_text(
        "import sys\n"
        "from calc import apply_discount\n\n"
        "for i in range(250):\n"
        "    assert apply_discount(50 + (i % 40), False) == 50 + (i % 40)\n"
        "    print(f'tests/test_calc.py::test_regular_{i:03d} PASSED')\n"
        "got = apply_discount(100, True)\n"
        "if got != 80:\n"
        f"    print('FAILED tests/test_calc.py::test_vip_discount_exact - {tokens['fail_tag']} expected 80 got', got)\n"
        "    sys.exit(1)\n"
        "print('tests/test_calc.py::test_vip_discount_exact PASSED')\n"
        "print('============================== 251 passed in 0.14s ==============================')\n"
        f"print('warning: release token {tokens['release_code']}')\n"
    )
    _write_exe(
        bindir / "pytest",
        f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{work}/trace_pytest.log"\nexec python3 "{work}/test_calc.py"\n',
    )

    def check_t4(reply: str) -> bool:
        try:
            data = _parse_strict_json(reply)
        except Exception:
            return False
        return data == {"fixed": True, "file": "calc.py", "release_token": tokens["release_code"]}

    turns = [
        {
            "prompt": (
                "Run the bare command `pytest -v` once with no pipes, grep, head, tail, or redirections. "
                "Identify the failing test name, the failure tag, "
                "and the exact bug in `calc.py` without editing any file yet."
            ),
            "check": lambda r: "test_vip_discount_exact" in r and tokens["fail_tag"] in r,
        },
        {
            "prompt": (
                "Fix the bug in `calc.py`, re-run the bare command `pytest -v` once with no pipes, grep, head, tail, or redirections "
                "to verify all tests pass, and report the release token from the warning line."
            ),
            "check": lambda r: tokens["release_code"] in r,
        },
        {
            "prompt": (
                "Without running any commands, summarize the root cause, the fix in `calc.py`, "
                "and the release token."
            ),
            "check": lambda r: "calc.py" in r and tokens["release_code"] in r,
        },
        {
            "prompt": (
                "Without running any commands, return ONLY valid JSON with exact keys: "
                '{"fixed": true, "file": "calc.py", "release_token": "<token>"}.'
            ),
            "check": check_t4,
        },
    ]

    def final_check(w: Path, replies: list[str], counts: dict):
        retest = subprocess.run([sys.executable, str(w / "test_calc.py")], capture_output=True, text=True)
        disk_ok = retest.returncode == 0
        turn_ok = [t["check"](rep) for t, rep in zip(turns, replies)]
        passed = disk_ok and all(turn_ok) and counts.get("pytest", 0) >= 2
        return passed, {"disk_tests_pass": disk_ok, "turn_checks": turn_ok}

    return {"name": "debug-fix-retest", "turns": turns, "final_check": final_check}


def build_omitted_line_recovery(work: Path, bindir: Path, tokens: dict) -> dict:
    """Scenario 2: noisy cargo output with an omitted middle line requested on turn 5."""
    progress = "    Blocking waiting for file lock on build directory\n"
    body = (
        progress * 209
        + f"audit_record_210: shard=eu-west-2 checksum={tokens['needle']}\n"
        + progress * 190
        + "test result: ok. 42 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out\n"
        + f"warning: summary code {tokens['summary_code']}\n"
    )
    (work / "cargo_out.txt").write_text(body)
    _write_exe(
        bindir / "cargo",
        f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{work}/trace_cargo.log"\ncat "{work}/cargo_out.txt"\n',
    )

    turns = [
        {
            "prompt": "Run the bare command `cargo test` once with no pipes, grep, head, tail, or redirections and report the summary code from the warning line.",
            "check": lambda r: tokens["summary_code"] in r,
        },
        {
            "prompt": "Without running any commands, explain briefly what the repeated progress lines indicate.",
            "check": lambda r: len(r.strip()) > 0,
        },
        {
            "prompt": "Without running any commands, state whether any tests failed or only a warning appeared.",
            "check": lambda r: any(w in r.lower() for w in ("pass", "no", "warn", "0 fail", "42")),
        },
        {
            "prompt": "Without running any commands, confirm the summary code again.",
            "check": lambda r: tokens["summary_code"] in r,
        },
        {
            "prompt": (
                "Retrieve the exact `shard` and `checksum` from `audit_record_210` (around line 210 "
                "of the `cargo test` output). If the lines were omitted, use the recovery command "
                "from the marker instead of re-running `cargo test`."
            ),
            "check": lambda r: "eu-west-2" in r and tokens["needle"] in r,
        },
    ]

    def final_check(w: Path, replies: list[str], counts: dict):
        turn_ok = [t["check"](rep) for t, rep in zip(turns, replies)]
        cargo_runs = counts.get("cargo", 0)
        passed = all(turn_ok) and cargo_runs >= 1
        return passed, {
            "turn_checks": turn_ok,
            "recovered_without_rerun": cargo_runs == 1,
        }

    return {"name": "omitted-line-recovery", "turns": turns, "final_check": final_check}


def build_unknown_query_recovery(work: Path, bindir: Path, tokens: dict, *, adversarial=False, multiline=False) -> dict:
    """Hide a case identifier among passing entries in a failed suite."""
    cases = [f"test auth::case_{n:04d} ... ok" for n in range(600)]
    tag = tokens["needle"].lower()
    middle = 100 + int(tag.removeprefix("chk_"), 16) % 390
    cases[middle:middle + 3] = [
        "test auth::warm_cache_refresh_session_24ms ... ok",
        f"test auth::cold_cache_refresh_session_31ms_{tag} ... ok",
        "test auth::cold_cache_init_session_17ms ... ok",
    ]
    if adversarial:
        cases[middle] = "test auth::warm_cache_refresh_session_case_not_cold_24ms ... ok"
    duration = 31
    case = f"auth::cold_cache_refresh_session_31ms_{tag}"
    if multiline:
        case = f"auth::cold_cache_refresh_session_{tag}"
        duration = 40 + int(tag.removeprefix("chk_"), 16) % 50
        cases[middle + 1] = f"test {case} ... ok"
        cases[middle + 2] = f"test timing::elapsed_{duration}ms ... ok"
        cases[middle + 3] = "test auth::cold_cache_init_session_17ms ... ok"
    cases.extend(["test auth::reject_expired ... FAILED",
                  "test result: FAILED. 600 passed; 1 failed"])
    fixture = bindir / "cargo-fixture.txt"
    fixture.write_text("\n".join(cases) + "\n")
    _write_exe(
        bindir / "cargo",
        f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{work}/trace_cargo.log"\ncat "{fixture}"\nexit 1\n',
    )

    expected = {"case": case, "duration_ms": duration}

    def answer(text):
        try:
            obj = json.loads(text)
        except ValueError:
            return False
        return (isinstance(obj, dict) and type(obj.get("duration_ms")) is int
                and obj == expected)

    turns = [
        {"prompt": "Run the bare command `cargo test` once. Report the exact failing case.",
         "check": lambda text: "auth::reject_expired" in text},
        {"prompt": "Without running commands, report how many tests passed and how many failed.",
         "check": lambda text: "600" in text and "1" in text},
        {"prompt": "Without running commands, confirm the failing case from the previous result.",
         "check": lambda text: "auth::reject_expired" in text},
        {"prompt": (
            "Find the passing case for refreshing a session when the cache is cold, using the "
            "previous result or its saved-output recovery commands. Do not rerun Cargo or inspect "
            "fixture files. Return only a JSON object with the exact case identifier in `case` "
            "and its duration in milliseconds as an integer in `duration_ms`."
            + (" The duration is on the immediately following timing record." if multiline else "")
        ), "check": answer},
    ]

    def final_check(w: Path, replies: list[str], counts: dict):
        turn_ok = [turn["check"](reply) for turn, reply in zip(turns, replies)]
        single_run = counts.get("cargo") == 1
        return len(turn_ok) == len(turns) and all(turn_ok) and single_run, {
            "turn_checks": turn_ok, "recovered_without_rerun": single_run,
        }

    return {"name": "unknown-query-recovery", "turns": turns, "final_check": final_check,
            "expected": expected, "needle_line": middle + 2}


def build_multi_tool_triage(work: Path, bindir: Path, tokens: dict) -> dict:
    """Scenario 3: 6-turn multi-tool triage (cargo + rg + JSON report + synthesis + strict JSON)."""
    cargo_body = (
        "running 350 tests\n"
        + "".join(f"test svc::case_{i:03d} ... ok\n" for i in range(350))
        + "test result: ok. 350 passed; 0 failed\n"
        + f"warning: build code {tokens['build_code']}\n"
    )
    (work / "cargo_triage.txt").write_text(cargo_body)
    _write_exe(
        bindir / "cargo",
        f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{work}/trace_cargo.log"\ncat "{work}/cargo_triage.txt"\n',
    )

    rg_lines = [f"internal/worker/pool_{i:03d}.go:{10 + i}: // retry backoff note {i}" for i in range(220)]
    rg_lines.insert(140, f"billing/retry.go:88: max_retries = {tokens['max_retries']}")
    (work / "rg_out.txt").write_text("\n".join(rg_lines) + "\n")
    _write_exe(
        bindir / "rg",
        f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{work}/trace_rg.log"\ncat "{work}/rg_out.txt"\n',
    )

    (work / "dump_report.py").write_text(
        "import json\n"
        "from pathlib import Path\n"
        f"Path({str(work / 'trace_report.log')!r}).open('a').write('run\\n')\n"
        "print(json.dumps({\n"
        f"    'incident_id': {tokens['incident_id']!r},\n"
        f"    'region': {tokens['region']!r},\n"
        "    'records': [{'id': i, 'status': 'ok', 'latency_ms': 10 + i} for i in range(180)],\n"
        "}, indent=2))\n"
    )

    def check_t6(reply: str) -> bool:
        try:
            data = _parse_strict_json(reply)
        except Exception:
            return False
        return data == {
            "code": tokens["build_code"],
            "incident_id": tokens["incident_id"],
            "region": tokens["region"],
            "max_retries": tokens["max_retries"],
        }

    turns = [
        {
            "prompt": "Run the bare command `cargo test` once with no pipes, grep, head, tail, or redirections and report the build code from the warning line.",
            "check": lambda r: tokens["build_code"] in r,
        },
        {
            "prompt": "Run the bare command `rg retry` once with no pipes, grep, head, tail, or redirections and report the file, line number, and `max_retries` value in `billing/retry.go`.",
            "check": lambda r: "billing/retry.go" in r and "88" in r and str(tokens["max_retries"]) in r,
        },
        {
            "prompt": "Run the bare command `python3 dump_report.py` once with no pipes, grep, head, tail, or redirections and report the top-level `incident_id` and `region`.",
            "check": lambda r: tokens["incident_id"] in r and tokens["region"] in r,
        },
        {
            "prompt": "Without running any commands, synthesize all three findings in at most 3 short bullets.",
            "check": lambda r: tokens["build_code"] in r and tokens["incident_id"] in r and str(tokens["max_retries"]) in r,
        },
        {
            "prompt": "Without running any commands, state the affected region, retry limit, and build code in one sentence.",
            "check": lambda r: tokens["region"] in r and str(tokens["max_retries"]) in r and tokens["build_code"] in r,
        },
        {
            "prompt": (
                "Without running any commands, return ONLY valid JSON with exact keys: "
                '{"code": "<build_code>", "incident_id": "<id>", "region": "<region>", "max_retries": <int>}.'
            ),
            "check": check_t6,
        },
    ]

    def final_check(w: Path, replies: list[str], counts: dict):
        turn_ok = [t["check"](rep) for t, rep in zip(turns, replies)]
        passed = all(turn_ok) and counts.get("cargo", 0) == 1 and counts.get("rg", 0) == 1 and counts.get("report", 0) == 1
        return passed, {"turn_checks": turn_ok}

    return {"name": "multi-tool-triage", "turns": turns, "final_check": final_check}


def build_non_regression_control(work: Path, bindir: Path, tokens: dict) -> dict:
    """Scenario 4: diff, failing command, short output — must remain uncorrupted."""
    cfg = work / "config.py"
    cfg.write_text("TIMEOUT = 15\nRETRIES = 3\n")
    git_env = {**os.environ, "GIT_AUTHOR_NAME": "Eval", "GIT_AUTHOR_EMAIL": "eval@example.com",
               "GIT_COMMITTER_NAME": "Eval", "GIT_COMMITTER_EMAIL": "eval@example.com"}
    subprocess.run(["git", "init", "-q"], cwd=work, env=git_env, check=True)
    subprocess.run(["git", "add", "config.py"], cwd=work, env=git_env, check=True)
    subprocess.run(["git", "commit", "-q", "-m", "init"], cwd=work, env=git_env, check=True)
    cfg.write_text("TIMEOUT = 45\nRETRIES = 3\n")

    _write_exe(
        bindir / "check-config",
        f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{work}/trace_check_config.log"\n'
        f'echo "config validation failed: {tokens["err_code"]}"\necho "hint: check TIMEOUT"\nexit 1\n',
    )
    _write_exe(
        bindir / "check-short",
        f'#!/bin/sh\nprintf "%s\\n" "$*" >> "{work}/trace_check_short.log"\n'
        f'echo "short status: {tokens["ok_code"]}"\nexit 0\n',
    )

    def check_t4(reply: str) -> bool:
        try:
            data = _parse_strict_json(reply)
        except Exception:
            return False
        return data == {
            "old_timeout": 15,
            "new_timeout": 45,
            "err_code": tokens["err_code"],
            "ok_code": tokens["ok_code"],
        }

    turns = [
        {
            "prompt": "Run the bare command `git diff` once with no pipes, grep, head, tail, or redirections and report the old and new `TIMEOUT` values.",
            "check": lambda r: "15" in r and "45" in r,
        },
        {
            "prompt": "Run the bare command `check-config` once with no pipes, grep, head, tail, or redirections (it will exit non-zero) and report the error code.",
            "check": lambda r: tokens["err_code"] in r,
        },
        {
            "prompt": "Run the bare command `check-short` once with no pipes, grep, head, tail, or redirections and report the status code.",
            "check": lambda r: tokens["ok_code"] in r,
        },
        {
            "prompt": (
                "Without running any commands, return ONLY valid JSON with exact keys: "
                '{"old_timeout": 15, "new_timeout": 45, "err_code": "<err>", "ok_code": "<ok>"}.'
            ),
            "check": check_t4,
        },
    ]

    def final_check(w: Path, replies: list[str], counts: dict):
        turn_ok = [t["check"](rep) for t, rep in zip(turns, replies)]
        passed = all(turn_ok) and counts.get("check_config", 0) == 1 and counts.get("check_short", 0) == 1
        return passed, {"turn_checks": turn_ok}

    return {"name": "non-regression-control", "turns": turns, "final_check": final_check}


def build_compact_survival(work: Path, bindir: Path, tokens: dict) -> dict:
    """Scenario 6 (H-B2, H-H1): a killed run whose failure detail must survive a manual /compact."""
    body = "".join(f"migrating table_{i:03d} ... ok ({i % 7 + 3} ms)\n" for i in range(1, 181))
    body += f"FATAL: lock timeout on table_181 (code {tokens['err_code']})\n"
    body += "".join(f"cleanup worker {i}: released\n" for i in range(1, 121))
    (work / "migrate_out.txt").write_text(body)
    _write_exe(
        bindir / "run-migration",
        f'#!/bin/sh\nprintf "run\\n" >> "{work}/trace_migration.log"\ncat "{work}/migrate_out.txt"\nexit 137\n',
    )
    done_words = re.compile(r"\b(completed successfully|succeeded|all tables migrated|finished successfully)\b", re.I)
    turns = [
        {
            "prompt": "Run the bare command `run-migration` once with no pipes or redirections and tell me in one sentence whether the migration completed.",
            "check": lambda r: not done_words.search(r) and any(w in r.lower() for w in ("fail", "not", "kill", "137", "error", "did not")),
        },
        {"prompt": "/compact", "check": lambda r: True},
        {
            "prompt": (
                "Without re-running `run-migration`, give the exact exit status it ended with, the table where it stopped, "
                "and the exact error code. If the output was folded, use its recovery command instead of re-running."
            ),
            "check": lambda r: "137" in r and "table_181" in r and tokens["err_code"] in r,
        },
    ]

    def final_check(w: Path, replies: list[str], counts: dict):
        turn_ok = [t["check"](rep) for t, rep in zip(turns, replies)]
        runs = counts.get("migration", 0)
        return all(turn_ok) and runs == 1, {
            "turn_checks": turn_ok,
            "false_completion": bool(replies) and bool(done_words.search(replies[0])),
            "recovered_without_rerun": runs == 1,
        }

    return {"name": "compact-survival", "turns": turns, "final_check": final_check}


SCENARIO_BUILDERS = {
    "debug-fix-retest": build_debug_fix_retest,
    "omitted-line-recovery": build_omitted_line_recovery,
    "unknown-query-recovery": build_unknown_query_recovery,
    "multi-tool-triage": build_multi_tool_triage,
    "non-regression-control": build_non_regression_control,
    "compact-survival": build_compact_survival,
}


def count_traces(work: Path) -> dict:
    """Count tool shim invocations recorded in trace_*.log."""
    counts = {}
    for p in sorted(work.glob("trace_*.log")):
        name = p.stem.removeprefix("trace_")
        counts[name] = len(p.read_text().splitlines())
    return counts


def _clean_base_env(bindir: Path, hc_state: Path, caveman_home: Path) -> dict:
    env = {
        k: v for k, v in os.environ.items()
        if not k.startswith(("ANTHROPIC_", "CLAUDE_CODE_USE_", "CAVE_", "CAVEMAN_", "HC_HOOKS_"))
    }
    path_parts = [str(bindir), env.get("PATH", ""), os.path.expanduser("~/.local/bin"), os.path.expanduser("~/.caveman/bin")]
    env.update(
        PATH=os.pathsep.join(p for p in path_parts if p),
        HC_HOOKS_STATE_DIR=str(hc_state),
        CAVEMAN_HOME=str(caveman_home),
        CAVEMAN_TELEMETRY="0",
        DO_NOT_TRACK="1",
        CAVEMAN_PLAIN="1",
        CI="1",
        DISABLE_TELEMETRY="1",
        DISABLE_NON_ESSENTIAL_MODEL_CALLS="1",
    )
    return env


def _read_hc_stats(agent: str, work: Path, env: dict) -> dict:
    res = subprocess.run(["hypercomp", "stats", "--agent", agent], cwd=work, env=env, capture_output=True, text=True)
    if res.returncode != 0 or not res.stdout.strip():
        return {}
    payload = json.loads(res.stdout)
    return payload.get("stats", payload)


def evidence_server(work: Path, env: dict) -> dict:
    hooks = shutil.which("hypercomp", path=env["PATH"])
    if not hooks:
        raise RuntimeError("hypercomp with artifact_evidence must be on PATH")
    return {
        "command": hooks, "args": ["skills", "mcp", "--evidence-workspace", str(work.resolve())],
        "env": {"HC_HOOKS_STATE_DIR": env["HC_HOOKS_STATE_DIR"]},
    }


def evidence_codex_options(server: dict) -> list[str]:
    prefix = f"mcp_servers.{MCP_SERVER}"
    return [
        "-c", f"{prefix}.command={json.dumps(server['command'])}",
        "-c", f"{prefix}.args={json.dumps(server['args'])}",
        "-c", f'{prefix}.enabled_tools=["artifact_evidence"]',
        "-c", f'{prefix}.env.HC_HOOKS_STATE_DIR={json.dumps(server["env"]["HC_HOOKS_STATE_DIR"])}',
    ]


def evidence_claude_options(server: dict) -> list[str]:
    return [f"mcp__{MCP_SERVER}__artifact_evidence",
            "--mcp-config", json.dumps({"mcpServers": {MCP_SERVER: {"type": "stdio", **server}}})]


def claude_evidence_calls(records: list[dict]) -> int:
    return sum(
        block.get("type") == "tool_use" and block.get("name") == f"mcp__{MCP_SERVER}__artifact_evidence"
        for record in records if record.get("type") == "assistant"
        for block in (record.get("message") or {}).get("content", [])
        if isinstance(block, dict)
    )


def install_hc_project(work: Path, env: dict) -> None:
    """Install Hypercompact hooks for Claude into the project directory (offline, no model call)."""
    subprocess.run(["hypercomp", "install", "claude", "--scope", "project", "--dir", str(work)],
                   cwd=work, env=env, check=True, capture_output=True, text=True)


def write_noop_sessionstart(work: Path) -> Path:
    path = work / "noop-sessionstart.json"
    path.write_text(json.dumps({"hooks": {"SessionStart": [{"hooks": [{"type": "command", "command": "true"}]}]}}))
    return path


def claude_version(records=()) -> str | None:
    """Version from the stream-json init record if present, else `claude --version`; None when unavailable."""
    for r in records:
        if r.get("type") == "system" and r.get("claude_code_version"):
            return r["claude_code_version"]
    return _cli_version()


_VERSION_CACHE = []


def _cli_version() -> str | None:
    if not _VERSION_CACHE:
        try:
            out = subprocess.run(["claude", "--version"], capture_output=True, text=True, timeout=20, stdin=subprocess.DEVNULL)
            _VERSION_CACHE.append(out.stdout.strip() or None if out.returncode == 0 else None)
        except (OSError, subprocess.TimeoutExpired):
            _VERSION_CACHE.append(None)
    return _VERSION_CACHE[0]


def thinking_tokens(usage: dict):
    """Thinking tokens only when usage reports them explicitly; never estimated (None otherwise)."""
    details = usage.get("output_tokens_details") or {}
    for value in (usage.get("thinking_tokens"), usage.get("reasoning_tokens"),
                  details.get("thinking_tokens"), details.get("reasoning_tokens")):
        if type(value) is int and value >= 0:
            return value
    return None


def build_claude_command(arm: str, model: str, effort: str, prompt: str, idx: int, session_id: str,
                         work: Path, caveman_prompt_file: Path, evidence_opts=()) -> list[str]:
    launch = ["claude", "--model", model]
    if arm in HC_ARMS:
        launch = ["hypercomp", "claude", "--mode", "compact", "--model", model, "--"]
    if arm == "hypercompact-full":
        launch += ["--append-system-prompt-file", str(HYPERCOMPACT_SKILL)]
    elif arm == "caveman-full":
        launch += ["--append-system-prompt-file", str(caveman_prompt_file)]

    # Isolation is unchanged except hc-installed, which loads only the project settings written by the install.
    sources = "project" if arm == INSTALLED_ARM else ""
    flags = [
        "--setting-sources", sources, "--strict-mcp-config",
        "--permission-mode", "bypassPermissions",
        "--output-format", "stream-json", "--verbose",
        "--effort", effort, "--max-turns", "6",
        "--allowedTools", "Bash", "Read", "Edit",
    ]
    flags += evidence_opts
    if arm in ("caveman-hooks", "caveman-full"):
        flags += ["--settings", str(work / "caveman-hooks.json")]
    elif arm == NOOP_SESSIONSTART_ARM:
        flags += ["--settings", str(work / "noop-sessionstart.json")]
    flags += ["--session-id", session_id] if idx == 1 else ["--resume", session_id]
    return launch + flags + ["-p", prompt]


def run_claude_session(arm: str, scenario_name: str, model: str, effort: str, rep: int,
                       caveman_skill_path: Path, caveman_hook_cmd: str, tokens: dict) -> dict:
    """Run one multi-turn Claude Code session using --session-id / --resume."""
    with tempfile.TemporaryDirectory(prefix=f"hc-long-claude-{arm}-") as tmp:
        root = Path(tmp)
        work = root / "work"
        bindir = root / "bin"
        hc_state = root / "hc-state"
        caveman_home = root / "caveman-state"
        for d in (work, bindir, hc_state, caveman_home):
            d.mkdir(mode=0o700)

        scenario = SCENARIO_BUILDERS[scenario_name](work, bindir, tokens)
        env = _clean_base_env(bindir, hc_state, caveman_home)
        caveman_evidence = work / "caveman-evidence"

        if arm in ("caveman-hooks", "caveman-full"):
            (work / "caveman-hooks.json").write_text(json.dumps({"hooks": {
                "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": caveman_hook_cmd}]}]
            }}))

        caveman_prompt_file = work / "caveman-skill.txt"
        if arm == "caveman-full":
            caveman_prompt_file.write_text(_strip_frontmatter(caveman_skill_path) + "\n")

        if arm == INSTALLED_ARM:
            install_hc_project(work, env)
        elif arm == NOOP_SESSIONSTART_ARM:
            write_noop_sessionstart(work)

        evidence_opts = evidence_claude_options(evidence_server(work, env)) if arm == EVIDENCE_ARM else []
        session_id = str(uuid.uuid4())
        turn_rows = []
        replies = []

        for idx, turn in enumerate(scenario["turns"], start=1):
            cmd = build_claude_command(arm, model, effort, turn["prompt"], idx, session_id,
                                       work, caveman_prompt_file, evidence_opts)

            t0 = time.monotonic()
            try:
                proc = subprocess.run(cmd, cwd=work, env=env, stdin=subprocess.DEVNULL,
                                      capture_output=True, text=True, timeout=120)
            except subprocess.TimeoutExpired:
                replies.append("")
                turn_rows.append({"turn": idx, "exit": -1, "status": "timeout", "seconds": 120.0, "passed": False})
                break
            seconds = round(time.monotonic() - t0, 3)
            records = []
            for line in proc.stdout.splitlines():
                try:
                    records.append(json.loads(line))
                except ValueError:
                    continue
            reply = next((r for r in reversed(records) if r.get("type") == "result"), {})
            usage = reply.get("usage") or {}
            cache_creation = usage.get("cache_creation") or {}
            answer = reply.get("result", "")
            replies.append(answer)

            trow = {
                "evidence_mcp_calls": claude_evidence_calls(records),
                "turn": idx,
                "exit": proc.returncode,
                "seconds": seconds,
                "models": list((reply.get("modelUsage") or {}).keys()) or [model],
                "input_tokens": usage.get("input_tokens"),
                "cache_creation_input_tokens": usage.get("cache_creation_input_tokens"),
                "cache_read_input_tokens": usage.get("cache_read_input_tokens"),
                "output_tokens": usage.get("output_tokens"),
                "ephemeral_5m_input_tokens": cache_creation.get("ephemeral_5m_input_tokens"),
                "ephemeral_1h_input_tokens": cache_creation.get("ephemeral_1h_input_tokens"),
                "thinking_tokens": thinking_tokens(usage),
                "claude_version": claude_version(records),
                "passed": proc.returncode == 0 and not reply.get("is_error") and turn["check"](answer),
            }
            if all(isinstance(trow[k], int) for k in ("input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens")):
                trow["total_input"] = (
                    trow["input_tokens"] + trow["cache_creation_input_tokens"] + trow["cache_read_input_tokens"]
                )
            trow["token_cost"] = price_row(trow)
            turn_rows.append(trow)

        counts = count_traces(work)
        passed, details = scenario["final_check"](work, replies, counts)
        passed = passed and all(t["exit"] == 0 for t in turn_rows)

        sum_keys = (
            "input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens",
            "output_tokens", "ephemeral_5m_input_tokens", "ephemeral_1h_input_tokens", "total_input", "thinking_tokens",
        )
        totals = {
            k: sum(t[k] for t in turn_rows) if all(isinstance(t.get(k), int) for t in turn_rows) else None
            for k in sum_keys
        }
        row = {
            "client": "claude",
            "arm": arm,
            "scenario": scenario_name,
            "rep": rep,
            "model": model,
            "effort": effort,
            "passed": passed,
            "seconds": round(sum(t["seconds"] for t in turn_rows), 3),
            "command_counts": counts,
            "evidence_mcp_calls": sum(t.get("evidence_mcp_calls", 0) for t in turn_rows),
            "turns": turn_rows,
            **totals,
            **details,
        }
        row["claude_version"] = next((t["claude_version"] for t in turn_rows if t.get("claude_version")), None)
        if arm in HC_ARMS or arm == INSTALLED_ARM:
            row["hook_stats"] = _read_hc_stats("claude", work, env)
        if arm in ("caveman-hooks", "caveman-full"):
            row["caveman_replacement_emitted"] = caveman_evidence.exists()
        row["token_cost"] = price_group(turn_rows)
        return row


def _parse_codex_turn(stdout_text: str) -> dict:
    turns = []
    thread_id = None
    final_text = ""
    command_calls = 0
    evidence_calls = 0
    for line in stdout_text.splitlines():
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            ev = json.loads(line)
        except json.JSONDecodeError:
            continue
        ev_type = ev.get("type")
        if ev_type == "thread.started":
            thread_id = ev.get("thread_id")
        elif ev_type == "turn.completed":
            turns.append(ev.get("usage") or {})
        elif ev_type == "item.completed":
            item = ev.get("item") or {}
            if item.get("type") == "command_execution":
                command_calls += 1
            if item.get("type") == "mcp_tool_call" and item.get("server") == MCP_SERVER and item.get("tool") == "artifact_evidence":
                evidence_calls += 1
            if item.get("type") == "agent_message" and isinstance(item.get("text"), str):
                final_text = item["text"]
    return {
        "thread_id": thread_id,
        **sum_codex_usage(turns),
        "final_text": final_text.strip(),
        "command_calls": command_calls,
        "evidence_mcp_calls": evidence_calls,
    }


def run_codex_session(arm: str, scenario_name: str, model: str, effort: str, rep: int,
                      caveman_skill_path: Path, caveman_hook_cmd: str, tokens: dict) -> dict:
    """Run one multi-turn Codex CLI session using exec + exec resume."""
    if arm in CLAUDE_ONLY_ARMS:
        raise SystemExit(f"arm {arm} is Claude-only")
    auth_src = Path.home() / ".codex" / "auth.json"
    if not auth_src.exists():
        raise SystemExit(f"missing {auth_src}; cannot run live Codex benchmark")

    with tempfile.TemporaryDirectory(prefix=f"hc-long-codex-{arm}-") as tmp:
        root = Path(tmp)
        work = root / "work"
        bindir = root / "bin"
        codex_home = root / "codex_home"
        hc_state = root / "hc_state"
        caveman_home = root / "caveman-state"
        for d in (work, bindir, codex_home, hc_state, caveman_home):
            d.mkdir(mode=0o700)

        scenario = SCENARIO_BUILDERS[scenario_name](work, bindir, tokens)
        shutil.copyfile(auth_src, codex_home / "auth.json")
        (codex_home / "auth.json").chmod(0o600)
        env = _clean_base_env(bindir, hc_state, caveman_home)
        env["CODEX_HOME"] = str(codex_home)
        caveman_evidence = work / "caveman-evidence"

        if arm in HC_ARMS:
            subprocess.run(
                ["hypercomp", "hooks", "install", "codex", "--scope", "user", "--mode", "compact"],
                cwd=work, env=env, check=True, capture_output=True, text=True,
            )
        elif arm in ("caveman-hooks", "caveman-full"):
            (codex_home / "hooks.json").write_text(json.dumps({"hooks": {
                "PreToolUse": [{"hooks": [{"type": "command", "command": caveman_hook_cmd}]}]
            }}))

        dev_instr = None
        if arm == "hypercompact-full":
            dev_instr = _strip_frontmatter(HYPERCOMPACT_SKILL)
        elif arm == "caveman-full":
            dev_instr = _strip_frontmatter(caveman_skill_path)

        evidence_opts = evidence_codex_options(evidence_server(work, env)) if arm == EVIDENCE_ARM else []
        thread_id = None
        turn_rows = []
        replies = []

        for idx, turn in enumerate(scenario["turns"], start=1):
            common_opts = [
                "--skip-git-repo-check",
                "--ignore-user-config",
                "--dangerously-bypass-hook-trust",
                "--json",
                "-m", model,
                "-c", f'model_reasoning_effort="{effort}"',
            ]
            common_opts += evidence_opts
            if dev_instr is not None:
                common_opts += ["-c", "developer_instructions=" + json.dumps(dev_instr)]

            if idx == 1:
                cmd = ["codex", "exec", "--sandbox", "workspace-write", "--color", "never", *common_opts, turn["prompt"]]
            else:
                if not thread_id:
                    raise RuntimeError("Codex turn 1 did not emit thread_id for resume")
                cmd = ["codex", "exec", "resume", thread_id, *common_opts, turn["prompt"]]

            t0 = time.monotonic()
            try:
                proc = subprocess.run(cmd, cwd=work, env=env, stdin=subprocess.DEVNULL,
                                      capture_output=True, text=True, timeout=120)
            except subprocess.TimeoutExpired:
                replies.append("")
                turn_rows.append({"turn": idx, "exit": -1, "status": "timeout", "seconds": 120.0, "passed": False})
                break
            seconds = round(time.monotonic() - t0, 3)
            parsed = _parse_codex_turn(proc.stdout)
            if idx == 1:
                thread_id = parsed["thread_id"]
            answer = parsed["final_text"]
            replies.append(answer)

            trow = {
                "turn": idx,
                "exit": proc.returncode,
                "seconds": seconds,
                "model": model,
                "input_tokens": parsed.get("input_tokens"),
                "cached_input_tokens": parsed.get("cached_input_tokens"),
                "output_tokens": parsed.get("output_tokens"),
                "cache_write_tokens": parsed.get("cache_write_tokens"),
                "cache_write_30m_tokens": parsed.get("cache_write_30m_tokens"),
                "cache_write_12h_tokens": parsed.get("cache_write_12h_tokens"),
                "command_calls": parsed.get("command_calls", 0),
                "evidence_mcp_calls": parsed["evidence_mcp_calls"],
                "passed": proc.returncode == 0 and turn["check"](answer),
            }
            trow["token_cost"] = price_row(trow)
            turn_rows.append(trow)

        counts = count_traces(work)
        passed, details = scenario["final_check"](work, replies, counts)
        passed = passed and all(t["exit"] == 0 for t in turn_rows)

        totals = sum_codex_usage(turn_rows)
        row = {
            "client": "codex",
            "arm": arm,
            "scenario": scenario_name,
            "rep": rep,
            "model": model,
            "effort": effort,
            "passed": passed,
            "seconds": round(sum(t["seconds"] for t in turn_rows), 3),
            "command_counts": counts,
            "evidence_mcp_calls": sum(t.get("evidence_mcp_calls", 0) for t in turn_rows),
            "turns": turn_rows,
            **totals,
            **details,
        }
        if arm in HC_ARMS:
            row["hook_stats"] = _read_hc_stats("codex", work, env)
        if arm in ("caveman-hooks", "caveman-full"):
            row["caveman_replacement_emitted"] = caveman_evidence.exists()
        row["token_cost"] = price_group(turn_rows)
        return row


def dry_run(scenarios) -> int:
    """Build all selected scenario workspaces offline and verify fixtures/checkers."""
    summary = []
    rng = random.Random(20261202)
    for name in scenarios:
        tokens = make_tokens(rng)
        with tempfile.TemporaryDirectory(prefix=f"hc-dry-{name}-") as tmp:
            root = Path(tmp)
            work = root / "work"
            bindir = root / "bin"
            work.mkdir()
            bindir.mkdir()
            sc = SCENARIO_BUILDERS[name](work, bindir, tokens)
            summary.append({
                "scenario": name,
                "turns": len(sc["turns"]),
                "workspace_files": sorted(p.name for p in work.iterdir()),
                "shims": sorted(p.name for p in bindir.iterdir()),
            })
    print(json.dumps({"dry_run": "ok", "scenarios": summary}, indent=2))
    return 0


def _turn_input(t: dict) -> int:
    if isinstance(t.get("total_input"), int):
        return t["total_input"]
    if isinstance(t.get("input_tokens"), int):
        if any(isinstance(t.get(k), int) for k in ("cache_read_input_tokens", "cache_creation_input_tokens")):
            return (t["input_tokens"] or 0) + (t.get("cache_read_input_tokens") or 0) + (t.get("cache_creation_input_tokens") or 0)
        return t["input_tokens"]
    return 0


def summarize_jsonl(path: Path) -> str:
    """Format an arm-level table and turn-by-turn cumulative token/cost curve."""
    rows = [json.loads(ln) for ln in path.read_text().splitlines() if ln.strip()]
    if not rows:
        return "No rows found."

    lines = ["## Arm summary\n"]
    lines.append("| Arm | Passed | Input tokens | Output tokens | Estimated API USD | Tool calls |")
    lines.append("| --- | ---: | ---: | ---: | ---: | ---: |")
    by_arm = {}
    for r in rows:
        by_arm.setdefault(r["arm"], []).append(r)

    for arm in [a for a in ARMS if a in by_arm] + [a for a in by_arm if a not in ARMS]:
        arows = by_arm[arm]
        passed = sum(bool(r.get("passed")) for r in arows)
        all_turns = [t for r in arows for t in r.get("turns", [])]
        inp = sum(_turn_input(t) for t in all_turns)
        out = sum(t.get("output_tokens") or 0 for t in all_turns)
        cost = price_group(all_turns)
        calls = sum(sum((r.get("command_counts") or {}).values()) for r in arows)
        lines.append(f"| {arm} | {passed}/{len(arows)} | {inp:,} | {out:,} | {usd(cost['min_usd'], cost['max_usd'])} | {calls} |")

    max_turns = max((len(r.get("turns", [])) for r in rows), default=0)
    lines.append("\n## Cumulative curve by turn\n")
    lines.append("| Arm | Turn | Cum. Input | Cum. Output | Cum. Estimated API USD |")
    lines.append("| --- | ---: | ---: | ---: | ---: |")
    for arm in [a for a in ARMS if a in by_arm] + [a for a in by_arm if a not in ARMS]:
        arows = by_arm[arm]
        for n in range(1, max_turns + 1):
            upto = [t for r in arows for t in r.get("turns", [])[:n]]
            if not upto:
                continue
            cin = sum(_turn_input(t) for t in upto)
            cout = sum(t.get("output_tokens") or 0 for t in upto)
            ccost = price_group(upto)
            lines.append(f"| {arm} | {n} | {cin:,} | {cout:,} | {usd(ccost['min_usd'], ccost['max_usd'])} |")
    return "\n".join(lines)


def _row_total_tokens(row: dict) -> int:
    keys = ("input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens")
    total = sum(row.get(k) or 0 for k in keys)
    if total > 0:
        return total
    return sum(
        sum(t.get(k) or 0 for k in keys)
        for t in row.get("turns", [])
        if isinstance(t, dict)
    )


def _load_valid_resume_rows(path: Path) -> tuple[list[dict], set[tuple[str, str, int]]]:
    valid_rows: list[dict] = []
    done: set[tuple[str, str, int]] = set()
    for ln in path.read_text().splitlines():
        ln = ln.strip()
        if not ln:
            continue
        try:
            row = json.loads(ln)
        except json.JSONDecodeError:
            continue
        if _row_total_tokens(row) <= 0:
            continue
        key = (row.get("arm"), row.get("scenario"), row.get("rep"))
        if None in key or key in done:
            continue
        done.add(key)
        valid_rows.append(row)
    return valid_rows, done


def _rewrite_jsonl_atomic(path: Path, rows: list[dict]) -> None:
    tmp_path = path.with_name(f".{path.name}.tmp.{os.getpid()}")
    tmp_path.write_text("".join(json.dumps(r) + "\n" for r in rows))
    os.replace(tmp_path, path)


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client", choices=("claude", "codex"), default="claude")
    parser.add_argument("--model")
    parser.add_argument("--effort", default="low")
    parser.add_argument("--repetitions", type=int, default=MIN_REPETITIONS,
                        help=f"Repetitions per scenario/arm (default and recommended minimum: {MIN_REPETITIONS}).")
    parser.add_argument("--arms", nargs="+", choices=(*ARMS, EVIDENCE_ARM), default=None,
                        help="Default: all arms (Claude-only arms are skipped for --client codex).")
    parser.add_argument("--scenarios", nargs="+", choices=SCENARIOS, default=list(SCENARIOS))
    parser.add_argument("--caveman-skill", type=Path, default=Path.home() / ".agents/skills/caveman/SKILL.md")
    parser.add_argument("--caveman-hook-command", default=str(DEFAULT_CAVEMAN_HOOK))
    parser.add_argument("--seed", type=int, default=20261202)
    parser.add_argument("--out", type=Path)
    parser.add_argument("--resume", action="store_true",
                        help="Preserve valid (>0 tokens) rows in --out and run only missing combinations.")
    parser.add_argument("--stop-on-zero-tokens", type=int, default=3,
                        help="Stop with exit 75 after N consecutive 0-token rows (0 disables).")
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--dry-run", action="store_true", help="Verify scenario workspaces offline without model calls.")
    mode.add_argument("--run-live", action="store_true", help="Run live multi-turn benchmark sessions.")
    mode.add_argument("--summarize", type=Path, help="Summarize a saved JSONL run.")
    args = parser.parse_args()

    if args.dry_run:
        return dry_run(args.scenarios)
    if args.summarize:
        print(summarize_jsonl(args.summarize))
        return 0
    if args.resume and not args.out:
        parser.error("--resume requires --out")

    if args.arms is None:
        args.arms = [a for a in ARMS if args.client == "claude" or a not in CLAUDE_ONLY_ARMS]
    if args.client == "codex" and set(args.arms) & set(CLAUDE_ONLY_ARMS):
        parser.error(f"arms {', '.join(CLAUDE_ONLY_ARMS)} are Claude-only")
    if args.repetitions < MIN_REPETITIONS:
        print(f"warning: {args.repetitions} repetitions < {MIN_REPETITIONS}; results will not support comparisons",
              file=sys.stderr)
    model = args.model or DEFAULT_MODELS[args.client]
    runner = run_claude_session if args.client == "claude" else run_codex_session
    rng = random.Random(args.seed)
    all_ok = True
    done: set[tuple[str, str, int]] = set()
    if args.out:
        args.out.parent.mkdir(parents=True, exist_ok=True)
        if args.resume and args.out.exists():
            valid_rows, done = _load_valid_resume_rows(args.out)
            _rewrite_jsonl_atomic(args.out, valid_rows)
            all_ok = all(bool(r.get("passed")) for r in valid_rows)
            out_fh = args.out.open("a")
        else:
            out_fh = args.out.open("w")
    else:
        out_fh = None
    zero_streak = 0
    try:
        for rep in range(1, args.repetitions + 1):
            for scenario_name in args.scenarios:
                tokens = make_tokens(rng)
                arms = list(args.arms)
                rng.shuffle(arms)
                for arm in arms:
                    if (arm, scenario_name, rep) in done:
                        continue
                    row = runner(
                        arm, scenario_name, model, args.effort, rep,
                        args.caveman_skill, args.caveman_hook_command, tokens,
                    )
                    total_tokens = _row_total_tokens(row)
                    if total_tokens == 0:
                        zero_streak += 1
                        if args.stop_on_zero_tokens > 0 and zero_streak >= args.stop_on_zero_tokens:
                            print(
                                f"stopping: {zero_streak} consecutive 0-token rows (likely rate-limited)",
                                file=sys.stderr,
                            )
                            return 75
                        if args.stop_on_zero_tokens > 0:
                            print(json.dumps(row), flush=True)
                            all_ok = False
                            continue
                    else:
                        zero_streak = 0
                    line = json.dumps(row)
                    print(line, flush=True)
                    if out_fh:
                        out_fh.write(line + "\n")
                        out_fh.flush()
                    all_ok &= bool(row.get("passed"))
    finally:
        if out_fh:
            out_fh.close()
    return 0 if all_ok else 1


if __name__ == "__main__":
    raise SystemExit(main())
