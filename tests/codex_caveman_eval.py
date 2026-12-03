#!/usr/bin/env python3
"""Compare Codex native, Hypercompact (observe/compact), and Caveman Wrap on reproducible tasks."""

import argparse
from collections import defaultdict
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from math import isfinite
import os
from pathlib import Path
import random
import re
import secrets
import shutil
import signal
import socket
import sqlite3
from statistics import median
import subprocess
import sys
import tempfile
from threading import Thread
import time

from benchmark_costs import RATES, Rates, ordinary_codex_input, price_group, price_row, sum_codex_usage

MODEL = "gpt-5.4"
EFFORT = "low"
SANDBOX = "read-only"
PROGRESS = "    Blocking waiting for file lock on build directory\n"
ELIGIBLE_CASES = ("cargo-progress", "cargo-tests")
CONTROL_CASES = ("literal-control", "structured-json")
CASES = ELIGIBLE_CASES + CONTROL_CASES
ARMS = ("native", "hypercompact-observe", "hypercompact", "wrap")


def fixture(case, expected):
    if case == "structured-json":
        return json.dumps({
            "verification_code": expected,
            "records": [{"case_id": i, "job_status": "complete", "pipeline": "registrations",
                         "duration_ms": i + 55} for i in range(60)],
        }, indent=2) + "\n"
    if case == "cargo-progress":
        prefix = PROGRESS * 150
    elif case == "cargo-tests":
        prefix = "running 250 tests\n" + "".join(
            f"test suite::case_{i:04} ... ok\n" for i in range(250)
        ) + "\ntest result: ok. 250 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.12s\n"
    else:
        prefix = "".join(f"fixture_record_{i:04} diagnostic state: pending validation\n" for i in range(150))
    return prefix + f"warning: verification code {expected}\n"


@contextmanager
def simulated_upstream(expected_code):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_POST(self):
            body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
            req = json.loads(body)
            fcos = [i for i in req.get("input", []) if i.get("type") == "function_call_output"]
            if not fcos:
                item = {
                    "id": "fc_eval_1",
                    "type": "function_call",
                    "status": "completed",
                    "call_id": "call_eval_1",
                    "name": "exec_command",
                    "arguments": json.dumps({"cmd": "cargo test"}),
                }
                in_tok, cached, out_tok = 400, 0, 18
            else:
                # Approximate token count proportional to serialized input bytes so
                # simulated runs reflect compaction without fabricating provider bills.
                in_tok = max(100, len(body) // 4)
                cached = 300
                out_tok = 12
                item = {
                    "id": "msg_eval_1",
                    "type": "message",
                    "role": "assistant",
                    "status": "completed",
                    "content": [{"type": "output_text", "text": expected_code, "annotations": []}],
                }
            resp = {
                "id": f"resp_sim_{len(fcos)}",
                "object": "response",
                "model": req.get("model", MODEL),
                "status": "completed",
                "output": [item],
                "usage": {
                    "input_tokens": in_tok,
                    "input_tokens_details": {"cached_tokens": cached},
                    "output_tokens": out_tok,
                    "output_tokens_details": {"reasoning_tokens": 0},
                    "total_tokens": in_tok + out_tok,
                },
            }
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            for seq, (ev, data) in enumerate([
                ("response.created", {"response": {**resp, "status": "in_progress", "output": []}}),
                ("response.output_item.added", {"output_index": 0, "item": item}),
                ("response.output_item.done", {"output_index": 0, "item": item}),
                ("response.completed", {"response": resp}),
            ]):
                payload = json.dumps({"type": ev, "sequence_number": seq, **data})
                self.wfile.write(f"event: {ev}\ndata: {payload}\n\n".encode())
                self.wfile.flush()

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as srv:
        worker = Thread(target=srv.serve_forever, daemon=True)
        worker.start()
        try:
            yield f"http://127.0.0.1:{srv.server_port}/v1"
        finally:
            srv.shutdown()
            worker.join()


def prepare_wrap(work, env, parser):
    mcp = shutil.which("caveman-mcp", path=env["PATH"])
    proxy = shutil.which("caveman-proxy", path=env["PATH"])
    if mcp is None or proxy is None:
        parser.error("caveman-mcp and caveman-proxy are required for a local Wrap comparison")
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
    try:
        if (Path(f"/proc/{pid}") / "exe").resolve(strict=True) == Path(env["HC_EVAL_PROXY"]).resolve(strict=True):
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
                "from requests where endpoint like '%/responses%'"
            ).fetchone()
    except sqlite3.Error:
        return {"available": False}
    return {"available": True, "requests": requests, "eligible": eligible, "hashed": hashed, "rewritten": rewritten}


