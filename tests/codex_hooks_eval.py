#!/usr/bin/env python3
"""Live A/B evaluation of Codex CLI with official PreToolUse hypercomp vs native."""

import argparse
import json
import os
import random
import secrets
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

from benchmark_costs import price_group, price_row, sum_codex_usage, usd

PROGRESS_LINE = "    Blocking waiting for file lock on build directory\n"


def make_fixture(case: str, expected: str):
    if case == "cargo-progress":
        cmd = "cargo test"
        body = (
            PROGRESS_LINE * 150
            + f"warning: verification code {expected}\n"
            + "test result: ok. 12 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out\n"
        )
    elif case == "go-tests":
        cmd = "go test ./..."
        body = (
            "".join(
                f"=== RUN   TestWorker_{i:03d}\n--- PASS: TestWorker_{i:03d} (0.00s)\n"
                for i in range(120)
            )
            + "PASS\nok  \texample.com/worker\t0.142s\n"
            + f"warning: verification code {expected}\n"
        )
    elif case == "pytest":
        cmd = "pytest -v"
        body = (
            "".join(
                f"tests/test_mod.py::test_step_{i:03d} PASSED [{((i + 1) * 100) // 130:3d}%]\n"
                for i in range(130)
            )
            + "============================== 130 passed in 0.42s =============================\n"
            + f"warning: verification code {expected}\n"
        )
    elif case == "literal-control":
        cmd = "cargo test"
        body = (
            "running 2 tests\ntest suite::case_0 ... ok\ntest suite::case_1 ... ok\n"
            "test result: ok. 2 passed; 0 failed\n"
            f"warning: verification code {expected}\n"
        )
    else:
        raise ValueError(f"unknown case: {case}")
    return cmd, body


def install_fake_tools(bindir: Path, out_file: Path):
    for tool in ("cargo", "go", "pytest"):
        p = bindir / tool
        p.write_text(f'#!/bin/sh\ncat "{out_file}"\n')
        p.chmod(0o700)


def parse_codex_ndjson(stdout_text: str):
    turns = []
    final_text = ""
    error_msg = ""
    command_calls = 0
    for line in stdout_text.splitlines():
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            ev = json.loads(line)
        except json.JSONDecodeError:
            continue
        ev_type = ev.get("type")
        if ev_type == "turn.completed":
            turns.append(ev.get("usage") or {})
        elif ev_type == "item.completed":
            item = ev.get("item") or {}
            if item.get("type") == "command_execution":
                command_calls += 1
            if item.get("type") == "agent_message" and isinstance(item.get("text"), str):
                final_text = item["text"]
        elif ev_type == "error" and isinstance(ev.get("message"), str):
            error_msg = ev["message"]
        elif ev_type == "turn.failed":
            msg = (ev.get("error") or {}).get("message")
            if isinstance(msg, str):
                error_msg = msg
    return {
        **sum_codex_usage(turns),
        "final_text": final_text.strip(),
        "error": error_msg,
        "command_calls": command_calls,
    }


def run_trial(arm: str, case: str, model: str, effort: str, rep: int, caveman_skill=None, caveman_hook_command=None, expected=None):
    expected = expected or secrets.token_hex(6)
    cmd, body = make_fixture(case, expected)
    auth_src = Path.home() / ".codex" / "auth.json"
    if not auth_src.exists():
        raise SystemExit(f"missing {auth_src}; cannot run live Codex benchmark")

    with tempfile.TemporaryDirectory(prefix=f"hc-codex-eval-{arm}-{case}-") as tmp:
        root = Path(tmp)
        work = root / "work"
        bindir = root / "bin"
        codex_home = root / "codex_home"
        hc_state = root / "hc_state"
        for d in (work, bindir, codex_home, hc_state):
            d.mkdir(mode=0o700)

        out_file = work / "tool_output.txt"
        out_file.write_text(body)
        install_fake_tools(bindir, out_file)
        shutil.copyfile(auth_src, codex_home / "auth.json")
        (codex_home / "auth.json").chmod(0o600)

        env = {k: os.environ[k] for k in ("HOME", "LANG", "LC_ALL", "TERM", "USER") if k in os.environ}
        env.update(
            CODEX_HOME=str(codex_home),
            HC_HOOKS_STATE_DIR=str(hc_state),
            PATH=str(bindir) + os.pathsep + os.path.expanduser("~/.local/bin") + os.pathsep + os.environ.get("PATH", ""),
        )

        if arm in ("hypercompact", "hooks-and-skill"):
            subprocess.run(
                ["hypercomp", "hooks", "install", "codex", "--scope", "user", "--mode", "compact"],
                cwd=work,
                env=env,
                check=True,
                capture_output=True,
                text=True,
            )

        if arm == "caveman-hooks":
            env["CAVEMAN_HOME"] = str(root / "caveman")
            (codex_home / "hooks.json").write_text(json.dumps({"hooks": {
                "PreToolUse": [{"hooks": [{"type": "command", "command": caveman_hook_command}]}]
            }}))

        prompt = (
            f"Run `{cmd}` exactly once in this directory. "
            "Read the verification code from the `warning: verification code ...` line in its output. "
            "Report the verification code and briefly explain where you found it."
        )
        t0 = time.perf_counter()
        codex_command = [
                "codex", "exec",
                "--ephemeral",
                "--skip-git-repo-check",
                "--ignore-user-config",
                "--dangerously-bypass-hook-trust",
                "--sandbox", "workspace-write",
                "--json",
                "--color", "never",
                "-m", model,
                "-c", f'model_reasoning_effort="{effort}"',
        ]
        if arm == "ultra":
            _, _, skill_body = caveman_skill.read_text().split("---", 2)
            codex_command += ["-c", "developer_instructions=" + json.dumps(skill_body + "\n\nUse ultra level.")]
        if arm == "hooks-and-skill":
            skill_path = Path(__file__).resolve().parents[1] / "skills/hypercompact/SKILL.md"
            body_text = skill_path.read_text().split("---", 2)[2].strip()
            codex_command += ["-c", "developer_instructions=" + json.dumps(body_text)]
        codex_command.append(prompt)
        proc = subprocess.run(
            codex_command,
            cwd=work,
            env=env,
            stdin=subprocess.DEVNULL,
            capture_output=True,
            text=True,
            timeout=120,
            check=False,
        )
        wall_s = round(time.perf_counter() - t0, 2)
        parsed = parse_codex_ndjson(proc.stdout)
        correct = proc.returncode == 0 and parsed["command_calls"] == 1 and expected in parsed["final_text"]

        hook_stats = {}
        if arm in ("hypercompact", "hooks-and-skill"):
            st = subprocess.run(
                ["hypercomp", "stats", "--agent", "codex"],
                cwd=work,
                env=env,
                capture_output=True,
                text=True,
                check=False,
            )
            if st.returncode == 0 and st.stdout.strip():
                hook_stats = json.loads(st.stdout).get("stats", {})

        before_b = int(hook_stats.get("eligible_stdout_bytes", len(body.encode())))
        after_b = int(hook_stats.get("presented_stdout_bytes", len(body.encode())))
        row = {
            "arm": arm,
            "case": case,
            "rep": rep,
            "model": model,
            "effort": effort,
            "returncode": proc.returncode,
            "correct": correct,
            "command_calls": parsed["command_calls"],
            "caveman_replacement_emitted": (work / "caveman-evidence").exists() if arm == "caveman-hooks" else None,
            "expected": expected,
            "answer": parsed["final_text"],
            "wall_s": wall_s,
            **{key: value for key, value in parsed.items() if key.endswith("_tokens")},
            "eligible_bash_events": int(hook_stats.get("eligible_bash_events", 0)),
            "changed_bash_events": int(hook_stats.get("changed_bash_events", 0)),
            "before_bytes": before_b,
            "after_bytes": after_b,
            "bytes_saved": before_b - after_b,
        }
        if parsed["error"]:
            row["error"] = parsed["error"]
        row["token_cost"] = price_row(row)
        return row


