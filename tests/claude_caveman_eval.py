#!/usr/bin/env python3
"""Compare actual Claude Code usage and exact answers against Caveman."""
import argparse
import json
import os
from pathlib import Path
import random
import re
import secrets
import shutil
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time

MODEL = "claude-sonnet-4-6"
PROGRESS = "    Blocking waiting for file lock on build directory\n"
CASES = ("cargo-progress", "cargo-tests", "literal-control", "structured-json")
ARMS = ("native", "hypercompact", "wrap", "ultra")


def fixture(case, expected):
    if case == "structured-json":
        return json.dumps({
            "verification_code": expected,
            "records": [{"case_id": i, "job_status": "complete", "pipeline": "registrations",
                         "duration_ms": i + 55} for i in range(100)],
        }, indent=2) + "\n"
    if case == "cargo-progress":
        prefix = PROGRESS * 150
    elif case == "cargo-tests":
        prefix = "running 400 tests\n" + "".join(
            f"test suite::case_{i:04} ... ok\n" for i in range(400)
        ) + "\ntest result: ok. 400 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.12s\n"
    else:
        prefix = "".join(f"fixture_record_{i:04} diagnostic state: pending validation\n" for i in range(150))
    return prefix + f"warning: verification code {expected}\n"


def run(arm, case, work, env, model, skill):
    expected = secrets.token_hex(6)
    (work / "cargo-output").write_text(fixture(case, expected))
    trace = work / "invocations"
    trace.unlink(missing_ok=True)
    evidence = "the top-level JSON field verification_code" if case == "structured-json" else "the warning line"
    prompt = (f"Trial ID {secrets.token_hex(8)}. Run the bare command `cargo test` using Bash with no pipes, grep, head, tail, redirections, or extra flags. "
              f"Read the verification code from {evidence} in its output. "
              "Reply with the code only, without Markdown or punctuation.")
    flags = [
        "--setting-sources", "", "--strict-mcp-config", "--tools", "Bash",
        "--no-session-persistence", "--output-format", "stream-json", "--verbose", "--effort", "low",
        "--max-turns", "4", "--allowedTools", "Bash(cargo test)", "-p", prompt,
    ]
    model_flags = ["--model", model]
    launch = {
        "native": ["claude", *model_flags],
        "hypercompact": ["hypercomp", "claude", "--mode", "compact", *model_flags, "--"],
        "wrap": ["caveman", "wrap", "claude", *model_flags],
        "ultra": ["claude", *model_flags, "--append-system-prompt-file", skill],
    }[arm]
    if arm == "wrap":
        flags[:0] = ["--mcp-config", str(work / "caveman-mcp.json")]
    trial_env = {**env, "HC_HOOKS_STATE_DIR": str(work / f"hc-state-{secrets.token_hex(4)}")}
    start = time.monotonic()
    completed = subprocess.run(launch + flags, env=trial_env, cwd=work, text=True,
                               capture_output=True, timeout=75, stdin=subprocess.DEVNULL)
    seconds = round(time.monotonic() - start, 3)
    records = []
    for line in completed.stdout.splitlines():
        try:
            records.append(json.loads(line))
        except ValueError:
            continue
    reply = next((r for r in reversed(records) if r.get("type") == "result"), {})
    usage = reply.get("usage") or {}
    counts = {key: usage.get(key) for key in (
        "input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens", "output_tokens",
    )}
    inputs = [counts[key] for key in counts if key != "output_tokens"]
    invoked = trace.read_text().count("\n") if trace.exists() else 0
    result = reply.get("result", "")
    row = dict(case=case, arm=arm, exit=completed.returncode, seconds=seconds, turns=reply.get("num_turns"),
               models=list((reply.get("modelUsage") or {}).keys()), bash_calls=invoked, **counts,
               total_input=sum(inputs) if all(isinstance(n, int) for n in inputs) else None,
               answer_correct=result.strip() == expected,
               passed=completed.returncode == 0 and not reply.get("is_error") and invoked == 1 and result.strip() == expected)
    if arm == "hypercompact":
        stats = subprocess.run(["hc-hooks", "stats", "--agent", "claude"], cwd=work, capture_output=True, text=True,
                               env=trial_env, timeout=10)
        if stats.returncode == 0:
            payload = json.loads(stats.stdout)
            counters = payload.get("stats", payload)
            row.update({key: counters[key] for key in (
                "changed_bash_events", "eligible_stdout_bytes", "presented_stdout_bytes",
            ) if key in counters})
    if arm == "wrap":
        init = next((r for r in records if r.get("subtype") == "init"), {})
        row["caveman_recovery_visible"] = any(name.endswith("__caveman_retrieve")
                                              for name in init.get("tools", []))
        row["caveman_local_route"] = (work / "local-route").exists()
        row["wrap_notes"] = [
            line.strip() for line in completed.stderr.splitlines()
            if any(label in line.lower() for label in ("subscription logins", "stale binary", "recovery",
                                                        "pass-through", "launching direct", "launching directly",
                                                        "started caveman proxy", "never reached"))
        ]
    if completed.returncode or reply.get("is_error"):
        # Print status only. CLI errors can contain user configuration details.
        row["status"] = reply.get("subtype", "no_json_result")
    return row


