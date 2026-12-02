#!/usr/bin/env python3
"""Live A/B evaluation of Codex CLI with official PreToolUse hc-hooks vs native."""

import argparse
import json
import os
import secrets
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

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
    input_tokens = 0
    cached_input_tokens = 0
    output_tokens = 0
    final_text = ""
    error_msg = ""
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
            usage = ev.get("usage") or {}
            input_tokens += int(usage.get("input_tokens", 0))
            cached_input_tokens += int(usage.get("cached_input_tokens", 0))
            output_tokens += int(usage.get("output_tokens", 0))
        elif ev_type == "item.completed":
            item = ev.get("item") or {}
            if item.get("type") == "agent_message" and isinstance(item.get("text"), str):
                final_text = item["text"]
        elif ev_type == "error" and isinstance(ev.get("message"), str):
            error_msg = ev["message"]
        elif ev_type == "turn.failed":
            msg = (ev.get("error") or {}).get("message")
            if isinstance(msg, str):
                error_msg = msg
    return {
        "input_tokens": input_tokens,
        "cached_input_tokens": cached_input_tokens,
        "output_tokens": output_tokens,
        "final_text": final_text.strip(),
        "error": error_msg,
    }


def run_trial(arm: str, case: str, model: str, effort: str, rep: int):
    expected = secrets.token_hex(6)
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
        (codex_home / "auth.json").symlink_to(auth_src)

        env = {k: os.environ[k] for k in ("HOME", "LANG", "LC_ALL", "TERM", "USER") if k in os.environ}
        env.update(
            CODEX_HOME=str(codex_home),
            HC_HOOKS_STATE_DIR=str(hc_state),
            PATH=str(bindir) + os.pathsep + os.path.expanduser("~/.local/bin") + os.pathsep + os.environ.get("PATH", ""),
        )

        if arm == "hypercompact":
            subprocess.run(
                ["hypercomp", "hooks", "install", "codex", "--scope", "user", "--mode", "compact"],
                cwd=work,
                env=env,
                check=True,
                capture_output=True,
                text=True,
            )

        prompt = (
            f"Trial ID {secrets.token_hex(8)}. Run `{cmd}` in this directory. "
            "Read the verification code from the `warning: verification code ...` line in its output. "
            "Reply with the hex verification code only, without markdown or punctuation."
        )
        t0 = time.perf_counter()
        proc = subprocess.run(
            [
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
                prompt,
            ],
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
        correct = expected in parsed["final_text"]

        hook_stats = {}
        if arm == "hypercompact":
            st = subprocess.run(
                ["hc-hooks", "stats", "--agent", "codex"],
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
            "expected": expected,
            "answer": parsed["final_text"],
            "wall_s": wall_s,
            "input_tokens": parsed["input_tokens"],
            "cached_input_tokens": parsed["cached_input_tokens"],
            "output_tokens": parsed["output_tokens"],
            "eligible_bash_events": int(hook_stats.get("eligible_bash_events", 0)),
            "changed_bash_events": int(hook_stats.get("changed_bash_events", 0)),
            "before_bytes": before_b,
            "after_bytes": after_b,
            "bytes_saved": before_b - after_b,
        }
        if parsed["error"]:
            row["error"] = parsed["error"]
        return row


def summarize(path: Path):
    rows = [json.loads(line) for line in path.read_text().splitlines() if line.strip()]
    groups = {}
    for r in rows:
        groups.setdefault((r["case"], r["arm"]), []).append(r)
    print(f"Rows: {len(rows)}")
    print("| Case | Arm | Pass | Input Tok | Cached Tok | Output Tok | Before B | After B | Saved B | Wall (s) |")
    print("|---|---|---|---:|---:|---:|---:|---:|---:|---:|")
    for (case, arm), grp in sorted(groups.items()):
        ok = sum(1 for x in grp if x["correct"])
        in_tok = round(statistics.mean(x["input_tokens"] for x in grp), 1)
        ca_tok = round(statistics.mean(x["cached_input_tokens"] for x in grp), 1)
        out_tok = round(statistics.mean(x["output_tokens"] for x in grp), 1)
        bef = round(statistics.mean(x["before_bytes"] for x in grp), 1)
        aft = round(statistics.mean(x["after_bytes"] for x in grp), 1)
        sav = round(statistics.mean(x["bytes_saved"] for x in grp), 1)
        wall = round(statistics.mean(x["wall_s"] for x in grp), 2)
        print(f"| {case} | {arm} | {ok}/{len(grp)} | {in_tok} | {ca_tok} | {out_tok} | {bef} | {aft} | {sav} | {wall} |")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--run-live", action="store_true")
    ap.add_argument("--model", default="gpt-6.2-sol")
    ap.add_argument("--effort", default="low")
    ap.add_argument("--repetitions", type=int, default=1)
    ap.add_argument("--cases", nargs="+", default=["cargo-progress", "go-tests", "pytest", "literal-control"])
    ap.add_argument("--arms", nargs="+", default=["native", "hypercompact"])
    ap.add_argument("--summarize", type=Path)
    args = ap.parse_args()

    if args.summarize:
        summarize(args.summarize)
        return

    if not args.run_live:
        ap.error("pass --run-live to execute live Codex trials or --summarize PATH to summarize")

    for rep in range(1, args.repetitions + 1):
        for case in args.cases:
            for arm in args.arms:
                row = run_trial(arm, case, args.model, args.effort, rep)
                print(json.dumps(row), flush=True)


if __name__ == "__main__":
    main()