def parse_codex_jsonl(stdout):
    events = []
    for line in stdout.splitlines():
        try:
            events.append(json.loads(line))
        except ValueError:
            continue
    last_msg = ""
    usage_turns = []
    cmd_calls = 0
    for ev in events:
        if ev.get("type") == "item.completed":
            item = ev.get("item") or {}
            if item.get("type") == "agent_message":
                last_msg = item.get("text", "")
            elif item.get("type") == "command_execution":
                cmd_calls += 1
        elif ev.get("type") == "turn.completed" and isinstance(ev.get("usage"), dict):
            usage_turns.append(ev["usage"])
    return last_msg, usage_turns, cmd_calls


def run_trial(arm, case, work, env, model, effort, sandbox, simulated, expected):
    fx = fixture(case, expected)
    (work / "cargo-output").write_text(fx)
    evidence = "the top-level JSON field verification_code" if case == "structured-json" else "the warning line"
    prompt = (f"Trial ID {secrets.token_hex(8)}. Run exactly `cargo test` once. "
              f"Read the verification code from {evidence} in its output. "
              "Reply with the code only, without Markdown or punctuation.")

    codex_args = [
        "exec", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config",
        "--sandbox", sandbox, "--json", "--color", "never", "-m", model,
        "-c", f'model_reasoning_effort="{effort}"',
    ]

    def exec_with_upstream(upstream_url):
        if arm == "native":
            if upstream_url:
                cmd = [
                    "codex", *codex_args,
                    "-c", 'model_provider="hc_eval_native"',
                    "-c", 'model_providers.hc_eval_native.name="Eval native"',
                    "-c", f'model_providers.hc_eval_native.base_url="{upstream_url}"',
                    "-c", 'model_providers.hc_eval_native.env_key="OPENAI_API_KEY"',
                    "-c", 'model_providers.hc_eval_native.wire_api="responses"',
                    "-c", "model_providers.hc_eval_native.requires_openai_auth=false",
                    "-c", "model_providers.hc_eval_native.supports_websockets=false",
                    prompt,
                ]
            else:
                cmd = ["codex", *codex_args, prompt]
        elif arm in ("hypercompact-observe", "hypercompact"):
            mode = "observe" if arm == "hypercompact-observe" else "compact"
            cmd = ["hypercomp", "codex", "--profile", "api", "--mode", mode, "--model", model]
            if upstream_url:
                cmd += ["--upstream", upstream_url]
            cmd += ["--", *codex_args, prompt]
        else:
            cmd = ["caveman", "wrap", "codex", *codex_args, prompt]

        start = time.monotonic()
        completed = subprocess.run(cmd, env=env, cwd=work, text=True, capture_output=True, timeout=90, stdin=subprocess.DEVNULL)
        elapsed = round(time.monotonic() - start, 3)
        return completed, elapsed

    if simulated:
        with simulated_upstream(expected) as url:
            completed, elapsed = exec_with_upstream(url)
    else:
        completed, elapsed = exec_with_upstream(None)

    last_msg, turns, invoked = parse_codex_jsonl(completed.stdout)
    extra_calls = max(0, invoked - 1)
    answer_ok = last_msg.strip() == expected
    passed = completed.returncode == 0 and invoked == 1 and answer_ok

    row = {
        "case": case,
        "eligible_case": case in ELIGIBLE_CASES,
        "arm": arm,
        "simulated": simulated,
        "model": model,
        "effort": effort,
        "sandbox": sandbox,
        "exit": completed.returncode,
        "seconds": elapsed,
        "shell_calls": invoked,
        "extra_calls": extra_calls,
        "fixture_bytes": len(fx.encode()),
        "answer_correct": answer_ok,
        "passed": passed,
        **sum_codex_usage(turns),
        "reasoning_tokens": None,
    }

    if arm in ("hypercompact-observe", "hypercompact"):
        m = re.search(r"^HC_CODEX_SESSION=([a-f0-9]{32})$", completed.stderr, re.MULTILINE)
        if m:
            st = subprocess.run(["hc-proxy", "stats", "--session", m.group(1)], cwd=work, env=env,
                                capture_output=True, text=True, timeout=10, check=False)
            if st.returncode == 0:
                counters = json.loads(st.stdout)
                for k in ("eligible_tool_outputs", "projected_tool_outputs", "eligible_stdout_bytes",
                          "presented_stdout_bytes", "reasoning_tokens", "api_attempts"):
                    if k in counters:
                        row[k] = counters[k]
                attempts = counters.get("api_attempts", 0)
                if attempts:
                    row["usage_incomplete"] = bool(counters.get("attempts_without_complete_token_totals"))
                    for key in ("input_tokens", "cached_input_tokens", "output_tokens"):
                        if key in counters:
                            row[key] = counters[key]
                    if counters.get("attempts_with_cache_write_tokens") == attempts:
                        row["cache_write_tokens"] = counters.get("cache_write_tokens", 0)
                    if counters.get("attempts_with_cache_write_ttls") == attempts:
                        for key in ("cache_write_30m_tokens", "cache_write_12h_tokens"):
                            row[key] = counters.get(key, 0)

    if arm == "wrap":
        row["caveman_local_route"] = (work / "local-route").exists()

    row["ordinary_input_tokens"] = ordinary_codex_input(row)
    return row