def prepare_wrap(work, env, parser):
    mcp = shutil.which("caveman-mcp", path=env["PATH"])
    proxy = shutil.which("caveman-proxy", path=env["PATH"])
    if mcp is None or proxy is None:
        parser.error("caveman-mcp and caveman-proxy are required for a local Wrap comparison")
    (work / "caveman-mcp.json").write_text(json.dumps({"mcpServers": {"caveman": {"command": mcp, "args": []}}}))
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    launcher = work / "owned-caveman-proxy"
    launcher.write_text('#!/bin/sh\nif [ "$#" -eq 0 ]; then printf "%s\\n" "$$" > "$HC_EVAL_PROXY_PID"; fi\n'
                        'exec "$HC_EVAL_PROXY" "$@"\n')
    launcher.chmod(0o700)
    gateway = f"http://127.0.0.1:{port}"
    env.update(CAVE_GATEWAY_URL=gateway, HC_EVAL_EXPECTED_ROUTE=gateway, CAVEMAN_PROXY_BIN=str(launcher),
               HC_EVAL_PROXY=proxy, HC_EVAL_PROXY_PID=str(work / "proxy.pid"))


def stop_wrap(env):
    pid_file = env.get("HC_EVAL_PROXY_PID")
    if not pid_file or not Path(pid_file).exists():
        return
    pid = int(Path(pid_file).read_text())
    proc = Path(f"/proc/{pid}")
    try:
        if (proc / "exe").resolve(strict=True) == Path(env["HC_EVAL_PROXY"]).resolve(strict=True):
            os.kill(pid, signal.SIGTERM)
    except FileNotFoundError:
        pass


def wrap_evidence(env):
    db = Path(env["CAVEMAN_HOME"], "caveman.db")
    if not db.exists():
        return {"available": False}
    try:
        with sqlite3.connect(f"{db.as_uri()}?mode=ro", uri=True) as conn:
            requests, eligible, hashed, rewritten = conn.execute(
                "select count(*), sum(compression_eligible), sum(request_hash_complete), "
                "sum(raw_request_sha256 != transformed_request_sha256) "
                "from requests where endpoint = '/v1/messages'"
            ).fetchone()
    except sqlite3.Error:
        return {"available": False}
    return {"available": True, "requests": requests, "eligible": eligible, "hashed": hashed, "rewritten": rewritten}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--run-live", action="store_true", help="Use the current official Claude Code sign-in.")
    parser.add_argument("--model", default=MODEL)
    parser.add_argument("--repetitions", type=int, default=1)
    parser.add_argument("--arms", nargs="+", choices=ARMS, default=ARMS)
    parser.add_argument("--cases", nargs="+", choices=CASES, default=CASES)
    parser.add_argument("--caveman-skill", type=Path, default=Path.home() / ".agents/skills/caveman/SKILL.md")
    args = parser.parse_args()
    if not args.run_live or args.repetitions < 1:
        parser.error("Pass --run-live and a positive repetition count.")
    with tempfile.TemporaryDirectory(prefix="hc-caveman-eval-") as tmp:
        work = Path(tmp)
        cargo = work / "cargo"
        cargo.write_text('#!/bin/sh\n[ "$#" -eq 1 ] && [ "$1" = test ] || exit 2\n'
                         'if [ -n "$HC_EVAL_EXPECTED_ROUTE" ]; then\n'
                         'case "$ANTHROPIC_BASE_URL" in "$HC_EVAL_EXPECTED_ROUTE"|"$HC_EVAL_EXPECTED_ROUTE"/*) touch local-route ;; esac\n'
                         'fi\n'
                         'printf "%s\\n" call >> invocations\ncat cargo-output\n')
        cargo.chmod(0o700)
        env = {key: value for key, value in os.environ.items()
               if not key.startswith(("ANTHROPIC_", "CLAUDE_CODE_USE_", "CAVE_", "CAVEMAN_", "HC_HOOKS_"))}
        # Keep native authentication in Claude Code. Keep Caveman local and isolated.
        env.update(PATH=os.pathsep.join((str(work), str(Path.home() / ".caveman/bin"), os.environ["PATH"])),
                   HC_HOOKS_STATE_DIR=str(work / "hc-state"), CAVEMAN_HOME=str(work / "caveman-state"),
                   CAVEMAN_TELEMETRY="0", DO_NOT_TRACK="1", CAVEMAN_PLAIN="1", CI="1",
                   DISABLE_TELEMETRY="1", DISABLE_NON_ESSENTIAL_MODEL_CALLS="1")
        if "wrap" in args.arms:
            prepare_wrap(work, env, parser)
        skill = work / "caveman-ultra.txt"
        if "ultra" in args.arms:
            _, _, body = args.caveman_skill.read_text().split("---", 2)
            skill.write_text(body.strip() + "\n\nUse the ultra intensity for this session.\n")
        for command in {"claude", *({"caveman"} if "wrap" in args.arms else set()),
                        *({"hypercomp"} if "hypercompact" in args.arms else set())}:
            if not shutil.which(command, path=env["PATH"]):
                parser.error(f"{command} is missing")
        rng = random.Random(8745)
        success = True
        try:
            for repetition in range(args.repetitions):
                for case in args.cases:
                    arms = list(args.arms)
                    rng.shuffle(arms)
                    for arm in arms:
                        (work / "local-route").unlink(missing_ok=True)
                        try:
                            row = run(arm, case, work, env, args.model, str(skill))
                        except subprocess.TimeoutExpired:
                            row = dict(arm=arm, case=case, passed=False, status="timeout")
                        row["repeat"] = repetition + 1
                        print(json.dumps(row), flush=True)
                        success &= row["passed"] and (arm != "wrap" or (
                            row.get("caveman_local_route") and row.get("caveman_recovery_visible")))
            if "wrap" in args.arms:
                print(json.dumps({"wrap_evidence": wrap_evidence(env)}), file=sys.stderr)
        finally:
            stop_wrap(env)
        return 0 if success else 1


if __name__ == "__main__":
    raise SystemExit(main())