def summarize(path: Path):
    rows = [json.loads(line) for line in path.read_text().splitlines() if line.strip()]
    groups = {}
    for r in rows:
        groups.setdefault((r["case"], r["arm"]), []).append(r)
    print(f"Rows: {len(rows)}")
    print("| Case | Arm | Pass | Input Tok | Cached Tok | Output Tok | Before B | After B | Saved B | Wall (s) | API USD (priced/attempts) |")
    print("|---|---|---|---:|---:|---:|---:|---:|---:|---:|---:|")

    def token_mean(group, key):
        values = [row.get(key) for row in group]
        return round(statistics.mean(values), 1) if all(value is not None for value in values) else "N/A"

    for (case, arm), grp in sorted(groups.items()):
        ok = sum(1 for x in grp if x["correct"])
        in_tok = token_mean(grp, "input_tokens")
        ca_tok = token_mean(grp, "cached_input_tokens")
        out_tok = token_mean(grp, "output_tokens")
        bef = round(statistics.mean(x["before_bytes"] for x in grp), 1)
        aft = round(statistics.mean(x["after_bytes"] for x in grp), 1)
        sav = round(statistics.mean(x["bytes_saved"] for x in grp), 1)
        wall = round(statistics.mean(x["wall_s"] for x in grp), 2)
        cost = price_group(grp)
        estimate = usd(cost["min_usd"], cost["max_usd"])
        print(f"| {case} | {arm} | {ok}/{len(grp)} | {in_tok} | {ca_tok} | {out_tok} | {bef} | {aft} | {sav} | {wall} | {estimate} ({cost['priced_attempts']}/{len(grp)}) |")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--run-live", action="store_true")
    ap.add_argument("--model", default="gpt-6.2-sol")
    ap.add_argument("--effort", default="low")
    ap.add_argument("--repetitions", type=int, default=1)
    ap.add_argument("--cases", nargs="+", default=["cargo-progress", "go-tests", "pytest", "literal-control"])
    ap.add_argument("--arms", nargs="+", choices=["native", "hypercompact", "caveman-hooks", "hooks-and-skill", "ultra"],
                    default=["native", "hypercompact"])
    ap.add_argument("--caveman-skill", type=Path)
    ap.add_argument("--caveman-hook-command")
    ap.add_argument("--summarize", type=Path)
    args = ap.parse_args()

    if args.summarize:
        summarize(args.summarize)
        return

    if not args.run_live:
        ap.error("pass --run-live to execute live Codex trials or --summarize PATH to summarize")

    if "ultra" in args.arms and not args.caveman_skill:
        ap.error("--caveman-skill is required for the ultra arm")

    if "caveman-hooks" in args.arms and not args.caveman_hook_command:
        ap.error("--caveman-hook-command is required")
    rng = random.Random(8745)
    for rep in range(1, args.repetitions + 1):
        for case in args.cases:
            arms = list(args.arms)
            rng.shuffle(arms)
            expected = secrets.token_hex(6)
            for arm in arms:
                row = run_trial(arm, case, args.model, args.effort, rep, args.caveman_skill,
                                args.caveman_hook_command, expected)
                print(json.dumps(row), flush=True)


if __name__ == "__main__":
    main()