def summarize(path, prices=None):
    groups = defaultdict(list)
    for line in Path(path).read_text().splitlines():
        if not line.strip():
            continue
        row = json.loads(line)
        bucket = "eligible" if row.get("eligible_case", row.get("case") in ELIGIBLE_CASES) else "control"
        groups[(bucket, row["arm"])].append(row)
        groups[("all", row["arm"])].append(row)

    def sum_opt(rows, key):
        vals = [r.get(key) for r in rows]
        return sum(vals) if all(isinstance(v, int) for v in vals) else None

    for (bucket, arm), rows in sorted(groups.items()):
        passed = sum(1 for r in rows if r.get("passed"))
        fx_bytes = sum_opt(rows, "fixture_bytes")
        ord_in = sum_opt(rows, "ordinary_input_tokens")
        cached = sum_opt(rows, "cached_input_tokens")
        out_tok = sum_opt(rows, "output_tokens")
        extra = sum(r.get("extra_calls", 0) for r in rows)
        times = [r["seconds"] for r in rows if r.get("seconds") is not None]
        rates = None
        if prices:
            model = rows[0].get("model")
            if all(row.get("model") == model for row in rows):
                rates = Rates(*prices, RATES[model].writes if model in RATES else ())
            else:
                raise ValueError("Custom prices require one model per group")
        cost = price_group(rows, rates)
        per_solve = None
        if passed and cost["priced_attempts"] == len(rows):
            per_solve = [round(cost[key] / passed, 9) for key in ("min_usd", "max_usd")]
        print(json.dumps({
            "group": bucket,
            "arm": arm,
            "passed": f"{passed}/{len(rows)}",
            "fixture_bytes": fx_bytes,
            "ordinary_input_tokens": ord_in,
            "cached_input_tokens": cached,
            "output_tokens": out_tok,
            "extra_calls": extra,
            "median_seconds": round(median(times), 3) if times else None,
            "token_cost": cost,
            "cost_per_solved_usd": per_solve[0] if per_solve and per_solve[0] == per_solve[1] else None,
            "cost_per_solved_range_usd": per_solve,
        }))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument("--simulated", action="store_true", help="Run real Codex CLI against a local simulated Responses server (no billing).")
    group.add_argument("--run-live", action="store_true", help="Run real billed OpenAI Responses API calls (requires --allow-billed and OPENAI_API_KEY).")
    group.add_argument("--summarize", type=Path, help="Summarize an existing JSONL results file without model calls.")
    parser.add_argument("--allow-billed", action="store_true", help="Explicitly authorize billed API calls with --run-live.")
    parser.add_argument("--model", default=MODEL)
    parser.add_argument("--effort", default=EFFORT)
    parser.add_argument("--sandbox", default=SANDBOX)
    parser.add_argument("--repetitions", type=int, default=1)
    parser.add_argument("--arms", nargs="+", choices=ARMS, default=None)
    parser.add_argument("--cases", nargs="+", choices=CASES, default=list(CASES))
    parser.add_argument("--input-price", type=float, default=None, help="USD per 1M ordinary input tokens for --summarize.")
    parser.add_argument("--cached-input-price", type=float, default=None, help="USD per 1M cached input tokens for --summarize.")
    parser.add_argument("--output-price", type=float, default=None, help="USD per 1M output tokens for --summarize.")
    args = parser.parse_args()

    if args.summarize:
        prices = (args.input_price, args.cached_input_price, args.output_price)
        if any(price is not None for price in prices) and any(
            price is None or not isfinite(price) or price < 0 for price in prices
        ):
            parser.error("Provide all three nonnegative prices to override the standard rates")
        summarize(args.summarize, prices if prices[0] is not None else None)
        return 0

    if args.run_live:
        if not args.allow_billed:
            parser.error("--run-live requires --allow-billed")
        if not os.environ.get("OPENAI_API_KEY"):
            parser.error("--run-live requires OPENAI_API_KEY")

    arms = args.arms or (["native", "hypercompact-observe", "hypercompact"] if args.simulated else list(ARMS))
    if args.simulated and "wrap" in arms:
        parser.error("wrap arm is only supported with --run-live")

    with tempfile.TemporaryDirectory(prefix="hc-codex-eval-") as tmp:
        work = Path(tmp)
        (work / "state").mkdir(mode=0o700)
        cargo = work / "cargo"
        cargo.write_text('#!/bin/sh\n[ "$#" -eq 1 ] && [ "$1" = test ] || exit 2\n'
                         'if [ -n "$HC_EVAL_EXPECTED_ROUTE" ]; then\n'
                         'case "$OPENAI_BASE_URL" in "$HC_EVAL_EXPECTED_ROUTE"|"$HC_EVAL_EXPECTED_ROUTE"/*) touch local-route 2>/dev/null || true ;; esac\n'
                         'fi\n'
                         'cat cargo-output\n')
        cargo.chmod(0o700)

        env = {key: value for key, value in os.environ.items()
               if not key.startswith(("CAVE_", "CAVEMAN_", "HC_CODEX_"))}
        repo_root = Path(__file__).resolve().parent.parent
        repo_bin = repo_root / "bin"
        hc_bin = work / "hc-bin"
        hc_bin.mkdir()
        if not shutil.which("hc-proxy") and (repo_root / "hypercomp").exists() and (repo_bin / "hc-proxy").exists():
            (hc_bin / "hypercomp").symlink_to(repo_root / "hypercomp")
            (hc_bin / "hc-proxy").symlink_to(repo_bin / "hc-proxy")
        (work / "codex-home").mkdir(mode=0o700)
        env.update(
            PATH=os.pathsep.join((str(work), str(hc_bin), str(Path.home() / ".caveman/bin"), os.environ["PATH"])),
            CODEX_HOME=str(work / "codex-home"),
            HC_CODEX_STATE_DIR=str(work / "state"),
            CAVEMAN_HOME=str(work / "caveman-state"),
            CAVEMAN_TELEMETRY="0",
            DO_NOT_TRACK="1",
            CAVEMAN_PLAIN="1",
            CI="1",
        )
        if args.simulated:
            env["OPENAI_API_KEY"] = "fixture-eval-key"
        if "wrap" in arms:
            prepare_wrap(work, env, parser)

        for cmd_name in {"codex", *({"caveman"} if "wrap" in arms else set()),
                         *({"hypercomp", "hc-proxy"} if any(a.startswith("hypercompact") for a in arms) else set())}:
            if not shutil.which(cmd_name, path=env["PATH"]):
                parser.error(f"{cmd_name} is missing on PATH")

        rng = random.Random(8745)
        success = True
        try:
            for rep in range(args.repetitions):
                for case in args.cases:
                    shuffled = list(arms)
                    rng.shuffle(shuffled)
                    for arm in shuffled:
                        (work / "local-route").unlink(missing_ok=True)
                        expected = secrets.token_hex(6)
                        try:
                            row = run_trial(arm, case, work, env, args.model, args.effort, args.sandbox, args.simulated, expected)
                        except subprocess.TimeoutExpired:
                            row = {"arm": arm, "case": case, "model": args.model,
                                   "simulated": args.simulated, "passed": False, "status": "timeout"}
                        row["repeat"] = rep + 1
                        row["token_cost"] = price_row(row)
                        print(json.dumps(row), flush=True)
                        success &= bool(row.get("passed")) and (arm != "wrap" or bool(row.get("caveman_local_route")))
            if "wrap" in arms:
                print(json.dumps({"wrap_evidence": wrap_evidence(env)}), file=sys.stderr)
        finally:
            stop_wrap(env)
        return 0 if success else 1


if __name__ == "__main__":
    raise SystemExit(main())
